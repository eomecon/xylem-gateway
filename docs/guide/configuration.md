# 配置

配置文件默认在 `~/.xylem/config.json`（保存时统一两空格缩进）：

- 目录权限 `0700`，文件权限 `0600`
- 环境变量 `AI_GATEWAY_CONFIG` 可指定其他路径
- 网关**不会自动创建**配置，缺失时启动报错

## 示例

见 [`config/example.json`](../../config/example.json)：

```json
{
  "api_key": "sk-<平台 key：客户端 → 网关>",
  "language": "zh",
  "providers": [
    {
      "name": "opencode",
      "api_type": "openai",
      "base_url": "https://opencode.ai/inference/go/v1",
      "api_key": "<厂商 key>",
      "timeout_ms": 120000,
      "models": [
        { "name": "deepseek-v4.1-flash", "display": "DeepSeek V4.1 Flash",
          "quality": 0.8, "cost": 0.02, "latency_ms": 900,
          "max_context": 128000, "max_output_tokens": 64000 }
      ]
    }
  ],
  "routing": {
    "preference": "balanced",
    "strategy": "priority",
    "preference_order": ["opencode"],
    "fallback_chain": ["opencode"],
    "context_guard_percent": 80
  }
}
```

## 上下文守卫

`routing.context_guard_percent` 是一个百分比（1–100，缺省关闭）。估算 prompt 达到所选模型 `max_context` 的该比例时，
网关直接返回 400 `context_length_exceeded`，不转发上游。

压缩是 Agent 自己的动作：Claude Code、Codex、OpenCode、omp 都内置 auto-compact，检测到上下文超限就会压缩历史并重试。
网关提前一段时间触发这个信号，比让上游在中途截断历史或报错更可控。取值要在 Agent 自己的压缩阈值**以下**，
留出压缩所需的余量（常见 70–85）。

注意这是"提前拦截"而不是"更多窗口"：`max_context` 填得比上游真实窗口大时，守卫不会起到保护作用。

## 谁决定压缩点

压缩阈值由 **Agent 自己的窗口配置**决定，网关只能用两种方式影响它：

1. **`xylem setup` 写入每个 Agent 的窗口与压缩阈值**（推荐，都是实测确认的配置项）：

   | Agent | 窗口 | 压缩触发 |
   |---|---|---|
   | Claude Code | `CLAUDE_CODE_MAX_CONTEXT_TOKENS` | `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` |
   | Codex CLI | `model_context_window` | `model_auto_compact_token_limit` |
   | OpenCode | `models.<id>.limit.context` | 同字段派生的 auto-compact window |
   | omp | `models[].contextWindow` | 按窗口比例推导 |

   `xylem setup` 会把窗口取成 `/v1/models` 里该 Agent 实际要用的那个模型的 `context_window`，
   压缩阈值取 **输入预算的 80%**（预算 = 窗口 − `max_output_tokens`），这样 Agent 会在网关守卫
   触发之前自己压缩。此前按总窗口算阈值，prompt + 回复一起会超出真实上限。

2. **网关的 `context_guard_percent` 作为兜底**：Agent 没配窗口、或配置被改坏时，
   网关按 **输入预算** 提前拦截，返回 `context_length_exceeded` 让 Agent 压缩。
   错误信息里的数字是实际越过的阈值，不是窗口本身。

网关本身无法强制压缩：压缩是 Agent 的行为（把历史摘要成更短的上下文），网关只能发信号。
另外各家 Agent 的压缩触发点都是固定语义（比例或绝对 token），并不随版本号变化；写进配置即可，
不需要跟版本。

## 模型元数据下发

`/v1/models` 的每个条目同时给出两套字段：网关自有的 `provider` / `name` / `max_context`
（CLI 用），以及 OpenAI 风格的 `id` / `object` / `context_window` / `max_input_tokens` /
`max_output_tokens`（Agent 读模型目录时用）。这样 Agent 不必猜窗口大小。

