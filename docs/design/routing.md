# 路由

请求里的 `model` 字段决定怎么选上游：

| 写法 | 行为 |
|---|---|
| `auto` 或留空 | 按 `routing.preference` 选型（`quality` / `cost` / `balanced`），并跳过上下文窗口不足的模型 |
| 具体模型名，如 `deepseek-v4.1-flash` | 跨厂商按优先级精确匹配 |
| `provider:model`，如 `opencode:deepseek-v4.1-flash` | 锁定该厂商，不跨厂商兜底 |
| 未知模型名，如 `xylem-auto-1.1` | 视为 `auto`，方便 Agent 写自定义别名 |

## 选型

`preference` 决定打分权重：

- `quality`：偏高质量（`quality` 字段）
- `cost`：偏低成本（`cost` 字段）
- `balanced`：两者折中，兼顾 `latency_ms`

`preference_order` 列出厂商优先顺序；`routing.strategy` 可取 `priority`（按顺序）或 `round_robin`（轮转）。
控制台「路由规则」页可切换这两项。

## 兜底

- 首选厂商请求失败后，按 `fallback_chain` 依次尝试下一家
- 同一厂商配置了多账号（多个 provider 条目同名或 `accounts`）时，在厂商内轮转
- `provider:model` 写法不兜底：目标厂商失败直接返回错误

## 停用

厂商与模型都支持 `enabled: false`：

- 停用项不出现在 `/v1/models`
- `auto`、具体模型名、`provider:model` 三种寻址都不会选中停用项
- 未写 `enabled` 视为启用（旧配置无需迁移）

## 上下文窗口

模型可配置 `max_context`。`auto` 选型时会估算请求 tokens，上下文不足的模型被跳过；
剩余候选为空则返回错误，而不是硬塞给放不下的模型。
