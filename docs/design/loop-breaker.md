# 滑动窗口死循环熔断

本文是设计的**规范来源**。写它是因为一类看不见的浪费：coding agent 卡住之后会**反复做
同一件事**——同样的工具调用、同样的参数、同样的失败——每轮都完整走一遍模型，几万 token
一轮，十轮就是几十万，而用户只看到「它一直在转」。

## 现象

Claude Code 跑测试失败 → 改一处 → 再跑 → 同样失败 → 再改同一个地方。或者：
`go build` 报错 → 它读文件 → 再 `go build` → 报同样的错。请求日志里是干净的 —— 每条
都是 200、都有正常 usage、都命中了某个模型。**从统计页完全看不出「这个会话已经空转了
十分钟」**，因为网关是逐条请求转发的，每条都合法。

## 为什么现在拦不住

| 现状 | 问题 |
|---|---|
| 网关逐请求无状态转发 | 看不到「这是第 5 次相同的工具调用」 |
| `ensureSessionHeader`（`client.go:712`）| 是给**上游**填 session header（opencode Go 需要），不是识别自己的会话 |
| `anthropic_api.go:182` | `is_error` 被弱化成 `[tool error] ` 前缀，结构化语义丢了 |
| `RequestLog`（`stats.go`）| 只记 tokens / 延迟 / 命中模型，没有「这轮做了什么工具调用」 |

缺的是三样：**会话身份**、**轮次签名**、**判定与拦截**。

## 设计

### 一、会话识别：三级回退

| 级别 | 依据 | 稳定性 |
|---|---|---|
| 1 | 请求头 `X-Session-ID` / `x-opencode-session` / `X-Conversation-ID` | 客户端显式给，最准 |
| 2 | 特征哈希：`client`（UA 检测出的 Claude Code / Codex / …）+ tools 定义的 hash + 首条 user 消息前 200 字符的 hash | 同会话稳定（首条消息和 tools 不随轮次变化） |
| 3 | 都没有 | **不判**。宁可不熔断，不能误杀 |

关键：第 2 级用**首条** user 消息而不是最后一条 —— 最后一条每轮都变，首条在整个会话里
固定，这正是能当身份用的原因。

### 二、窗口状态

照 `router_cooldown.go:19` 的 `modelCooldown` 范式：一份 map + 定期清理，不落盘。

```go
type sessionState struct {
	mu        sync.Mutex
	lastHash  string    // 上一次的轮次签名
	sameCount int       // 连续相同签名的轮数
	errCount  int       // 连续工具报错的轮数
	tripped   bool      // 当前是否处于熔断态
	trippedAt time.Time
	lastSeen  time.Time // 清理用：超过 idle 就从 map 里删掉
}

type roundSig struct {
	toolHash string // 本轮 tool_calls 的归一化签名
	toolErr  bool   // 本轮 tool_result 是否报错
	exitCode string // 从 tool_result 文本里抠出来的 exit code
}
```

每会话只占几十字节，`window` 不存历史轮次 —— 只存「当前连续计数」就够判定，省内存也
省得清理环形缓冲。

### 三、轮次签名怎么算

一次请求 = 一轮。「这一轮做了什么」从**请求体尾部**取：最后一条 assistant 消息的
`tool_calls`（模型上一轮决定做什么）+ 其后 role=tool 的消息（执行结果）。

```go
// 同一批 tool call，参数键序不同也算同一个：解析后排序再序列化。
func roundHash(calls []ToolCall) string {
	parts := make([]string, 0, len(calls))
	for _, c := range calls {
		parts = append(parts, c.Function.Name+"|"+normalizeJSON(c.Function.Arguments))
	}
	sort.Strings(parts) // 并行调用换顺序不算变化
	return shortSHA(parts)
}
```

`normalizeJSON` 递归按 key 排序后重新序列化 —— 模型两次写同样的参数、字段顺序不同，
必须判为同一个动作，否则永远判不出循环。

### 四、判定规则

