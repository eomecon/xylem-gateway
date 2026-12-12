# 多厂商 Prompt Caching 适配

本文是设计的**规范来源**。写它是因为一笔看不见的钱：Claude Code 通过网关打模型时，
**每一轮都在全量计费** —— 客户端明明发了 `cache_control`，网关收到就丢了，上游从没
见过它。

## 现象

Claude Code 启动时把 tools 定义和 system prompt（通常几万 token）放在请求最前面，
每轮追加用户消息。直连 Anthropic 时这部分命中缓存，`cache_read_input_tokens` 是几万。
经 xylem 转发后：

- 上游收到的请求里**没有任何 `cache_control`**
- 每轮 `input_tokens` 都是全量
- 网关的统计页看到的是「缓存命中 0」

Codex CLI（Responses 协议）、OpenCode、omp 同理 —— 它们各自的客户端缓存标记也一并丢失。

## 证据：请求侧从头到尾没有 cache_control

`grep -rn "cache_control" --include="*.go" internal/ | grep -v _test` → **0 命中**。
三个环节各丢一次：

| 环节 | 位置 | 丢在哪 |
|---|---|---|
| 入口解析 | `internal/core/chat_types.go:11`、`:50` | `Message.Content` 是 `string`，`decodeContent()` 把 block 数组的 text 拼成一个串，其余字段丢弃 |
| Anthropic 入口 | `internal/protocol/anthropic_api.go:47` | `anthropicBlock` 没有 `CacheControl` 字段，`json.Unmarshal` 静默忽略 |
| 上游序列化 | `internal/core/stream_anthropic.go:135`（payload 在 :141） | 从 `core.ChatRequest` 重建 payload，`payload["system"]` 是 string，无处挂标记 |

响应侧反而是完整的：`ChatResponseUpstream.cachedTokens()` 已经能读三种口径
（OpenAI `prompt_tokens_details.cached_tokens`、Anthropic `cache_read_input_tokens`、
DeepSeek `prompt_cache_hit_tokens`），见 `cache_stats_test.go:11`。

**结论**：网关会统计别人送的缓存，但从不主动要缓存。

## 各厂商协议（核对官方文档）

| 厂商 | 显式标记 | 自动缓存 | 响应字段 | 关键约束 |
|---|---|---|---|---|
| **Anthropic** | block 级或顶层 `cache_control:{"type":"ephemeral","ttl":"5m"\|"1h"}` | 顶层一个字段，断点自动放到最后一个可缓存块并随对话前移 | `cache_read_input_tokens` / `cache_creation_input_tokens` | 前缀顺序 `tools → system → messages`，最多 4 个断点，20 块回看 |
| **OpenAI** | 无 | 自动（>1024 tokens） | `prompt_tokens_details.cached_tokens` | 无需参数 |
| **百炼** Qwen4 / kimi-k3 | `cache_control`（明确兼容 OpenAI 块标记）或 `prompt_cache_breakpoint:{"mode":"explicit"}` | 隐式；也可开自动缓存 | `cached_tokens` | content **必须是数组**；最小 1024；TTL `5m`/`1h` |
| **豆包**方舟 | 隐式自动不可关；`prompt_cache_key` 做路由亲和；显式 Context API 另行计费 | 是 | Chat `prompt_tokens_details.cached_tokens`；Responses `input_tokens_details.cached_tokens`；Messages `cache_read_input_tokens` | Messages 入口 `cache_creation_input_tokens` 恒为 0 |
| **DeepSeek** | 无 | 全自动，按「缓存前缀单元」完整匹配 | `prompt_cache_hit_tokens` / `prompt_cache_miss_tokens` | 尽力而为，不保证命中 |
| **腾讯** TokenHub | `prompt_cache_key`（请求体）+ `X-Session-ID`（header） | 隐式，有 TTL | 指南未列，按 OpenAI 兼容口径读 | 前缀稳定是唯一抓手 |
| **OpenCode Go** | 由下游决定；LiteLLM 的做法是转发 `x-opencode-session` | — | — | 托管多厂商订阅服务（Go / Go Plus） |

三类形态决定了适配方式：

