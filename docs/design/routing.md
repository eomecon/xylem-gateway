# 路由

请求里的 `model` 字段决定怎么选上游：

| 写法 | 行为 |
|---|---|
| `auto` 或留空 | 先判定意图，再按「质量带 + 成本/延迟」评分选型，并跳过上下文窗口不足的模型 |
| 具体模型名，如 `deepseek-v4.1-flash` | 跨厂商按厂商顺序精确匹配 |
| `provider:model`，如 `opencode:deepseek-v4.1-flash` | 锁定该厂商，不跨厂商兜底 |
| 未知模型名，如 `xylem-auto-1.1` | 视为 `auto`，方便 Agent 写自定义别名 |

## 顺序即优先级

配置里 `providers` 数组的顺序就是厂商优先级，也是失败兜底顺序：

- 请求从上到下尝试厂商；某家失败（含其全部模型）自动换下一家
- 控制台厂商页可拖动卡片或点 `↑` `↓` 调整，保存后立即生效
- 模型数组的顺序只在评分相同时决定先后（稳定排序），同样可拖动或用按钮调整
- 旧配置的 `routing.preference_order` 仍被读取一次，之后以数组顺序为准，保存时该字段被丢弃
- `routing.fallback_chain`、`routing.strategy`（含 `round_robin`）与「路由规则」页已移除

## 意图

每条请求先分类，分类结果记入请求留痕（`intent`）和统计（`by_intent`）：

| 意图 | 判定信号 |
|---|---|
| `long` | 对话内容 ≥ 200KB（约 50k tokens 英文 / 60–100k tokens 中文） |
| `code` | 带 `tools` 定义（Agent 回合），或最后一条用户消息命中代码/报错类关键词 |
| `reasoning` | 最后一条用户消息命中分析、权衡、为什么类关键词 |
| `chat` | 其余情况 |

分类只看**最后一条用户消息**加请求形状（工具、体积），不看系统提示和历史：Agent 的系统提示每轮都带代码词汇，扫描全文会让所有请求都变成 `code`。规则见 `internal/core/router_intent.go`。

## 评分

同一厂商的候选模型按意图打分：

```
score = 质量带内(0 或 -10+quality) + 成本权重×(1-归一成本) + 延迟权重×(1-归一延迟) - 健康惩罚
```

- **质量带**：低于「最高质量 × (1-band)」的模型排到带外（`-10+quality`），带外模型按质量排序，仍留在候选里兜底
- 成本、延迟在**本次候选集内**做 min-max 归一，权重才有意义
- 延迟优先用实时健康统计的均值，没有时用模型配置的 `latency_ms`
- 健康惩罚 = 错误率 × 2（样本 ≥ 5 才计），故障模型排后但不剔除

默认权重（`routing.intent` 可按意图覆盖，未写字段保留默认）：

| 意图 | 质量带 | 成本权重 | 延迟权重 | min_context |
|---|---|---|---|---|
| `chat` | 55% | 0.75 | 0.25 | – |
| `code` | 15% | 0.60 | 0.40 | – |
| `reasoning` | 10% | 0.70 | 0.30 | – |
| `long` | 40% | 0.70 | 0.30 | 200000 |

```json
"routing": {
  "intent": {
    "chat": { "quality_band": 0.35, "cost_weight": 0.8 }
  }
}
```

质量分全部为 0（配置没填）时质量带不生效，等价于纯成本/延迟排序。

## 评分留痕与核对

每条成功请求的留痕带命中模型的拆解（`GET /api/stats` 的 `recent[].score`）：

| 字段 | 含义 |
|---|---|
| `score` | 总分，等于下面四项之和 |
| `band_base` | 带内为 0，带外为 `-10 + quality` |
| `cost_term` / `latency_term` | 加权后的成本/延迟得分（各最大值等于对应权重） |
| `health_penalty` | 错误率 × 2，无样本时为 0 |
| `quality` / `cost` / `latency_ms` / `intent` | 打分时的输入快照 |

`intent_stats` 按意图汇总，便于看聚合变化出在哪个分子：

```
intent_stats.chat = { requests, errors, tokens_in, tokens_out, cached_in, score_samples, avg_score }
```

控制台的「按意图分布」表格就是这份数据；最近请求的路由列显示总分，悬停可看完整拆解。
老账本行没有 `score` 字段，重放时 `score_samples` 只统计带分数的请求。

## 兜底

- 首选厂商失败后，按厂商顺序换下一家；请求指定了模型但该厂商没有时，用该厂商按意图评分最高的模型
- 同一厂商配置了多账号（`accounts`）时，在厂商内轮转（换 key 不算改道，不消耗改道次数）
- `provider:model` 写法不兜底：目标厂商失败直接返回错误