| 规则 | 条件 | 为什么 |
|---|---|---|
| **循环** | `sameCount >= threshold`（默认 4） | 连续 4 轮完全相同的工具调用，几乎不可能是正常推进 |
| **连败** | `errCount >= threshold` | 连续 4 轮工具报错（`is_error` 或 exit code != 0） |
| **解除** | 签名变化 → `sameCount = 1`；工具成功 → `errCount = 0` | 任意一步有实质进展就重新计数 |

`mode` 可只开一种（`loop` / `error` / `both`，默认 `both`）。

**只统计带 tool result 的轮次**。纯对话请求（没有 tool_calls）不参与判定，直接清零 ——
否则反复问同一句话也会被拦。

### 五、动作：合成一条回答，而不是报错

这是整个设计里最容易做错的地方。**不能返回 4xx** —— agent 收到 4xx 会重试，等于把它
推进更紧的循环。正确做法是返回一条 **HTTP 200 的 assistant 消息**，内容是一段结构化
指令，让模型自己停下来：

```
ChatResponse{
    Choices: []ChatChoice{{
        Message:      Message{Role: "assistant", Content: breakerPrompt},
        FinishReason: "stop",
    }},
}
```

三个入口因此**一行都不用改**：`httpapi` 层照常做 `ToAnthropicResponse()` /
`writeJSON()`，协议转换自动正确。流式路径复用 `streamFallback`
（`stream_entry.go:33`）—— 它本来就是「把完整 resp 回放成 SSE」，正好用。

提示词（模型读英文更稳，用户也要能看懂，中英并列）：

```
[XYLEM_LOOP_BREAKER] Repeated identical tool call detected (4 rounds in a row) /
检测到连续 4 轮相同的工具调用。

Stop repeating this action. Do this instead:
1. Say what you are trying to achieve and what is blocking you.
2. Choose a different approach, or ask the user to intervene.
3. Do not retry the same tool call with the same arguments.

This message was produced by the gateway, not by the model.
```

最后一句是必须的：否则模型会以为这是自己说的话，可能顺着往下编。

### 六、恢复

| 情形 | 行为 |
|---|---|
| 熔断期间同会话再来 | 冷却期内直接再拦（不重复累计计数），冷却期外先放行一次 |
| 签名变化 / 工具成功 | 计数清零，正常放行 |
| 会话 idle 超过 `idle`（默认 10 分钟） | 从 map 删除，彻底重来 |
| 用户想强行继续 | 请求头 `X-Xylem-Breaker: off`，该请求不判 |

### 七、配置

```json
"breaker": {
  "enabled": true,
  "threshold": 4,
  "cooldown": "90s",
  "idle": "10m",
  "mode": "both"
}
```

| 字段 | 默认 | 含义 |
|---|---|---|
| `enabled` | `true` | 总开关 |
| `threshold` | `4` | 连续几轮判定熔断 |
| `cooldown` | `90s` | 熔断后的强制拦截窗口 |
| `idle` | `10m` | 会话状态多久没出现就回收 |
| `mode` | `both` | `loop` / `error` / `both` |

### 八、观测

- `RequestLog` 加 `breaker string`（`loop` / `error`，空表示没触发）
- 被拦截的请求照常记一条，`status=ok`、`tokens_in` 接近 0、`breaker` 有值 —— 一眼能看出
  「这一轮被网关挡了」
- 控制台请求明细标红；`xylem status` 显示「本会话已熔断 N 次」

## 改造点

