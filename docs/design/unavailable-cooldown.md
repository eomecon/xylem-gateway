# 不可用模型的阶梯式冷却

本文是设计的**规范来源**。写它是因为一个真实现象：某个厂商的 API key 过期之后，那个
厂商每次请求都被再试一次 —— 每次都失败、每次都拖慢一轮 —— 而**没有任何东西把它
标成「暂时别试」**。

## 现象

上游返回：

```
upstream error: {"error":{"message":"此 API Key 已过期，请调整有效时间"}}
```

这个错误**对每一个后续请求都成立**，因为 key 不会自己恢复。但网关的 health 统计
只把它的错误率推高 → `preferHealthy` 把它排到同厂商其他模型之后 → **每次请求还是
先试它** → 失败 → 才轮到能用的。每一轮白白多等一次失败。

请求留痕里看不到它：留痕记的是**最终结果**（fallback 成功后的那条），中间那次失败
试错了哪一家，账本里没有。所以「总有一个隐形模型一直在失败」这件事，从统计页完全
看不出来 —— 只会觉得「有时候慢一点」。

## 现状里已经有的，以及缺的

先看清楚有什么，别把设计写重复：

| 已有 | 做什么 | 级别 | 特点 |
|---|---|---|---|
| `HealthStats` | 累计错误率 | provider/model | 只重排，不剔除 |
| `preferHealthy` | 把错误率 >15% 的排后 | provider 内 | **每次都试**，只是顺序靠后 |
| `accountCooldown` | key 失败后冷却 60s | provider/account | 单一 60s，无阶梯 |
| `markAccountSuccess` | 成功后清冷却 | provider/account | 清了之后**立刻**又试 |

缺的是模型这一级的一套**会随连续失败升档、随恢复降档**的冷却：

1. **错误率只能重排，不能挡路**。`isHealthy` 注释写得很明白："It only ever REORDERS
   candidates. A caller must not use it to drop the last option"。这本身是对的
   （全灭时要让错误穿透，不能报「没有可用模型」），但副作用是：一个确定的坏模型
   每次都被试一次。
2. **账号冷却和模型失败是两件事，现在混在一起了**。key 过期 → 该 provider 每个
   模型每次请求都在替同一把 key 付出一次失败；某模型本身 5xx → 冷却的是这个
   provider 的**所有**账号。两者要分开。
3. **阶梯**：账号 60s 是一档的，而且清了就全清。模型这一级应该**连续失败升档、
   连续恢复降档**。
4. **限额恢复时间被忽略了**。上游 429 常常带 `Retry-After` 或在错误体里写恢复
   时间，现在直接丢掉。

## 设计：模型级阶梯冷却

新加一份状态，跟 `healthStats` 平级，管的是「这个模型**现在**能不能试」：

```go
type modelCooldown struct {
    until        time.Time // 这个时刻之前别试
    level        int       // 冷却阶梯第几档
    streak       int       // 当前连续失败/恢复的次数（决定升档还是降档）
    hardReason   string    // 401/403/429 之类的硬错误原因（用于控制台的"不可用"标记）
}
```

key 是 `"provider/model"`，跟 `healthStats` 同一个 key 空间。

### 阶梯

连续失败升档，连续恢复降档。**档位跟着连续失败次数走，不是跟着错误率走**。

```go
// 默认阶梯，秒。连续第 1 次失败 60s，第 2 次 300s，第 3 次 600s，第 4 次 1800s，
// 第 5 次 3600s，第 6 次 5400s，第 7 次起封顶 7200s。
var cooldownSteps = []time.Duration{60, 300, 600, 1800, 3600, 5400, 7200}
```

升档条件（**OR**，满足任意一条就升一档）：

- **连续失败次数**：同一个模型连续失败 ≥ 3 次（不算 fallback 成功的）→ 升一档
- **错误率持续偏高**：该模型错误率 ≥ 30% 且样本 ≥ 10 → 升一档（抓「不是每次坏但
  老坏」的）
- **硬错误**：429 / 401 / 403 → 直接升一档（限额和权限错误不会自己好）

降档条件（**OR**，满足任意一条就降一档）：

- **连续恢复**：同一个模型连续成功 ≥ 3 次 → 降一档
- **错误率回落**：错误率 ≤ 10% 且样本 ≥ 10 → 降一档

