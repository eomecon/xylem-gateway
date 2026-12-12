# 死循环熔断设计

## 触发

老板给了一段方案：内存里维护轻量 SessionState，连续 N 轮高度相似的 Tool Call 或连续
工具报错就拦截，返回结构化提示词逼模型停手。要我先写文档。

## 结论先行

- 网关**没有任何会话概念**：`ensureSessionHeader` 是给上游填 header 的，不是识别自己的会话。
- 一次请求就是一轮，「这一轮做了什么」要从**请求体尾部**取（最后一条 assistant 的
  `tool_calls` + 其后的 role=tool 消息），不需要自己维护历史。
- 拦截必须返回 **HTTP 200 的 assistant 消息**，不能返回 4xx —— 4xx 会让 agent 重试。
- 三个入口都汇聚到 `core.HandleChat` / 两个流式函数，**拦截点只有三处**，且合成
  `ChatResponse` 后各协议转换一行都不用改。
- 流式拦截直接复用 `streamFallback`（它本来就是「把完整 resp 回放成 SSE」）。

## 路径

**1. 先确认网关自己有没有会话身份**

```bash
grep -rn "ensureSessionHeader|SessionID|X-Session" --include="*.go" internal/ | grep -v _test
```

7 处命中，全是 `ensureSessionHeader(httpReq)` —— 读 `client.go:712` 的注释：「fills in a
session header for upstream: opencode Go returns 400 without x-opencode-session」。
**是给上游的，不是自己的。** 会话概念要从零建。

**2. 找工具结果在哪解析、`is_error` 有没有保住**

```bash
grep -rn "IsError|is_error|ToolCallID" --include="*.go" internal/ | grep -v _test
```

`anthropic_api.go:182`：
```go
if b.IsError && out != "" {
    out = "[tool error] " + out
}
results = append(results, core.Message{Role: "tool", ToolCallID: b.ToolUseID, Content: out})
```
结构化的 `is_error` 被降级成文本前缀，`core.Message` 里没有对应字段 → 判定时只能靠
字符串嗅探。**要在入口把它保住。**

**3. 找请求级拦截的唯一插入点**

```bash
grep -n "func.*Chat\|func.*Messages\|func.*Responses" internal/httpapi/handlers.go
grep -n "func HandleChat" internal/core/gateway.go
```

`handlers.go:43/72/107` 三个入口 → 全部走 `core.HandleChat`（`gateway.go:196`）或
`StreamChatCompletions` / `StreamMessages`。**拦截只要在这三处生效，就覆盖了全部协议。**

**4. 确认拦截响应怎么发才不会被当成错误**

读 `stream_entry.go:33` 的 `streamFallback` —— 注释写着「replays a completed answer as a
stream」，正是为「完整 resp 回放成 SSE」准备的。合成一条 `ChatResponse` 交给它，
客户端看到的是合法流。

## 关键发现

| 发现 | 证据 |
|---|---|
| `HandIIeChat` 只有 6 行，`HandleChatInner` 才是真正干活的 | `gateway.go:196-207` |
| 内存状态已有成熟范式，照抄即可 | `router_cooldown.go:19` 的 `modelCooldown` + `:199` 的 idle 删除 |
| 请求日志已能记任意扩展字段，加 `breaker` 不用改读写 | `stats.go` 的 `RequestLog`，旧行缺字段不影响读取 |
| 首条 user 消息是天然会话指纹 | 多轮对话里它不变，而最后一条每轮都变 |
| 归一化 JSON 是签名正确的前提 | 模型两次写同样参数、字段序不同，不归一化就永远判不出循环 |

## 弯路

**1. 一度想「无状态尾部检测就够了」，推翻了一半**

第一反应：请求体里本来就带着全部历史，扫尾部连续相同的 `(tool_calls, tool_result)`
对就能判循环，不需要任何内存状态。

这个思路对，但**不够**：客户端会压缩历史（Claude Code 有 context compaction），压缩后
早期的轮次就没了，无状态检测会误判成「刚开始」。所以最终设计成两者结合 —— 内存窗口
记「连续计数」，请求体尾部提供「这一轮的签名」。老板要 SessionState 是对的。

**2. 把 `ensureSessionHeader` 误当成「网关有会话概念」**

第一次 grep 看到 7 处 `ensureSessionHeader` 命中，一度以为会话身份已经有了、只差用起来。
读注释才发现方向反了：它是**往外发**请求时给上游补 header（opencode Go 不收没有
`x-opencode-session` 的请求），网关对自己这边的请求一无所知。教训：**名字里带 session
的函数，先看它作用在入站 request 还是出站 request。**

## 捷径

判断「网关能在哪个层级插入一个请求级行为」，四步：

```bash
# ① 三个入口 handler
grep -n "^func [A-Z]" internal/httpapi/handlers.go

# ② 它们共同调用的域函数（拦截点候选）
grep -n "^func Handle\|^func Stream" internal/core/*.go internal/httpapi/*.go

# ③ 已有的内存状态范式（照抄风格，别发明）
grep -rn "type .* struct {" internal/core/router_cooldown.go | head

# ④ 能否复用「完整 resp → 流」的回放
grep -n "func streamFallback" internal/httpapi/stream_entry.go
```

判读规则：

- 拦截返回**合成响应**而不是 error → 三个入口的协议转换零改动
- 要改 `core.Message` 字段的话，先查 `decodeContent`（`chat_types.go:50`）会不会吃掉它
- 内存状态一律带 `lastSeen` + 定期删除，否则长跑进程只增不减

## 遗留

- 退出码解析只能靠正则嗅探 tool_result 文本（`Exit code: 1` 这类），不同 agent 的写法
  可能不一样，需要抓真实 Claude Code / Codex 的输出样本确认
- 阈值 4 是拍的，上线后要看 `breaker` 命中记录校准：拦太多说明误杀，拦不到说明放太松
- 多实例部署时各判各的，同一会话被负载均衡打散会削弱效果，暂不处理