| 文件 | 函数/结构 | 改动 |
|---|---|---|
| `internal/core/chat_types.go` | `Message` | 加 `ToolError bool`（保住 `is_error` 语义） |
| `internal/core/chat_types.go` | `ChatRequest` | 加 `SessionKey string`、`BreakerOff bool` |
| `internal/protocol/anthropic_api.go:182` | `anthropicTurn` | `is_error` 同时写进 `ToolError`，不只加前缀 |
| `internal/protocol/responses_api.go`、`core/chat_types.go:50` | content 解析 | 从 tool 结果文本里抠 exit code（`(?i)exit code[: ]+(\d+)`） |
| **`internal/core/loop_breaker.go`（新）** | `sessionState`、`Judge`、`breakerPrompt` | 会话识别、签名、判定、清理 |
| `internal/core/gateway.go:196` | `HandleChat` | `HandleChatInner` 之前判一次，命中就返回合成 resp |
| `internal/httpapi/stream_entry.go` | `StreamChatCompletions` / `StreamMessages` | 流式入口同样判定，命中走 `streamFallback` |
| `internal/core/stats.go` | `RequestLog`、`RecordRequest` | 加 `breaker` 字段 |
| `internal/web/` | 请求明细 | 显示熔断标记 |

## 优先级

| 级别 | 内容 | 理由 |
|---|---|---|
| **P0** | `ToolError` 保留 + 签名计算 + `loop` 规则 + 非流式拦截 | Claude Code 主路径就是非流式工具循环 |
| **P1** | 流式拦截（复用 `streamFallback`）+ `error` 规则 | 覆盖面补齐 |
| **P2** | 配置段 + `X-Xylem-Breaker: off` + 观测字段 | 可控、可查 |
| **P3** | 控制台标记 + 退出码解析增强 | 好用 |

## 验收

- [ ] 构造 4 轮相同 tool call 的请求序列，第 4 轮收到 200 + 熔断提示词，`finish_reason=stop`
- [ ] 第 4 轮换成不同参数 → 不拦，正常转发
- [ ] 连续 4 轮 `is_error: true` 的 tool_result → 按 `error` 规则拦下
- [ ] 没有 tool 的普通对话，重复 10 次 → 一次都不拦
- [ ] 流式请求命中时，客户端收到合法 SSE（含 `[DONE]`），不是错误帧
- [ ] `X-Xylem-Breaker: off` 时同序列一拦都不拦
- [ ] `stats.jsonl` 被拦的记录 `breaker` 有值、`tokens_in` 接近 0
- [ ] 60 分钟后 map 里没有残留会话（idle 回收生效）

## 明确不做的

- **不做语义判断**（不读代码内容、不判断「它在修什么」）—— 只看工具调用签名，能覆盖
  绝大多数死循环，且零额外 token
- **不自动换模型或换 prompt 重发** —— 那是路由和客户端的事，网关只负责让循环停下来
- **不落盘会话状态** —— 内存态，重启丢失可接受（重启后最多再空转 4 轮）
- **不跨机器共享** —— 单机网关，多实例部署时各判各的，误判成本只是少拦一次
- **不改客户端** —— 提示词走正常 assistant 消息，Claude Code / Codex 都能读

## 与其他设计的协调

### 与 trajectory-store 的协调

如果 breaker 拦截了请求，`trajectory.status` 应设为 `"aborted"`，`step_event` 打 `breaker=loop` 标记。这样「拦了多少次、拦得对不对」可以直接查。

### 与 knowledge-query 的协调

如果 breaker 已拦截，不执行知识库注入（避免在拦截响应上再叠加提示）。执行顺序：breaker check → (if tripped, return synthetic response) → knowledge inject → HandleChatInner。

### 流式入口顺序

breaker check 在最外层，拦截后直接 `streamFallback`，不进入 wrapped 路径。

## 风险：误杀

真实的重复调用确实存在（用户说「再跑一次测试」、`ls` 连着看两次目录）。防护：

1. **参数必须完全一致**（归一化后），换任何参数就不算
2. **必须连续**，中间有一次不同就清零
3. **阈值 4**，不是 2 —— 连做四次同一件事，正常流程里很少见
4. **带 tool result 才算一轮**，纯对话不受影响
5. **两个逃生口**：配置关、请求头关
6. 熔断只拦一轮，冷却过后自动给一次机会 —— 真需要继续的话，模型换个说法就能过去

最坏情况是「少省一次钱」，而不是「活干不下去」。
