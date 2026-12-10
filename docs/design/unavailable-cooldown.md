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

冷却检查接在 `preferHealthy` 里（它已经在做健康重排，冷却排序是同一件事的下一层）。
同厂商内按**四路**拆分，冷却优先于健康度：冷却 = 确定此刻不可用，degraded 还能答：

```text
healthyReady → degradedReady → healthyCooling → degradedCooling
```

```go
for _, name := range seenProviders {
    group := byProvider[name]
    healthy, degraded := splitByHealth(group)      // 现有逻辑
    readyH, coolingH := splitByCooldown(healthy)   // 新增
    readyD, coolingD := splitByCooldown(degraded)  // 新增

    out = append(out, readyH...)
    out = append(out, readyD...)
    out = append(out, coolingH...)
    out = append(out, coolingD...)
}
```

`isCoolingDown` 就是 `now.Before(c.until)`。

**冷却中的模型留在候选里**，只是排到最后。理由跟 `isHealthy` 一样：当**所有**候选
都在冷却时，得让错误穿透成真实上游错误，不能报「没有可用模型」。这跟全灭兜底是
同一条原则。

### 厂商级冷却排序

上面的四路拆分只在**同一厂商内部**有效：跨厂商时，候选顺序仍按 provider 优先级，
而 failover 循环（`HandleWithFallback` / `StreamWithFallback`）逐厂商尝试——它以前
从不查冷却，于是「整个厂商都在冷却」也照样每个请求先打一次，429 又把 `until` 刷成
`now+7200s`，冷却永远不会到期。

`router_cooldown.go` 的 `cooldownAwareProviderOrder(order []string) []string` 补上这一层：

- **全模型冷却的厂商后移**：一个 provider 的所有**已启用**模型都在冷却时，它移到
  就绪厂商之后；两组内部都保持配置的优先级顺序（稳定，不重排互相之间的相对次序）。
- **绝不剔除、绝不空表**：所有厂商都在冷却时**返回原顺序**，请求仍按优先级尝试
  第一个厂商，把它真实的上游错误交回客户端——不是 `no available models`。
- **没有模型的厂商保持原位**：取不到模型是「没什么可冷却」，不能当成「全在冷却」
  去重排顺序。
- **显式 `providerFilter`（`provider:model` 或 provider ref）不重排**：用户点名了
  厂商，就按点名的试，跨厂商兜底本来也不发生。
- **锁**：两个调用方已持有 `r.mu.RLock()`；本函数只取 `stateMu.RLock()` 读冷却状态，
  顺序恒为 `mu → stateMu`，不会在持有 `stateMu` 时回头拿 `r.mu`。

冷却到期后 `isCoolingDown` 自然返回 false，厂商顺序恢复原样，不需要额外清理。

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

## 实现方案

按现有的包结构和命名风格来，不新加顶层概念。

### 文件布局

```
internal/core/
├── router_cooldown.go       # 新增：冷却状态机（升档、降档、Retry-After、持久化、厂商级排序）
├── router_cooldown_test.go  # 新增：状态机单测（不碰网络）
├── stats.go                 # RequestLog 加 Attempts 字段
├── router.go                # preferHealthy 四路拆分（冷却优先于健康度）
├── registry.go              # RoutingConfig 加 Cooldown 字段；LoadRegistry 恢复冷却状态
└── gateway.go               # HandleWithFallback 记 Attempts
internal/httpapi/
└── handlers.go              # Stats 返回加 cooldown 快照
```

一个文件一个职责：状态机全在 `router_cooldown.go`，别处只调它的公开方法。

### 类型

`internal/core/router_cooldown.go`：

```go
// modelCooldown 是「provider/model 现在能不能试」的运行时判断。
// 跟 healthStats 平级，同一个 key 空间（"provider/model"）。
type modelCooldown struct {
    Until      time.Time `json:"until"`        // 这个时刻之前别试
    Level      int       `json:"level"`        // 冷却阶梯第几档（0 起）
    Streak     int       `json:"streak"`       // 连续失败（正）或连续恢复（负）次数
    HardReason string    `json:"hard_reason"`  // 401/403/429/402 的原因描述
}

// 持久化到 ~/.xylem/cooldown.json 的形状。
type cooldownFile struct {
    Version  int                         `json:"version"`
    Cooldown map[string]modelCooldown    `json:"cooldown"`
}
```

