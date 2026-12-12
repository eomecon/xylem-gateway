# 执行轨迹结构化沉淀

本文是设计的**规范来源**。它回答一个问题：agent 干活的过程能不能留下可查的痕迹，让
「某条命令报错之后是怎么修好的」变成一个查询，而不是一次考古。

## 现象

`stats.jsonl` 和 SurrealDB 里的 `stats` 表记录的是**每次请求的账单**：谁、用了哪个模型、
多少 token、耗时多少。它回答不了这类问题：

- 同一个 `go test ./...` 失败过几次？最后是哪一版改动让它过的？
- 这个仓库里，`nil pointer` 这类报错通常要几轮才能修好？
- 上个月那批 `pnpm install` 失败，是网络问题还是依赖冲突？

因为这些问题的答案不在请求级别，而在**工具调用级别** —— 一次请求里可能有三次 Bash 调用，
失败的只是其中一次；而「它被什么修好的」横跨了后面好几轮请求。

## 现状里已经有的，以及缺的

| 已有 | 做什么 | 缺什么 |
|---|---|---|
| `stats.jsonl` + `stats` 表 | 请求级账单 | 没有工具调用、没有命令、没有退出码 |
| `Sink.UpsertBatch`（`store.go:21`）| 幂等投影一批 `RequestLog` | 只认 `RequestLog` 一种记录 |
| 确定性 record id（`store/id.go:15`）| content hash 主键，重放幂等 | 思路可复用，要扩展到新表 |
| `StreamWithFallback(req, fn)`（`stream_registry.go:46`）| 所有流式 chunk 的必经回调 | 没人在旁边记 |
| WAL-first 架构（`surrealdb-integration-design.md:12`）| 文件是真相源，DB 是投影 | 只投影了 stats / cooldown |

## 一、旁路抓取：不需要 `io.TeeReader`

方案的设想是在转发时用 `io.TeeReader` 旁路嗅探。**这里有一个更省的位置**：

流式的每一个 chunk 都已经过 `fn func(Chunk) error`（`stream_registry.go:46` →
`streamOpenAI` / `streamAnthropic`），非流式在 `HandleChat` 返回时已经拿到完整
`*ChatResponse`。也就是说**内容本来就在内存里过一遍**，在回调外面包一层就能同时转发和
累积，没有额外 IO，也不需要再解析一遍字节流。

```go
// 示意：转发与累积同一次遍历完成
func capture(fn func(core.Chunk) error, buf *trajectoryBuffer) func(core.Chunk) error {
	return func(c core.Chunk) error {
		buf.Add(c)   // 只追加，不做任何解析
		return fn(c)
	}
}
```

`io.TeeReader` 仍有它的位置：需要**原始 SSE 字节**时（排查「上游发的事件序列是否合法」
这类问题），tee 出来存一段原文是唯一办法。所以设计成：

- **默认**：回调累积，零额外成本
- **调试开关** `debug.raw_sse: true`：对上游 body 加 `io.TeeReader`，把原始字节落到
  `~/.xylem/raw-sse/<session>.sse`，只保留最近 N 个

## 二、意图 → 动作 → 反馈，怎么落到一次请求上

一次请求里三样东西同时在场，这是设计的关键：

| 要素 | 在哪 | 时间 |
|---|---|---|
| **意图** | 本次请求的 `messages`（模型看到的全部历史） | 请求到达时 |
| **动作** | 本次响应的 `tool_calls`（模型决定做什么） | 响应完成时 |
| **反馈** | **下一次**请求里对应的 `role=tool` 消息 | 下一次请求到达时 |

所以「动作」和「反馈」天生跨请求。这决定了两阶段写入：

```
第 N 轮响应完成
  └─ 写 trajectory（追加第 N 轮）+ step_event（outcome=pending，只有 tool_name / args_hash）

第 N+1 轮请求到达
  └─ 用 tool_call_id 匹配上一步 → 回填 exit_code / stderr_summary / outcome=ok|failed
```

