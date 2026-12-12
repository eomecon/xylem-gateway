# Prompt Caching 适配调研

## 触发

老板要「深度适配多厂商 Prompt Caching 协议：阿里云百炼、字节、腾讯、DeepSeek、OpenCode Go」。
先写设计文档，同时留下这份轨迹。

## 结论先行

- **请求侧的 cache_control 在网关里从入口丢到上游，一处都没留**（非测试代码 0 命中）。
- 响应侧反而是完整的：三种上游口径都能读，只是只读不写。
- 改造的关键不是「支持多少家」，而是**让内部表示能承载缓存意图** —— 现在 content 被
  拍平成 string，断点无处表达。
- 五家分三类：**显式断点型**（Anthropic、百炼）、**全自动型**（OpenAI、DeepSeek、
  豆包隐式）、**亲和型**（豆包、腾讯靠 `prompt_cache_key`）。
- 最大收益点是 P0：Claude Code 的 tools+system 几万 token，每轮都在全量重算。

## 路径

**1. 先摸清仓库里有没有这套东西**

```bash
grep -rn "cache_control|cached_tokens|prompt_cache" --include="*.go" internal/
```

20 处命中，全在 `cache_stats_test.go`、`client.go`、`chat_types.go`、`stream.go`、
`responses_api.go` —— 都是**读 usage** 的地方。

**2. 反向确认「请求侧到底有没有」**

```bash
grep -rn "cache_control|CacheControl|ephemeral" --include="*.go" internal/ | grep -v _test
```

**0 命中。** 这一条就把结论钉死了：只有读，没有写。

**3. 找丢在哪三处**

- `internal/core/chat_types.go:11` —— `Message.Content string`
- `internal/core/chat_types.go:58` —— `decodeContent()` 把 parts 拼平
- `internal/protocol/anthropic_api.go:47` —— `anthropicBlock` 无 `CacheControl`
- `internal/core/stream_anthropic.go:141` —— 上游 payload 重建，`system` 是 string

**4. 确认上游是重建而非透传**（这一步决定改造量）

```bash
grep -n "payload := map\[string\]any|json.Marshal(payload)" internal/core/*.go
```

`client.go:254`、`stream.go:320`、`client.go:418`、`stream_anthropic.go:163` —— 四处
全是重建。意味着「加个字段透传下去」是不可能的，必须在序列化时显式构造。

**5. 外部协议调研（按厂商找官方文档）**

| 厂商 | 官方页 |
|---|---|
| 百炼 | `help.aliyun.com/zh/model-studio/explicit-cache-qwen4` |
| 豆包方舟 | `docs.volcengine.com/docs/ark/context-cache` |
| 腾讯 TokenHub | `cloud.tencent.com/document/product/1823/131410` |
| DeepSeek | `api-docs.deepseek.com/zh-cn/guides/kv_cache.md` |
| Anthropic | `docs.anthropic.com/en/docs/build-with-claude/prompt-caching` |
| OpenCode Go | `docs.litellm.ai/blog/opencode-go`（官方页是空的，只有 LiteLLM 的接入文章有内容） |

## 关键发现

| 发现 | 证据 |
|---|---|
| 百炼的 OpenAI 兼容接口**明确兼容 `cache_control`**，等价于它的 `prompt_cache_breakpoint` | 百炼文档原文：「OpenAI 兼容 Chat Completions 接口原有的 `cache_control` 内容块标记继续兼容」 |
| Anthropic 新增**顶层自动缓存**：请求体顶层一个 `cache_control`，断点自动前移 | Anthropic 文档：「Add a single `cache_control` field at the top level of your request」 |
| 豆包 Messages 入口的 `cache_creation_input_tokens` **恒为 0** | 方舟文档：「该字段表示隐式缓存读取量，不表示存在可配置的显式缓存入口」 |
| 腾讯没有块标记，只有 `prompt_cache_key` + `X-Session-ID` | TokenHub「提升 Cache 命中率指南」全篇只有一个抓手：前缀稳定 + 亲和键 |
| OpenCode Go 是**托管模型服务**，不是协议；LiteLLM 的做法是转发 `x-opencode-session` | LiteLLM 博客：`opencode_go/` provider + session 透传 |
| 前端已把 `cached_tokens` 渲染出来，缺的是请求侧 | `internal/protocol/responses_api.go:251`、`anthropic_api.go:330` |

## 弯路

**1. `search_files` 的返回结构踩空**

在 `execute_code` 里对 `m['line']` 调 `.strip()` 崩了 —— 那个字段是 `int`（行号），
文本在 `line_text`。**改用 `terminal` + `grep -rn` 更省事**，输出可直接读。

**2. 差点误判 `config/example.json` 不在仓库**

`ls config/` 只看到 `config.json`（600，真实凭据），以为模板文件不存在。
**实际上 `.gitignore` 挡了目录，但文件被强制跟踪**：

```bash
git ls-files config/     # → config/example.json 在这里
```

教训：**判断一个文件是否入库，用 `git ls-files`，不要用 `ls`。**

**3. 官方文档页取不到内容就换二手来源**

`opencode.ai/docs/console/go` 抓下来是空的（JS 渲染）。LiteLLM 那篇博客反而讲清了
它是「Go / Go Plus 订阅的托管多厂商服务」，以及 session header 怎么传。**二手来源
在接入细节上常常比官方产品页更有用。**

## 捷径

下次要给网关加「某个协议字段」的适配，按这四步走，五分内定位完：

```bash
# ① 字段有没有被处理（排除测试）
grep -rn "<字段名>" --include="*.go" internal/ | grep -v _test

# ② 入口结构体有没有这个字段
grep -n "type .*Block struct|type .*Request struct" internal/protocol/*.go

# ③ 入口转换函数在哪
grep -n "func ToChatRequest|func ToAnthropicResponse|func ToResponses" internal/protocol/

# ④ 上游是透传还是重建（决定改造量）
grep -n "payload := map\[string\]any|json.Marshal(payload)" internal/core/*.go
```

判读规则：

- ③④ 都在 `internal/core/client.go` 和 `stream_anthropic.go` → 改造=「在序列化处显式构造」
- `Message.Content` 是 string → 块级信息一定已经丢了，别指望透传
- 有 `_test.go` 覆盖三口径 usage → 响应侧不用动

## 遗留

- P0 之后要实测：Claude Code 直连 vs 经网关的 `cache_read_input_tokens` 对比，把省下的
  金额算出来（现在只有定性结论）。
- 豆包/腾讯的亲和键取法还没定：`X-Session-ID` 不一定存在，请求指纹（tools hash +
  system hash）是备选，需要确认它与厂商的「会话」语义是否等价。
- 百炼的 `prompt_cache_breakpoint` 与 `cache_control` 是否行为完全一致，文档说「用法相同」，
  但没给差异说明，实测一轮更稳。