`max_input_tokens` = `context_window` − `max_output_tokens`，即 prompt 实际可用的空间。
prompt 和回复共用一个窗口，只给总窗口会让客户端以为整窗都能塞历史（LiteLLM 同样分开下发
`max_input_tokens` / `max_output_tokens`）。

**`xylem-v1` 别名**（auto 选型）始终出现在列表首位。它的窗口取所有启用模型里的**最小值**：
auto 可能路由到其中任意一个，报最大窗口会让 Agent 攒出落到的模型装不下的历史。
需要固定成别的值时，配置 `routing.auto_context_window`。

## max_tokens 的处理

| 情况 | 行为 |
|---|---|
| 请求未传 `max_tokens` | 不下发，交给上游决定。**不补默认值** —— 补任何常数都会截断长生成（LiteLLM / OpenRouter / one-api 都是透传） |
| `max_tokens` 超过模型上限 | 静默夹到上限，并在响应头 `X-Xylem-Max-Tokens-Clamped` 里说明原值和实际值 |
| `max_tokens` 在范围内 | 原样透传 |

夹取而不是报错，是为了不让一句话因为超限就中断整轮；但夹取必须可见，否则调用方会把
「模型自己停了」当成正常结束。

## 统计文件

请求统计单独存放在 `~/.xylem/stats.jsonl`，每行一条请求记录（时间、来源、客户端、请求模型、实际路由、状态、耗时、tokens）。重启后从该文件恢复计数与最近 200 条记录；超过 5000 行时自动截断到最近 2000 行。删除该文件即可清零。

## 字段

**顶层**

| 字段 | 说明 |
|---|---|
| `api_key` | 客户端访问网关用的 key；留空则不校验推理入口 |
| `language` | 界面语言 `zh` / `en`；留空则跟随系统 |
| `providers[]` | 厂商列表 |
| `routing` | 选型策略 |

**provider**

| 字段 | 说明 |
|---|---|
| `name` | 厂商名，也是 `provider:model` 的前缀 |
| `api_type` | `openai` 或 `anthropic` |
| `base_url` | 上游地址，需包含版本段，如 `.../v1` |
| `api_key` | 厂商 key |
| `timeout_ms` | 单次请求超时 |
| `enabled` | 缺省启用，`false` 停用 |
| `models[]` | 该厂商可用模型 |

**model**

| 字段 | 说明 |
|---|---|
| `name` | 上游真实模型名 |
| `display` | 控制台显示名，留空用 `name` |
| `quality` / `cost` / `latency_ms` | 选型权重，0–1 / 相对成本 / 毫秒 |
| `max_context` | 上下文窗口，供 `auto` 过滤与上下文守卫使用 |
| `max_output_tokens` | 输出上限，随 `/v1/models` 下发给 Agent，用于推算自己的窗口预算 |
| `enabled` | 缺省启用，`false` 停用 |

**routing**

| 字段 | 说明 |
|---|---|
| `strategy` | `priority`（默认）或 `round_robin` |
| `preference` | `quality`（默认）/ `cost` / `balanced` / `intent`（按任务意图划质量带，见[路由](../design/routing.md)） |
| `preference_order` / `fallback_chain` | 厂商优先级与兜底顺序 |
| `context_guard_percent` | 上下文守卫阈值百分比，缺省关闭 |

## 语言

- 解析顺序：`--lang` > `XYLEM_LANG` > 配置里的 `language` > 系统语言（`LC_ALL` / `LC_MESSAGES` / `LANG`）
- 系统语言不是中文时使用英文
- `xylem lang <zh|en>` 会把选择写回本文件；控制台右上角的切换按钮同样写入

## 密钥处理

- `GET /api/config` 返回时对 `api_key` 打掩码
- 保存时若字段仍是掩码值，则保留原值（避免控制台把 key 写坏）
- 配置里含平台 key 与厂商 key：不要提交、不要打印、不要写进日志

## 迁移

旧版本把 `config.json` 放在仓库根目录。启动时若发现旧文件且 `~/.xylem/config.json` 不存在，
会自动迁移并在终端提示；旧文件保留不动。