**延迟回填是这套设计里最容易漏的一环**。不做它，`step_event` 永远只有「做了什么」，
没有「结果如何」，那 `solved_by` 也就无从建起。

## 三、表设计（用 SurrealDB 的文档 + 图一体特性）

### trajectory：一个会话的轮次链

```sql
DEFINE TABLE IF NOT EXISTS trajectory SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS session_id   ON trajectory TYPE string;
DEFINE FIELD IF NOT EXISTS repo_hash    ON trajectory TYPE string;   -- 项目指纹
DEFINE FIELD IF NOT EXISTS client       ON trajectory TYPE string;   -- Claude Code / Codex CLI
DEFINE FIELD IF NOT EXISTS model        ON trajectory TYPE string;
DEFINE FIELD IF NOT EXISTS status       ON trajectory TYPE string;   -- success/failed/aborted
DEFINE FIELD IF NOT EXISTS total_tokens ON trajectory TYPE int;
DEFINE FIELD IF NOT EXISTS turns        ON trajectory TYPE array<object>; -- 压缩后的消息链
DEFINE FIELD IF NOT EXISTS started_at   ON trajectory TYPE datetime;
DEFINE FIELD IF NOT EXISTS ended_at     ON trajectory TYPE option<datetime>;
DEFINE INDEX IF NOT EXISTS idx_t_session ON trajectory FIELDS session_id;
DEFINE INDEX IF NOT EXISTS idx_t_repo    ON trajectory FIELDS repo_hash;
DEFINE INDEX IF NOT EXISTS idx_t_status  ON trajectory FIELDS status;
```

`repo_hash` 是项目指纹：`git remote get-url origin` + 绝对路径的 hash。同一仓库不同分支
算同一个项目，不同机器上 clone 也算同一个（remote 相同）。

`turns` 存**压缩后的摘要**而不是原始消息：每轮只留 `role` + 前 200 字符 + tool_call 的
名字与 `args_hash`。原始全文留在 WAL 文件里按 retention 清理 —— 这是 SurrealDB 文档模型
的好处：一个字段可以内嵌结构，不必为「每轮消息」再开一张表。

### step_event：一次工具调用 + 它的结果

```sql
DEFINE TABLE IF NOT EXISTS step_event SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS trajectory     ON step_event TYPE record<trajectory>;  -- 图节点+强引用
DEFINE FIELD IF NOT EXISTS turn           ON step_event TYPE int;
DEFINE FIELD IF NOT EXISTS tool_name      ON step_event TYPE string;
DEFINE FIELD IF NOT EXISTS command        ON step_event TYPE option<string>;
DEFINE FIELD IF NOT EXISTS args_hash      ON step_event TYPE string;
DEFINE FIELD IF NOT EXISTS exit_code      ON step_event TYPE option<int>;
DEFINE FIELD IF NOT EXISTS stderr_summary ON step_event TYPE option<string>;
DEFINE FIELD IF NOT EXISTS outcome        ON step_event TYPE string;  -- ok/failed/pending
DEFINE INDEX IF NOT EXISTS idx_s_traj    ON step_event FIELDS trajectory;
DEFINE INDEX IF NOT EXISTS idx_s_outcome ON step_event FIELDS outcome;
DEFINE INDEX IF NOT EXISTS idx_s_cmd     ON step_event FIELDS command;
DEFINE INDEX IF NOT EXISTS idx_s_args    ON step_event FIELDS args_hash;
```

`args_hash` 与熔断共用一个算法（归一化 JSON 后哈希，见 `loop-breaker.md`）—— 一次计算，
两处使用：熔断判「连续相同」，轨迹判「这个动作做过几次」。

`stderr_summary` 只存前 500 字符并脱敏（`$HOME` 折叠、`sk-*` 打码），全量在 WAL。

### rule：从多次成功修复里提炼的规则

```sql
DEFINE TABLE IF NOT EXISTS rule SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS pattern    ON rule TYPE string;   -- 错误模式（命令 + stderr 片段）
DEFINE FIELD IF NOT EXISTS advice     ON rule TYPE string;   -- 该怎么做
DEFINE FIELD IF NOT EXISTS hits       ON rule TYPE int;
DEFINE FIELD IF NOT EXISTS confidence ON rule TYPE float;
```

