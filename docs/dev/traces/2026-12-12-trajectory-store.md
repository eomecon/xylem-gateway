# 轨迹沉淀设计

## 触发

老板给方案：用 `io.TeeReader` 旁路解析，把「意图→动作→反馈」写进 SurrealDB，三张表
（trajectory / step_event / solved_by 图边），要利用 SurrealDB 的文档 + 图特性。

## 结论先行

- **不需要 `io.TeeReader`**：流式 chunk 全走 `StreamWithFallback(req, fn)` 的回调，包一层
  就能同时转发和累积，比 tee 原始字节更省。TeeReader 只留给「想看原始 SSE」的调试开关。
- **动作和反馈天生跨请求**：响应里有 `tool_calls`，结果要到下一轮请求的 `role=tool` 才有。
  必须两阶段写入 + 延迟回填，否则 `step_event` 永远没有 `exit_code`。
- **仓库已经定了 WAL-first**（`surrealdb-integration-design.md:12`）：文件是真相源，DB 是
  投影。新表必须接进 pump，不能另起一套写入。
- `store/id.go:15` 的 content-hash 主键思路可以直接复用 —— 重放幂等。
- 三张表里最值钱的是 `solved_by` 边：`record<trajectory>` + `RELATE` 让「错误→修复」
  成为可遍历的路径，这是普通关系库做起来很别扭的事。

## 路径

**1. 先看仓库有没有现成的 SurrealDB 设计**

```bash
wc -l docs/design/surrealdb-integration.md docs/design/surrealdb-integration-design.md
head -20 docs/design/surrealdb-integration.md          # PRD
head -14 docs/design/surrealdb-integration-design.md   # 开发设计
```

两篇共 786 行，第二篇第一句就是关键决策：**「WAL-first：文件永远是唯一真相源，
SurrealDB 是它的可查询投影」**。这句话直接约束了新设计能怎么做 —— 不能设计成「请求来了
就写 DB」。

**2. 看投影机制长什么样**

```bash
grep -n "^func |^type " internal/store/store.go internal/store/surrealdb.go
```

`Sink` 接口只有三个方法（`store.go:21`）：`Ping` / `UpsertBatch([]core.RequestLog)` /
`Close`。`Querier` 是**独立接口**（`store.go:34`），注释写明理由：「so a Sink does not
have to fake support」—— 照这个做法，轨迹写入也应该独立成 `TrajectorySink`。

**3. 确认旁路抓取的真实位置**

```bash
grep -n "fn func(Chunk)" internal/core/*.go | grep -v _test
```

`stream_registry.go:46` 的 `StreamWithFallback(req, fn)` 是所有上游流式 chunk 的唯一
出口。`stream_entry.go` 里每个 chunk 都要经过它才能写给客户端。

**这一步推翻了方案里的 `io.TeeReader`**：内容本来就要在内存里过一次回调，tee 是多余的
一层（还要再解析一遍字节）。

**4. 确认「反馈」从哪来**

```bash
grep -rn "tool_result|ToolCallID|is_error" --include="*.go" internal/protocol/anthropic_api.go
```

`anthropic_api.go:182` 显示 `tool_result` 是**下一轮请求**的内容 —— 模型的工具调用在
响应里，执行结果在用户侧，下一轮才回到网关。所以一轮的「动作」和「反馈」不在同一个
请求里。

## 关键发现

| 发现 | 证据 |
|---|---|
| 流式回调是旁路的天然位置 | `stream_registry.go:46`，chunk 必须过 `fn` 才能到客户端 |
| WAL-first 是已定决策，不是可选项 | `surrealdb-integration-design.md:12` |
| 独立接口而非扩展 `Sink` | `store.go:31-36` 的 `Querier` 就是这么做的，注释给了理由 |
| content-hash 主键适合重放 | `store/id.go:15` 注释：「re-pushing after a watermark rollback is idempotent」 |
| `stats` 表已占据「请求级」这个粒度 | 所以 trajectory 必须是**会话**粒度，否则两张表重复 |

## 弯路

**1. 第一版想成「一次请求 = 一条 trajectory」**

这样写最省事：`HandleChat` 结束就插一行。但那样和 `stats` 表几乎完全重合（同一个粒度、
同一批字段，只多了 messages），查询价值反而更低。

真正的粒度应该是**会话**：一系列轮次组成的链，`status` 是整个会话的结果（成功收尾 /
失败退出 / 被熔断中断）。改过来之后 `solved_by` 才有意义（才能表达「后面的轨迹修好了
前面的失败」）。

**2. 差点把 `exit_code` 写在响应那一侧**

初稿里 `step_event` 是在响应完成时一次性写全的（tool_name / command / exit_code）。
写到「意图→动作→反馈」那节才反应过来：**响应里只有 `tool_calls`，没有执行结果**。
`exit_code` 和 `stderr` 要到下一轮请求的 `role=tool` 消息里才有。

于是设计改成两阶段：响应时写 `outcome=pending`，下一轮请求到达时用 `tool_call_id` 配对
回填。**这是整套设计里最容易漏的一环**，漏了就会得到一个只有「想做什么」没有「结果如何」
的表，`solved_by` 无从建起。

## 捷径

判断「一个新产品功能能不能接进 WAL-first 投影体系」，四步：

```bash
# ① 已定的架构决策（别推翻，只能接）
head -30 docs/design/surrealdb-integration-design.md

# ② 投影接口的现状（扩展还是新开接口）
grep -n "type Sink interface" -A 10 internal/store/store.go

# ③ 主键策略（能否复用 content hash）
sed -n '15,32p' internal/store/id.go

# ④ schema 定义在哪、怎么加
grep -n "func ensureTables" -A 5 internal/store/surrealdb.go
```

判读规则：

- 已有 `WAL-first` → 写入永远先落文件，DB 只做投影；主路径不碰 DB
- 已有 `Querier` 这种「可选能力用独立接口」的先例 → 新能力照做，别往 `Sink` 里塞
- 主键用 content hash → 水位回滚、重复投影都安全
- `ensureTables` 目前是 `SCHEMALESS` + 一行语句 → 新表加 DEFINE 时注意**已存在的表
  不会被改成 SCHEMAFULL**，要有迁移意识

## 遗留

- `repo_hash` 的算法还没定：`git remote` 读不到时（非 git 目录）用什么兜底？可能退回
  绝对路径 hash，但那样跨机器就不通了
- `solved_by` 的判定规则（强/弱关联）是拍的，上线后要看人工抽样校准 confidence
- `turns` 压缩到「200 字符」这个数没依据，需要看实际查询需求调整
- SurrealDB 的全文索引（`DEFINE ANALYZER` + `SEARCH`）还没验证在 `stderr_summary` 上
  的中文分词效果 —— 报错信息常中英混排