1. **显式断点型**（Anthropic、百炼）：必须把客户端的标记送到上游，否则不缓存。
2. **全自动型**（OpenAI、DeepSeek、豆包的隐式缓存）：不需要标记，但**必须剥离**非本家的
   标记（否则 400），并保持前缀稳定。
3. **亲和型**（豆包、腾讯）：没有块标记，靠 `prompt_cache_key` / `X-Session-ID` 把同
   一对话路由到同一实例。网关天然持有会话信息，这是它能比客户端做得更好的地方。

## 现状里已经有的，以及缺的

| 已有 | 做什么 | 缺什么 |
|---|---|---|
| `Usage.CachedTokens` | 统一三种上游的命中口径 | 只读不写 |
| `stats.jsonl` | 每次请求记 prompt / completion / cached | 没有 cache_write，无法区分「未命中」与「不支持」 |
| `ChatRequest.Headers` | 透传入站 header | `X-Session-ID` 没被用于缓存亲和 |
| `decodeContent()` | 兼容 string / parts 两种 content | 拼平后 block 边界消失，断点无从表达 |

## 设计

### 一、内部表示：`CacheIntent`

不把 `Message.Content` 改成 parts —— 那会波及全部协议转换与 golden 测试，而收益是块的
细粒度断点，coding agent 场景用不上。缓存是**前缀**语义，用「哪些位置之前可以缓存」
表达就够了：

```go
// CacheIntent 是请求侧的缓存意图：从客户端带入，按上游能力翻译，不作为响应字段回传。
type CacheIntent struct {
	Tools   bool     // tools 定义整体可缓存
	System  bool     // system 前缀可缓存
	Breakpoints []int // 消息下标（0-based），表示「到这条消息末尾」是一个缓存断点
	Explicit bool    // true = 客户端给了 cache_control；false = 网关按配置推断
	TTL     string   // "5m" / "1h" / 空
}
```

挂在 `ChatRequest` 上：

```go
Cache *CacheIntent `json:"-"`
```

`tools` 与 `system` 单独立字段，因为它们是**最大且最稳定**的缓存对象 —— Claude Code 的
tools + system 通常几万 token，命中一次就省一次全量。

### 二、入口解析

**Anthropic 入口**（`anthropic_api.go`）：

- `anthropicBlock` 加 `CacheControl json.RawMessage`
- `AnthropicIncomingRequest` 加顶层 `CacheControl json.RawMessage`（对应 Anthropic 的
  自动缓存）
- `anthropicText()` 拆出 `anthropicBlocks()`：保留文本的同时，记录末块是否带
  `cache_control`
- `ToChatRequest()`：
  - system 块数组末块带标记 → `CacheIntent.System = true`
  - `tools` 末项带标记 → `CacheIntent.Tools = true`
  - 某条消息的末 block 带标记 → 记入 `Breakpoints`
  - 顶层 `cache_control` → `Explicit = true`，`Breakpoints = [len(messages)-1]`

**OpenAI 入口**：content parts 里的 `cache_control`（百炼扩展）同样收进 `CacheIntent`。
普通 OpenAI 客户端不带这个字段，`CacheIntent` 为 nil。

**Responses 入口**：`auto` 模式下按「最后一条消息」推断一个断点（Anthropic 自动缓存
的等价物），由上游序列化层决定要不要真的发。

### 三、上游序列化

| 上游类型 | 做法 |
|---|---|
| **Anthropic** | system → block 数组，末块挂 `cache_control`；tools 末项挂；断点消息 content 数组化，末块挂。客户端完全没给意图且 `mode=auto` 时，用**顶层** `cache_control`（Anthropic 自动缓存，一个字段覆盖前缀，随对话前移） |
| **百炼** | content 数组化，透传 `cache_control`；`mode=auto` 且客户端没给时，同样在末条消息挂一个 |
| **豆包 / 腾讯** | 剥离 `cache_control`；注入 `prompt_cache_key`（值取 `X-Session-ID`，没有则用请求指纹），腾讯另转发 `X-Session-ID` header |
| **OpenAI / DeepSeek** | 剥离 `cache_control`，靠上游自动缓存 |

关键点：**系统提示和 tools 必须放在最前，且逐轮不变** —— 这是三家自动缓存共同的命中
前提。网关不重排 messages，只做协议转换，这一点已经满足。

### 四、配置