`ModelRegistry` 加一个字段，跟 `healthStats` 同一把锁：

```go
// registry.go，runtime routing state 那块
stateMu     sync.RWMutex
rr          map[string]*uint64
rrRouting   *uint64
cooldown    map[string]map[string]time.Time // 账号级，不动
healthStats map[string]*HealthStats
modelCooldowns map[string]*modelCooldown    // 新增：模型级
```

### 配置

`RoutingConfig` 加一段，跟 `Intent` 同级，零值走默认：

```go
type RoutingConfig struct {
    Intent   map[string]IntentPolicyConfig `json:"intent,omitempty"`
    Cooldown *CooldownConfig               `json:"cooldown,omitempty"`
}

type CooldownConfig struct {
    // 阶梯秒数；nil 用默认 [60,300,600,1800,3600,5400,7200]。
    Steps []int `json:"steps,omitempty"`
    // 升档阈值；0 用默认。
    StreakUp     int     `json:"streak_up,omitempty"`     // 连续失败，默认 3
    ErrorRateUp  float64 `json:"error_rate_up,omitempty"` // 默认 0.30
    // 降档阈值；0 用默认。
    StreakDown   int     `json:"streak_down,omitempty"`   // 连续恢复，默认 3
    ErrorRateDown float64 `json:"error_rate_down,omitempty"` // 默认 0.10
    // 错误率阈值的最小样本；0 用默认 10。
    MinSamples int `json:"min_samples,omitempty"`
}
```

### 状态机

`router_cooldown.go` 的核心，四个方法：

```go
// updateCooldown 记一次尝试的结果，决定升档还是降档。
// 由 updateHealth 的调用点顺带调（gateway.go / stream_registry.go 那四处）。
func (r *ModelRegistry) updateCooldown(provider, model string, err error)

// isCoolingDown 报告 provider/model 现在该不该跳过。
func (r *ModelRegistry) isCoolingDown(provider, model string) bool

// saveCooldowns 把当前状态原子写进 cooldownPath()。
// 升档、降档、到点清除时调；写失败只 log 不中断。
func (r *ModelRegistry) saveCooldowns() error

// loadCooldowns 启动时从 cooldownPath() 读回，过滤过期的。
func (r *ModelRegistry) loadCooldowns()
```

**updateCooldown 的逻辑**（一个方法把升档降档都收进来，避免两处分别维护 streak）：

```go
func (r *ModelRegistry) updateCooldown(provider, model string, err error) {
    key := provider + "/" + model
    kind, retryAfter := classifyUpstreamError(err)

    r.stateMu.Lock()
    c := r.modelCooldowns[key]
    if c == nil {
        c = &modelCooldown{}
        r.modelCooldowns[key] = c
    }

    if err == nil {
        // 成功：连续恢复。streak 变负，到阈值降一档。
        if c.Streak > 0 { c.Streak = 0 }
        c.Streak--
        if c.Streak <= -cfg.StreakDown && c.Level > 0 {
            c.Level--
            c.Streak = 0
            r.saveCooldownsLocked() // 降档也落盘
        }
        r.stateMu.Unlock()
        return
    }

    // 失败：连续失败。streak 变正。
    if c.Streak < 0 { c.Streak = 0 }
    c.Streak++

    // 429 带 Retry-After：直接用上游给的时间，不走阶梯。
    if retryAfter > 0 {
        c.Until = time.Now().Add(retryAfter)
        c.HardReason = kind.String()
        r.stateMu.Unlock()
        r.saveCooldowns()
        return
    }

    // 升档判断：连续失败 / 错误率 / 硬错误，任一触发。
    shouldUp := c.Streak >= cfg.StreakUp ||
        (kind == errorKindAuth || kind == errorKindRateLimit || kind == errorKindQuota)

    if !shouldUp {
        // 再查错误率（样本够才算）。
        r.stateMu.Unlock()
        if stats := r.healthSnapshot(key); stats != nil &&
            stats.RequestCount >= int64(cfg.MinSamples) &&
            stats.ErrorRate >= cfg.ErrorRateUp {
            shouldUp = true
        }
        r.stateMu.Lock()
        c = r.modelCooldowns[key] // 重新拿，防止 unlock 期间变了
    }

    if shouldUp {
        steps := cfg.StepsOrDefault()
        if c.Level < len(steps) {
            c.Level++
        }
        c.Until = time.Now().Add(steps[c.Level-1])
        c.Streak = 0 // 升档后重新数
        c.HardReason = kind.String()
    }
    r.stateMu.Unlock()

    if shouldUp {
        r.saveCooldowns()
    }
}
```