**只有「连续」才升档**。中间任何一次成功都把 streak 清零、回到基础档 —— 这是
「恢复稳定就降回来」的机制，防止一个偶发失败把模型永久标成不可用。

### 硬错误与 Retry-After

429 是最值得单独处理的：它带明确的恢复信号。当上游返回 `Retry-After` 头，或在
错误体里写了恢复时间（`"retry_after": 30`、`"resets_at": "..."`），**直接用这个
时间作为 until，不走阶梯**。理由：阶梯是猜的，上游告诉你的才是准的。

```go
// updateCooldown 里
if retryAfter := extractRetryAfter(err); retryAfter > 0 {
    c.until = now.Add(retryAfter)
    c.level = currentLevel()       // 不升档，把上游说的当事实
    return
}
```

401/403（key 过期、权限不足）也直接升一档，但**不**信恢复时间 —— 那种错误没有
「等一等就好」的属性，等用户去换 key。

### 选型时怎么用它

冷却检查接在 `preferHealthy` 末尾（它已经在做健康重排，冷却排序是同一件事的下一层）：

```go
func (r *ModelRegistry) preferHealthy(cands []RouteDecision) []RouteDecision {
    // ...现有的重排...

    // 再按冷却分三档：可用的排前，冷却中的排后但**不剔除**。
    // 全灭时让错误穿透，不报「没有可用模型」。
    var ready, cooling []RouteDecision
    for _, c := range out {
        if r.isCoolingDown(c.Provider, c.Model) {
            cooling = append(cooling, c)
        } else {
            ready = append(ready, c)
        }
    }
    return append(ready, cooling...)
}
```

`isCoolingDown` 就是 `now.Before(c.until)`。

**冷却中的模型留在候选里**，只是排到最后。理由跟 `isHealthy` 一样：当**所有**候选
都在冷却时，得让错误穿透成真实上游错误，不能报「没有可用模型」。这跟全灭兜底是
同一条原则。

### 统计留痕

现在账本记的是「最后赢了谁」。要看出「某家一直在失败」，需要把**失败的那一跳**也
记下来。`RequestLog` 加一个可选字段：

```go
// Attempts 记录本次请求试过的每一跳（按顺序），最后一跳是最终采用的。
// 中间失败的那些跳就是"在重试"的证据。
Attempts []Attempt `json:"attempts,omitempty"`

type Attempt struct {
    Provider string `json:"provider"`
    Model    string `json:"model"`
    Status   string `json:"status"` // ok / error / cooling-skipped
    Error    string `json:"error,omitempty"`
    LatencyMs int64 `json:"latency_ms"`
}
```

- 成功的旧留痕不带 `attempts`（向后兼容）
- 控制台「最近请求」展开看每一跳；冷却期间被跳过的模型标 `cooling-skipped`
- 这正是「多次重试」这件事**能被看见**的地方

### 控制台

「模型健康度」那张卡加三列：

| 字段 | 含义 |
|---|---|
| `healthy` | 现有的：错误率是否超 15% |
| `cooldown_until` | 冷却到什么时候（时间） |
| `cooldown_level` | 第几档（1–7） |
| `hard_reason` | 硬错误原因（"API key expired" / "rate limited"） |

冷却中的模型在控制台标一个明确的「不可用（至 HH:MM）」—— 这就是「标记为
不可使用模型」，跟「质量下降但还能用」区分开。

**升档观察指标**（加这些是为了验证 30% 错误率阈值合不合适）：

| 指标 | 看什么 |
|---|---|
| `cooldown_up_total{kind}` | 每种触发原因各升了多少次（连续失败 / 错误率 / 硬错误） |
| `cooldown_down_total` | 降档次数 |
| `cooldown_level_current` | 当前各模型在第几档（gauge） |
| `cooldown_skip_total` | 因为冷却被跳过的请求数 |

跑一段时间看：如果「错误率 ≥30% 升档」几乎没触发、全是「连续失败」在触发，说明
阈值太松；如果「错误率」触发特别多而「连续失败」很少，说明阈值太严。数据说话，
不靠拍脑袋。

### 持久化

**冷却状态要持久化**，不然重启一次所有冷却清零，刚标记成不可用的模型立刻又被
试一遍。