```json
"cache": {
  "mode": "auto",
  "ttl": "5m",
  "prompt_cache_key": ""
}
```

| 字段 | 取值 | 含义 |
|---|---|---|
| `mode` | `auto`（默认） | 客户端没给标记时，按上游能力注入（Anthropic/百炼挂标记，豆包/腾讯注亲和键） |
| | `passthrough` | 只翻译客户端明确给出的标记，不推断 |
| | `off` | 一律剥离，不发任何缓存字段 |
| `ttl` | `5m` / `1h` / 空 | Anthropic、百炼的有效期；空则用厂商默认 |
| `prompt_cache_key` | 字符串 / 空 | 亲和键固定值；空则按 `X-Session-ID` → 请求指纹依次回退 |

### 五、观测

- `stats.jsonl` 每条加 `cache_write`（Anthropic `cache_creation_input_tokens`、百炼的
  创建量），与已有 `cached` 并列
- 控制台请求明细显示「命中 / 写入 / 未命中」三态；上游不支持缓存时显示「—」而不是 0
- `xylem status` 增加会话级命中率（最近 N 条请求的 `cached / prompt`）

## 改造点

| 文件 | 函数 | 改动 |
|---|---|---|
| `internal/core/chat_types.go` | `ChatRequest` | 加 `Cache *CacheIntent`；`Usage` 加 `CacheWriteTokens` |
| `internal/protocol/anthropic_api.go:47`、`:65` | `anthropicBlock`、`ToChatRequest` | 加 `CacheControl` 字段；解析 system/tools/消息断点 |
| `internal/protocol/anthropic_api.go` | `anthropicText` | 拆出带块信息的版本 |
| `internal/core/stream_anthropic.go` | `streamAnthropic` | system 数组化 + 挂标记；auto 模式顶层 `cache_control` |
| `internal/core/client.go:489` | `anthropicToolMessages` | 末块挂标记；非流式 `AnthropicChatClient` 同步 |
| `internal/core/client.go` | `ChatClient`（OpenAI 方向） | 百炼：content 数组化透传；豆包/腾讯：剥离 + 注 `prompt_cache_key` |
| `internal/core/config_api.go` | 配置结构 | 加 `cache` 段 |
| `internal/core/stream.go`、`client.go` | usage 解析 | `CacheWriteTokens` |
| `internal/web/` | 控制台 | 三态显示 |

## 优先级

| 级别 | 内容 | 为什么这个顺序 |
|---|---|---|
| **P0** | Anthropic 入口 → Anthropic 上游透传 | Claude Code 是主用户，tools+system 几万 token，收益最大；改动集中在两个文件 |
| **P1** | OpenAI/Responses 入口 → Anthropic 上游 auto 注入顶层 `cache_control` | 一个字段换全量覆盖，成本极低 |
| **P2** | 百炼 content 数组化 + 透传 | Qwen4 / kimi-k3 用户 |
| **P3** | 豆包 / 腾讯 `prompt_cache_key` 注入 | 国产三家靠亲和命中，网关有会话信息是优势 |
| **P4** | OpenCode Go session header + 控制台命中率 | 观测闭环 |

## 验收

- [ ] Claude Code 经网关打 Anthropic 上游，第二轮起 `cache_read_input_tokens > 0`，且与直连时的量级一致
- [ ] 同一请求在 `mode=off` 下不带任何缓存字段，上游行为与改造前完全一致（回归）
- [ ] 打 OpenAI / DeepSeek 上游时请求体里没有 `cache_control`（剥离生效，不产生 400）
- [ ] 百炼上游收到数组 content，且 `cache_control` 保留
- [ ] `mode=passthrough` 下客户端没给标记就不注入（可预测性）
- [ ] `stats.jsonl` 能区分「未命中（cached=0，cache_write>0）」与「上游不支持（两者皆无）」

## 明确不做的

- **不改 `Message.Content` 为 parts 结构** —— 块级极小粒度断点收益低，改动面大
- **不做缓存内容的管理**（预热、失效、跨用户共享）—— 各家语义不同，超出网关职责
- **不代理显式 Context API**（豆包的按存储计费那一套）—— 是另一套计费模型，先不碰
- **不改客户端** —— Claude Code 等自己会发标记，网关只负责不丢