`classifyUpstreamError` 已经在「错误信号怎么取」那节定好了签名，实现就是
`errors.As(err, &UpstreamError)` + switch status code。

### 选型：preferHealthy 里加冷却档

`preferHealthy` 现在的结尾是「健康的在前、不健康的在后」。冷却排序接在它里面，
同一层语义（都是「这个模型现在最好别试」），但排位在健康度之前——冷却 = 确定此刻
不可用，degraded 还能答：

```go
// preferHealthy 的 for 循环里，分完 healthy/degraded 之后，
// 各自再按冷却分成 ready/cooling：四路顺序是
// healthyReady → degradedReady → healthyCooling → degradedCooling
for _, name := range seenProviders {
    group := byProvider[name]
    healthy, degraded := splitByHealth(group)      // 现有逻辑

    readyH, coolingH := splitByCooldown(healthy)   // 新增
    readyD, coolingD := splitByCooldown(degraded)  // 新增

    out = append(out, readyH...)
    out = append(out, readyD...)
    out = append(out, coolingH...)
    out = append(out, coolingD...)
}
```

**冷却中的模型不剔除**，排在所有「就绪」候选之后 —— 全灭时错误穿透，不报
「没有可用模型」。这跟 `isHealthy` 的 "REORDERS, never drops" 是同一条原则。

### 留痕：Attempts 字段

`internal/core/stats.go` 的 `RequestLog`：

```go
type RequestLog struct {
    // ...现有字段...
    Attempts []Attempt `json:"attempts,omitempty"`
}

type Attempt struct {
    Provider  string `json:"provider"`
    Model     string `json:"model"`
    Status    string `json:"status"` // ok / error / cooling-skipped
    Error     string `json:"error,omitempty"`
    LatencyMs int64  `json:"latency_ms"`
}
```

`HandleWithFallback`（`gateway.go`）的循环里记每一跳：先试的记 `error`，成功的
记 `ok`，冷却期间被跳过的记 `cooling-skipped`。最后一条成功的那个 Attempt 就是
现有 `provider`/`model` 字段 —— 不重复记。

流式路径（`stream_registry.go`）同样记。它现在的 `RecordStreamRequest` 只记最终
结果，也要带上 Attempts。

### 控制台

「模型健康度」那张卡加三列，数据从 `Stats()` 返回的 `health` 里带：

```go
// stats.go，HealthView 加三个字段
type HealthView struct {
    Requests  int64   `json:"requests"`
    Errors    int64   `json:"errors"`
    ErrorRate float64 `json:"error_rate"`
    LatencyMs int64   `json:"latency_ms"`
    Healthy   bool    `json:"healthy"`
    // 新增：
    CooldownUntil *time.Time `json:"cooldown_until,omitempty"`
    CooldownLevel int        `json:"cooldown_level,omitempty"`
    HardReason    string     `json:"hard_reason,omitempty"`
}
```

控制台那行「错误率超过 15% 的模型会在候选排序中排到同厂商健康模型之后（不会被
剔除）」的描述要加一句「冷却中的模型标『不可用（至 HH:MM）』，不会被剔除」。

### 观察指标

`StatsSummary` 加一个 `Cooldown` 段，跟 `ByIntent` 平级：

```go
type CooldownMetrics struct {
    UpByStreak    int64 `json:"up_by_streak"`    // 连续失败触发的升档
    UpByErrorRate int64 `json:"up_by_error_rate"` // 错误率触发的升档
    UpByHard      int64 `json:"up_by_hard"`      // 硬错误触发的升档
    Down          int64 `json:"down"`            // 降档次数
    Skipped       int64 `json:"skipped"`         // 冷却期间被跳过的请求数
}
```