**存哪**：不存进 `stats.jsonl`。账本是追加写的「发生过什么」，冷却是「现在该避开谁」，
是两份不同的数据。单独一个文件 `~/.xylem/cooldown.json`，原子写（跟 `config.json`
同款的 `WriteFileAtomic`），避免半截文件。

**什么时候写**：升档、降档、到点清除时各写一次。升档不频繁（连续失败才升），
所以性能不是问题。

**重启后怎么恢复**：进程启动时读 `cooldown.json`，过滤掉已经过期的（`until` 早于
现在），剩下的装进内存。`level` 和 `streak` 也一起存——不然重启后 streak 清零，
下次升档又从第 1 档开始，一个反复坏的模型永远停在 1m 档。

## 错误信号怎么取

上游错误怎么分类，决定升不升档、用不用 Retry-After：

```go
func classifyUpstreamError(err error) (kind errorKind, retryAfter time.Duration) {
    var ue *UpstreamError
    if !errors.As(err, &ue) {
        return errorKindNetwork, 0 // 网络层错误
    }
    switch ue.StatusCode {
    case 429:
        return errorKindRateLimit, extractRetryAfter(ue)
    case 401, 403:
        return errorKindAuth, 0 // key 过期、权限不足
    case 402:
        return errorKindQuota, 0 // 欠费/限额（有些厂商用 402）
    default:
        if ue.StatusCode >= 500 {
            return errorKindUpstream, 0
        }
        return errorKindOther, 0
    }
}
```

`extractRetryAfter` 优先看 HTTP 头 `Retry-After`（秒数或 HTTP 日期），其次看错误
体里的 `retry_after`、`resets_in`、`reset_at` 之类字段。**只看有没有，不猜** —— 没
有的就走阶梯。

## 跟现有三层的关系

| 层 | 管什么 | 失败后 | 这个设计改什么 |
|---|---|---|---|
| **账号级** `accountCooldown` | 一把 key 失败 → 换下一把 | 60s 冷却 | **不动** |
| **模型级**（新）| 一个模型连续失败 → 暂时别试 | 阶梯冷却 1m→…→120m | **新增** |
| **厂商级** `providerPriority` | 整家厂商失败 → 换下一家 | 现有兜底顺序 | **不动** |

三层管的是**不同粒度**的同一类问题，不互相替代。模型级填的是现在没有的那一层。

## 默认值（可调）

| 参数 | 默认 | 说明 |
|---|---|---|
| 阶梯 | `[60s, 300s, 600s, 1800s, 3600s, 5400s, 7200s]` | 7 档（1m/5m/10m/30m/60m/90m/120m），第 7 档封顶 |
| 升档-连续失败 | 3 次 | 同一模型连续失败次数 |
| 升档-错误率 | ≥30% 且样本 ≥10 | 「老坏」的阈值，先跑起来看指标再调 |
| 降档-连续恢复 | 3 次 | 连续成功次数 |
| 降档-错误率 | ≤10% 且样本 ≥10 | 「稳定了」的阈值 |
| 硬错误直接升档 | 429 / 401 / 403 / 402 | 不等样本 |
| 持久化 | `~/.xylem/cooldown.json` | 原子写，重启后恢复 |

这些值放在 `routing.cooldown` 配置里，跟 `routing.intent` 同级，没配就用默认。

## 不做的事

- **不剔除模型**。冷却中的模型留在候选里排最后，全灭时让错误穿透 —— 跟
  `isHealthy` 那条原则一致。
- **不动账号级 60s 冷却**。模型级失败时账号级照常工作。
- **不猜限额恢复时间**。上游给了就用，没给就走阶梯。
- **不把「质量下降」当「不可用」**。延迟高只是排序靠后，不触发冷却 —— 只有错误
  触发。
- **不把冷却状态塞进 `stats.jsonl`**。账本是「发生过什么」，冷却是「现在该避开谁」，
  分开存。

## 一句话

给模型这一级加一个**会升档也会降档**的冷却：连续失败时 1m→5m→10m→30m→60m→90m→
120m，连续恢复时降回来；429 带 `Retry-After` 就直接用；冷却中的模型不剔除、只
排后，全灭时让错误穿透。状态存 `cooldown.json`，重启后还在。请求留痕记下每一跳，
让「一直在重试的坏模型」能被看见。