### 失败感知改道

换下一家不是无条件的：先分类错误（`internal/core/fallback.go` 的 `ClassifyFailure`，单一函数、枚举结果）。

| 类别 | 触发 | 改道 |
|---|---|---|
| `rate_limited` | 429 | 是 |
| `quota_exceeded` | 402，或错误体里有 `insufficient_quota` / 余额不足类文案 | 是 |
| `capacity` | 503 / 529，或错误体说 `at capacity` / `overloaded` | 是 |
| `upstream_5xx` | 其它 5xx | 是 |
| `network` | 连接失败、重置、TLS、等响应头超时 | 是 |
| `auth_failed` | 401 / 403（不含额度类文案） | 是，换另一个 key 不同的厂商 |
| `client_error` | 400 / 404 / 413 / 422 等 | **否**，原样返回 |

规则：

- **一次请求最多改道 2 次**（`routing.fallback.max_reroutes`，`0` 表示不改道），同一个上游（`provider/model`）在一次请求里只试一次，改道次数用尽就停
- 全部候选都失败时，返回**最后一个上游的原始状态码与错误体**（`upstream_error`），不吞成通用错误：客户端看到 429 才能自己退避
- 流式请求只在**还没向客户端写出任何块之前**改道；已经开始推流之后的失败不改道（重放会让客户端重复看到半段答案）。因为 SSE 头一写就把 200 定死了，流对象是**收到第一个块时才创建**的，所以「一个块都没写」时失败仍然能返回上游真实状态码
- 设计取舍：账户轮转是同一上游换 key，不算改道；冷却重排（`router_cooldown.go`）只改顺序不改选择，两者都不消耗改道次数

留痕：`stats.jsonl` 每条记录新增 `fallback` 字段（老字段不动）：

```json
"fallback": {
  "attempts": [{"provider": "openai", "model": "gpt-4o", "reason": "rate_limited", "status": 429}],
  "served": "anthropic/claude-sonnet",
  "reroutes": 1
}
```

`GET /api/fallback` 汇总同一份数据（按原因、按目标上游计数 + 最近若干条改道记录），控制台「请求统计」页
的「改道与失败原因」卡片就是它。

### 额度上限（估算）

`providers[].daily_token_limit` / `monthly_token_limit` 与 `models[].daily_token_limit` /
`monthly_token_limit` 可选。配置后，候选排序把「按账本估算的用量是否已超」作为**第一约束**：超额的
候选排到未超额之后（只改顺序、不剔除——超额也要能答，只是不再优先）。

这些数字**是估算**：各家厂商都没有查询余额的接口，网关只能把 `stats.jsonl` 里的 tokens 按日/月累加。
别的机器、别的进程用同一个账号，或厂商在月中重置额度，估算都会和真实余量不一致，所以它只用于排序，
不做请求拦截。

## 停用

厂商与模型都支持 `enabled: false`：

- 停用项不出现在 `/v1/models`
- `auto`、具体模型名、`provider:model` 三种寻址都不会选中停用项
- 未写 `enabled` 视为启用（旧配置无需迁移）

## 上下文窗口

模型可配置 `max_context`（tokens）。选型时按 `字符数/4` 估算请求 tokens，窗口不足的模型被跳过；
候选为空时会放开窗口限制重试一次，而不是直接失败。

## 评估意图规则是否适用

`classfile` 即本仓的意图分类规则（`router_intent.go` 的 `signal` 表）。判断它是否适用于你的场景，
按下面四条核对，而不是凭感觉：

1. **Agent 回合**：带 `tools` 的请求一律 `code`。如果你的业务把工具定义常开在闲聊上，`chat`
   永远选不到便宜模型——这时应把 `tools` 判据降级为权重而非硬判定。
2. **语言覆盖**：中英文关键词都有，但小语种只靠 `code`/`reasoning` 里的英文词，命中率会低，
   结果退化为 `chat`（最便宜），不会报错但可能选到能力不足的模型。
3. **长文档阈值**：200KB 是字节数。若你的正常请求本身就带 10 万行日志，会被判成 `long` 并
   要求 200k 窗口，可选模型骤减；反之英文 5 万 tokens 的请求仍可能落在 `chat`。
4. **混合话题**：一句话里既有代码词又有分析词时，分数高者胜，平局归 `code`。如果发现误判，
   优先调 `signal` 权重或收紧 `quality_band`，不要加意图专属硬路由表——那等于退回已移除的路由规则。

改动 `signal` 表或阈值后，跑 `go test ./internal/core -run 'Intent|Classify'`，并用控制台的
「按意图分布」核对线上流量是否落在预期区间。