这些计数只在内存里累加（跟 `RequestLog` 一样），重启清零 —— 它们是「看看阈值
合不合适」的临时指标，不是留痕。控制台加一行展示。

### 持久化

`cooldownPath()` 放 `internal/core/registry.go`，跟 `ConfigDir()` 同文件：

```go
// cooldownPath returns where the per-model cooldown state is persisted.
func cooldownPath() string {
    return filepath.Join(ConfigDir(), "cooldown.json")
}
```

**写入时机**：升档、降档、到点清除时各调一次 `saveCooldowns()`。用
`fsx.WriteFileAtomic(cooldownPath(), data, 0o600)` —— 跟 `config.json` 同款，
避免半截文件。

**恢复时机**：`LoadRegistry` 末尾调 `reg.loadCooldowns()`：

```go
// LoadRegistry 末尾，fillModelSpecs 之后
reg.loadCooldowns()
```

`loadCooldowns` 读文件、`json.Unmarshal`、过滤 `until` 早于现在的，剩下的装进
`modelCooldowns`。文件不存在不算错误（首次运行）。

**一个坑**：`level` 和 `streak` 必须一起存。否则重启后 streak 清零，下次升档
又从第 1 档开始 —— 反复坏的模型永远停在 1m 档，2 小时的档位用不上。

### 测试

`router_cooldown_test.go` 只测状态机，不碰网络：

| 用例 | 断言 |
|---|---|
| `TestCooldownEscalatesOnStreak` | 连续 3 次失败 → level 从 0 升到 1，until ≈ now+60s |
| `TestCooldownEscalatesFurther` | 再连续 3 次失败 → level 升到 2，until ≈ now+300s |
| `TestCooldownDeescalatesOnRecovery` | level 2 的模型连续 3 次成功 → level 降到 1 |
| `TestCooldownDeescalatesStepByStep` | level 3 → 恢复 3 次 → level 2 → 恢复 3 次 → level 1 |
| `TestCooldownNotPermanent` | level 7（封顶）的模型恢复后也能降回 0 |
| `TestRetryAfterOverridesSteps` | 429 + Retry-After: 90 → until = now+90s，不走阶梯 |
| `TestAuthErrorEscalatesImmediately` | 401 一次 → 立刻升档，不等 3 次 |
| `TestSuccessResetsStreak` | 连续 2 次失败后 1 次成功 → streak 清零，不升档 |
| `TestCooldownPersistence` | 写盘后重新 load，level/streak/until 都在 |
| `TestLoadCooldownsSkipsExpired` | 文件里有 until 早于现在的，load 后被过滤掉 |
| `TestIsCoolingDown` | until 在未来 → true；until 在过去 → false |

`router_health_test.go` 里现有 `preferHealthy` 的用例要补一个：冷却中的模型排在
不健康的模型之后、但仍在候选里。

### 改动顺序

1. `router_cooldown.go` + 类型 + 状态机 + 单测（纯逻辑，先过）
2. `RoutingConfig.Cooldown` + `registry.go` 的字段和 `loadCooldowns`（配置层）
3. `preferHealthy` 加冷却排序（选型的最小改动）；`cooldownAwareProviderOrder` 接进
   `HandleWithFallback` / `StreamWithFallback` 的厂商尝试顺序（全冷却时保持原顺序）
4. `gateway.go` / `stream_registry.go` 记 Attempts（留痕）
5. `stats.go` 的 `HealthView` + `StatsSummary.Cooldown`（控制台数据）
6. 控制台前端加三列（`internal/web/public/index.html`）

每一步 `make check` 过了再往下。

## 一句话

给模型这一级加一个**会升档也会降档**的冷却：连续失败时 1m→5m→10m→30m→60m→90m→
120m，连续恢复时降回来；429 带 `Retry-After` 就直接用；冷却中的模型不剔除、只
排后，全灭时让错误穿透。状态存 `cooldown.json`，重启后还在。请求留痕记下每一跳，
让「一直在重试的坏模型」能被看见。