### 图边：`solved_by`

这是 SurrealDB 相对普通关系库最值钱的地方 —— 边是第一类公民，带属性、可遍历：

```sql
-- 失败的这一步，被哪条轨迹解决的
RELATE step_event:⟨fail⟩->solved_by->trajectory:⟨fix⟩ SET
    verified    = true,
    resolved_at = time::now(),
    confidence  = 0.9;

-- 规则从哪些修复里提炼出来
RELATE rule:⟨r⟩->derived_from->trajectory:⟨fix⟩;
```

因为 `step_event.trajectory` 已经是 `record<trajectory>`，图遍历是零成本的：

```sql
-- 某条命令失败之后，历史上都是怎么修好的（跨仓库）
SELECT command, exit_code, stderr_summary,
       ->solved_by->trajectory.{model, turns, total_tokens} AS fixes
FROM step_event
WHERE command CONTAINS 'go test' AND outcome = 'failed'
ORDER BY resolved_at DESC
LIMIT 10;

-- 一次报错到修复的完整路径
SELECT *, ->solved_by->trajectory->step_event AS path
FROM step_event:⟨fail⟩;
```

## 四、怎么判断「谁解决了谁」

`solved_by` 不能靠猜，要有明确规则，否则沉淀出来的全是噪音：

| 条件 | 判定 |
|---|---|
| 失败 step 之后，同一仓库、同一 `args_hash` 的 step 成功 | 强关联：`confidence = 1.0`，`verified = true` |
| 失败 step 之后，同一 `tool_name` 首次成功，且中间无同签名失败 | 弱关联：`confidence = 0.6` |
| 失败 step 之后轨迹正常结束（`status=success`）且该命令再未失败 | 弱关联：`confidence = 0.5` |
| 熔断触发后轨迹重开并成功 | `confidence = 0.8`，`verified = true` |
| 以上都不满足 | **不建边**。宁缺勿滥 |

规则全部是**结构判定**，不调用模型。

## 五、写入路径（接进 WAL-first，不另起）

```
主路径（同步，零阻塞）
  HandleChat / StreamWithFallback
    └─ capture 累积到内存 buffer
         └─ 请求结束时追加一行到 ~/.xylem/trajectory.jsonl   ← 唯一真相源

投影路径（异步，秒级）
  pump（复用现有循环）
    └─ 读水位之后的文件行 → 组装 trajectory / step_event / 图边 → Sink 批量 upsert
```

- 新增 `Sink` 方法或新接口 `TrajectorySink{ UpsertTrajectory(ctx, []TrajectoryRecord) error }`
  —— 用**独立接口**（照 `Querier` 的做法），不让只做 stats 的实现被迫实现空方法
- 主键用 content hash（复用 `store/id.go:15` 的思路）：
  `trajectory:<session_id>:<started_at>`、`step_event:<trajectory>:<turn>:<idx>`
  —— 重放幂等，水位回滚也不产生重复
- 主路径写文件失败**只打日志**，绝不阻塞转发（这是「旁路」的定义）

## 六、容量与隐私

| 手段 | 做法 |
|---|---|
| 消息链压缩 | `turns` 每轮只留 role + 200 字符 + tool 名/hash；全文在文件，按 `retention_days` 清理 |
| stderr 截断 | 500 字符 + 脱敏（路径折叠、令牌打码） |
| command 折叠 | 路径替换为 `~/…`，避免泄露用户名 |
| 按仓库关闭 | `trajectory.enable_repos: []` / `exclude_repos: []` |
| 总开关 | 默认 `false`，与 `storage.surrealdb.enable` 一致：升级后行为不变 |

## 七、和熔断的关系

两者共用 `args_hash`，但职责不同，不要合并：

| | 熔断（`loop-breaker.md`） | 轨迹沉淀 |
|---|---|---|
| 存储 | 内存 SessionState | 文件 WAL + SurrealDB |
| 时机 | 请求**前**判定 | 请求**后**异步 |
| 目的 | 让循环停下来 | 让过程可查 |
| 失败影响 | 拦错 → 影响干活 | 丢一条 → 无感知 |

协同点：熔断触发时把 `trajectory.status = "aborted"`、并在 step_event 上打
`breaker=loop`。这样「拦了多少次、拦得对不对」可以直接查。

## 改造点

| 文件 | 改动 |
|---|---|
| **`internal/core/trajectory.go`（新）** | `TrajectoryRecord` / `StepEvent` 类型、轮次累积、tool_call_id 配对回填 |
| `internal/core/gateway.go:196` | `HandleChat` 完成后追加一条轨迹记录 |
| `internal/httpapi/stream_entry.go` | 包一层 `fn` 累积 chunk（见「一」） |
| `internal/core/stats.go` | `trajectory.jsonl` 的追加与截断（复用 `appendStat` 的模式） |
| **`internal/store/trajectory.go`（新）** | `TrajectorySink` 实现、schema 常量、图边 upsert |
| `internal/store/schema.go` | 加三张表 + 索引的 DEFINE 语句 |
| `internal/store/store.go` | `Open` 返回的对象按需实现 `TrajectorySink` |
| `internal/core/config_api.go` | `trajectory` 配置段 |
| `internal/web/` | 轨迹列表 / 单条详情（图遍历结果展示） |

## 优先级

| 级别 | 内容 | 理由 |
|---|---|---|
| **P0** | `trajectory.jsonl` 写入 + `step_event` 配对回填 | 没有可靠的事件流，后面全是空转 |
| **P1** | 两张表 + `TrajectorySink` 投影 | 能查「某命令失败过几次」 |
| **P2** | `solved_by` 边 + 判定规则 | 真正回答「怎么修好的」 |
| **P3** | `rule` 表 + 从多次修复里聚合 | 规律沉淀 |
| **P4** | 控制台轨迹视图 + `LIVE SELECT` 实时看 | 好用 |

## 验收

- [ ] 一次 Claude Code 会话跑完，`trajectory.jsonl` 有轮次链，`stats` 表不受影响
- [ ] 关掉 `trajectory.enable` 时，主路径行为与改造前完全一致（回归）
- [ ] 失败的 `go test` step 在下一轮请求到达后 `outcome=failed` 且 `exit_code` 有值
- [ ] 修好之后，`SELECT * FROM step_event WHERE outcome='failed' FETCH ->solved_by` 能返回修复它的轨迹
- [ ] 同一份 WAL 重放两次，`trajectory` / `step_event` 不产生重复行（幂等）
- [ ] `stderr_summary` 里没有绝对路径中的用户名、没有 `sk-` 开头的令牌
- [ ] 写文件失败（磁盘满）时，转发不受影响，只有一条 warn 日志

## 明确不做的

- **不做实时阻塞写入**：旁路的定义就是不进主路径的关键路径
- **不在网关里跑 LLM 提炼规则**：`rule` 只由结构聚合产出，语义提炼留给离线分析
- **不存原始 SSE 字节**（除 `debug.raw_sse` 调试开关）
- **不替代 `stats`**：一个记账单，一个记过程，查询目的不同
- **不做跨用户数据共享**：同一机器的多会话共库，但 `repo_hash` 隔离，不跨机器同步

## 与其他设计的协调

### 与 loop-breaker 的协调

可以用 `Message.ToolError`（由 loop-breaker 设置）作为快速路径判断工具是否报错，避免重复解析 stderr。

如果 breaker 拦截了请求，`trajectory.status` 应设为 `"aborted"`，`step_event` 打 `breaker=loop` 标记。

### 与 knowledge-query 的协调

trajectory-store 提供数据层（`trajectory` / `step_event` / `solved_by`），knowledge-query 提供查询侧。两者共用 `args_hash` 算法。

### 执行顺序

trajectory record 在 HandleChatInner 之后执行。如果 breaker 拦截，trajectory 记录 `status="aborted"`。
