# 开发设计：SurrealDB 集成

对应 PRD：[surrealdb-integration.md](surrealdb-integration.md)
状态：方案待定（`needs-design`）

## 一、先说一个跟 PRD 不同的决策

PRD 写的是「把存储从 JSON 文件迁到 SurrealDB，DB 不可用时降级回文件」。按那个写法，
降级路径有两条写入分支（DB / 文件），中途切换会丢一段数据：DB 挂了写文件，DB 恢复后
这段在文件里、不在 DB 里，两边都不完整，合并逻辑还得自己写。

**改成 WAL-first：文件永远是唯一真相源，SurrealDB 是它的可查询投影。**

```
写路径（不变）                     投影路径（新增）
RecordRequest                       pump goroutine
   ↓                                   ↓
内存计数（不变）                    读文件增量 → upsert 到 SurrealDB
   ↓                                   ↓
stats.jsonl（不变）    ←── 水位 ──→   watermark 文件
```

三个后果，全部是好的：

1. **现有写入路径零改动**。`appendStat` 一行不改，回归风险接近零。
2. **降级是免费的**。DB 挂了，pump 停在那里重试，账本照常写。不需要「切换」这个动作，
   所以也没有切换时的数据丢失窗口。
3. **迁移工具退化成「把水位拨到 0」**。不需要单独的导入逻辑，pump 会把历史全推一遍。

代价是投影有延迟（pump 批量推，秒级），不能拿 DB 当实时真相源。对「控制台实时刷新」
够用，对「路由决策」不够用 —— 但路由决策本来就该读内存，见下。

## 二、为什么不把查询也搬进 DB

`GET /api/stats` 是控制台每次轮询都打的接口，现在读的是内存计数器
（`IntentStat` / `bySource` / `byClient` / `byProvider` / `byModel` + `statsRecent` 环形
缓冲），p50 亚毫秒。**这个不能改成 SQL**，否则控制台每次刷新都打一次 DB 聚合。

所以分工写死：

| 用途 | 数据源 | 理由 |
|---|---|---|
| `/api/stats` 快照 | 内存计数器（不变） | 高频、要求亚毫秒 |
| `/api/stats/history` 历史查询 | SurrealDB | 低频、要过滤/聚合 |
| 路由决策（选模型、查冷却） | 内存 map（不变） | 每个请求都跑，不能打 DB |
| 冷启动恢复 | 文件（不变）→ 再同步到 DB | 已有逻辑 |

一句话：**DB 只承担「内存装不下的历史」和「内存算不动的聚合」**，不进入热路径。

## 三、包结构

```
internal/store/
├── store.go        # Sink 接口、Config、Open()
├── wal.go          # 水位读写 + pump 循环 + 优雅退出
├── surrealdb.go    # SDK 客户端、批量 upsert、查询
├── schema.go       # DEFINE TABLE / DEFINE INDEX 语句常量
├── cooldown.go     # 冷却状态的全量对账（见第五节）
├── history.go      # 结构化历史查询（/api/stats/history）
└── surrealdb_integration_test.go  # build tag: surrealdb
```

不放进 `internal/core`：`core` 是路由域，加一个网络依赖进来会让单测都得连库。
`store` 单向依赖 `core`（只用 `core.RequestLog` 类型），反过来不行。

## 四、接口

```go
// Sink 是投影目标。只有一种实现需要：SurrealDB。
// 文件不是 Sink —— 它是真相源，不在这个抽象里。
type Sink interface {
    // UpsertBatch 幂等写入一批日志。同一 id 重复写不产生重复行。
    UpsertBatch(ctx context.Context, logs []core.RequestLog) error
    // Query 执行结构化历史查询（不是裸 SQL，见第六节）。
    Query(ctx context.Context, q HistoryQuery) ([]HistoryRow, error)
    // Ping 用于健康探测，pump 用它决定是否重试。
    Ping(ctx context.Context) error
    Close(ctx context.Context) error
}
```

`UpsertBatch` 的幂等性是关键：水位回退（比如文件被截断后重新对齐）会重推已经写过的
记录，靠 `UPSERT` + 确定性 id 去重，不需要「恰好一次」这种做不到的保证。

**记录 id 怎么定**：`RequestLog` 现在没有唯一键。用
`sha256(time|source|client|requested|provider|model|latency_ms)` 取前 16 字节做
`stats:<hex>`。同一行 JSONL 永远算出同一个 id，重推幂等。不用自增 id —— 那要求
严格顺序，pump 批量并发时会打架。

## 五、冷却状态：全量对账，不做增量

冷却跟 stats 不一样：它是**小而整**的状态（`cooldown.json` 现在最多几十条，每次
`saveCooldowns` 都是整份重写）。所以不做增量日志，做全量对账：

```
saveCooldowns() 成功写文件后
   → 标记 dirty
   → pump 下一轮读到 dirty
   → 事务：DELETE cooldown; INSERT 当前全量
```

- 事务保证读到的要么是旧全集、要么是新全集，没有中间态（这是 PRD F2 要的原子性）。
- 停机期间 DB 里是旧全集，恢复后第一次对账自动纠正 —— 不需要补日志。
- 全集小，全删全插的成本可以忽略；换来的是「不需要处理乱序和补偿」。
- 失败不阻塞：`saveCooldowns` 只 log（现有行为），dirty 标记留着下次重试。

## 六、查询接口：结构化参数，不暴露裸 SQL

PRD 里我写了 `/api/stats/query` 接任意 SurrealQL。**这里改掉**：那是个注入面，能跑
`DELETE` / `DEFINE`，一旦网关不在 loopback 上就是远程改库。

改成结构化参数：

```
GET /api/stats/history
  ?from=2026-12-09T00:00:00Z
  &to=2026-12-09T12:00:00Z
  &model=claude-opus-4.5
  &status=error
  &group_by=model
  &limit=200
```

服务端把参数拼成参数化的 SurrealQL（变量绑定，不拼字符串）。需要临时裸查询时，开
`storage.surrealdb.allow_raw_sql: true` 且仅监听 `127.0.0.1` 才放行 —— 默认关。

## 七、水位与 pump

**水位文件**：`~/.xylem/surrealdb.watermark`，内容是「已投影到第几行」。用现有的
`fsx.WriteFileAtomic` 写，崩溃不会写出半个文件。

**pump 循环**：

```
每 1s 或每积攒 200 条（先到者）：
  1. 读文件从 watermark 起的新行
  2. 解析成 []RequestLog，跳过坏行（现有 loadStats 的容错逻辑复用）
  3. sink.UpsertBatch
  4. 成功 → 推进 watermark 并落盘
     失败 → 不推进，指数退避（1s → 2s → 4s，上限 30s），记一次降级日志
```

**几个必须处理的边界**：

| 情况 | 处理 |
|---|---|
| 文件被 trim（`trimStatsFile` 重写） | 行号会错位。水位记录 `(行数, 文件 size)` 双值，size 对不上就全量重推（幂等，安全） |
| 水位文件丢失 | 从 0 重推。幂等，只是慢一次 |
| 进程重启 | 从水位继续，不重头 |
| DB 恢复 | 退避重试自然接上，不需要显式「切回」 |
| 关闭 | `Close` 时 flush 一次，然后停 pump |

**为什么用行号而不是字节偏移**：行号在 trim 后仍可从文件尾部倒推（现有
`readStatsTail` 已经在做这件事）；字节偏移在重写后完全失效。代价是 trim 时要按 size
校验，上面表格已列。

## 八、启动流程

```
main
 → core.CurrentRegistry()           // 不变，先保证网关能跑
 → store.Open(cfg.Storage.SurrealDB)
     ├─ enable=false          → 返回 nil sink，pump 不启动（默认）
     ├─ 连不上                → 打印警告，返回 nil sink（网关照常启动）
     └─ 连上                  → 建 schema（幂等 DEFINE），启动 pump
```

**关键：DB 起不来不影响网关启动。** 这条要在测试里钉死 —— 用一个指向
`ws://127.0.0.1:1` 的配置跑 `NewGateway`，断言没有 error 返回。

## 九、配置

按仓库惯例，行为由配置字段控制，不加 CLI flag：

```json
{
  "storage": {
    "surrealdb": {
      "enable": false,
      "endpoint": "ws://127.0.0.1:20202",
      "namespace": "xylem",
      "database": "gateway",
      "allow_raw_sql": false,
      "batch_size": 200,
      "flush_interval_ms": 1000,
      "retention_days": 14,
      "sweep_interval_ms": 3600000
    }
  }
}
```

**配置文件里没有 `username` / `password`**（见十五节）：认证只从
`XYLEM_SURREAL_USER` / `XYLEM_SURREAL_PASS` 环境变量读。敏感值不进会被备份、会被
`GET /api/config` 返回、会被贴进 issue 的配置文件。

`enable` 默认 `false`：升级到这个版本的机器行为完全不变，要开的人自己开。

## 十、Schema

```sql
DEFINE TABLE IF NOT EXISTS stats SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS time       ON stats TYPE datetime;
DEFINE FIELD IF NOT EXISTS source     ON stats TYPE string;
DEFINE FIELD IF NOT EXISTS client     ON stats TYPE string;
DEFINE FIELD IF NOT EXISTS requested  ON stats TYPE string;
DEFINE FIELD IF NOT EXISTS provider   ON stats TYPE string;
DEFINE FIELD IF NOT EXISTS model      ON stats TYPE string;
DEFINE FIELD IF NOT EXISTS status     ON stats TYPE string;
DEFINE FIELD IF NOT EXISTS error      ON stats TYPE option<string>;
DEFINE FIELD IF NOT EXISTS latency_ms ON stats TYPE int;
DEFINE FIELD IF NOT EXISTS tokens_in  ON stats TYPE int;
DEFINE FIELD IF NOT EXISTS tokens_out ON stats TYPE int;
DEFINE FIELD IF NOT EXISTS cached_in  ON stats TYPE option<int>;
DEFINE FIELD IF NOT EXISTS intent     ON stats TYPE option<string>;
DEFINE FIELD IF NOT EXISTS score      ON stats TYPE option<float>;

DEFINE INDEX IF NOT EXISTS idx_time   ON stats FIELDS time;
DEFINE INDEX IF NOT EXISTS idx_model  ON stats FIELDS model;
DEFINE INDEX IF NOT EXISTS idx_status ON stats FIELDS status;
DEFINE INDEX IF NOT EXISTS idx_provider ON stats FIELDS provider;

DEFINE TABLE IF NOT EXISTS cooldown SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS model       ON cooldown TYPE string;
DEFINE FIELD IF NOT EXISTS until       ON cooldown TYPE datetime;
DEFINE FIELD IF NOT EXISTS level       ON cooldown TYPE int;
DEFINE FIELD IF NOT EXISTS streak      ON cooldown TYPE int;
DEFINE FIELD IF NOT EXISTS hard_reason ON cooldown TYPE option<string>;
DEFINE INDEX IF NOT EXISTS idx_cooldown_model ON cooldown FIELDS model UNIQUE;
```

**一个坑**：现有 `RequestLog.Time` 是字符串 `"2006-01-02 15:04:05"`（见
`stats.go:334`），不是 RFC3339。投影时转 `time.Time` 再入库，否则 datetime 字段
收不下、索引也用不上。转换失败的行按坏行跳过并计数，不阻塞整批。

## 十一、测试策略

按仓库规矩，`make check` 必须保持确定性（不连外部服务）：

| 层 | 跑不跑 | 内容 |
|---|---|---|
| 单测（默认） | 跑 | 水位推进/回退、id 确定性、坏行跳过、退避序列、配置解析 |
| 降级测试（默认） | 跑 | 假 Sink 返回 error：账本照常写、水位不推进、网关启动不失败 |
| 集成测试 | 不跑 | `//go:build surrealdb`，真库，本机手动 `go test -tags surrealdb` |

**假 Sink 是必需品**，不是可选。没有它，上面「降级测试」那两条没法在 CI 里跑，而这
两条恰恰是这个设计最容易错的地方。

集成测试要覆盖的三条（本机跑，PR 描述里贴输出）：
1. 1000 条 JSONL → pump → DB 行数一致、抽查字段正确
2. 停库 → 写 10 条 → 起库 → 最终 DB 里有这 10 条
3. 文件 trim 后水位错位 → 自动全量重推 → 无重复行

## 十二、PR 拆分

按 `docs/dev/workflow.md`，一个 Issue 一个分支：

| # | Issue | 分支 | 交付 | 依赖 |
|---|---|---|---|---|
| 1 | store 骨架 + 配置 + 假 Sink | `feat/store-skeleton` | `internal/store` 接口、配置解析、单测 | — |
| 2 | stats 投影（水位 + pump + schema） | `feat/stats-projection` | 端到端 stats 入库、降级测试 | #1 |
| 3 | 历史查询 API | `feat/stats-history-api` | `/api/stats/history`、结构化参数 | #2 |
| 4 | 冷却对账 | `feat/cooldown-reconcile` | 全量对账 + 事务 | #2 |
| 5 | 控制台接历史查询 | `feat/console-history` | 前端查询面板 | #3 |
| 6 | config 多实例同步（可选） | `feat/config-live-sync` | live query → `refresh()` | #4 |

**#1 和 #2 可以合成一个 PR**：只出接口不出实现，review 时看不出设计对不对。

## 十三、已定的决策（2026-12-09）

| # | 问题 | 决定 |
|---|---|---|
| 1 | SurrealDB 谁跑 | **docker-compose 同时拉起数据库和网关**，两者一个栈，生命周期一致 |
| 2 | 历史保留 | **14 天**，定时清扫（见十四节：SurrealDB 没有原生 TTL） |
| 3 | cooldown 投影 | **做**，`/api/cooldown` 进控制台 |
| 4 | 认证 | **docker-compose 环境变量**注入，配置文件不存密码 |

## 十四、保留策略：定时清扫，不是 TTL

**SurrealDB 4.0 没有原生 TTL**。`surrealdb/surrealdb#1317`（"Native TTL … would let
the storage engine handle cleanup"）仍是 open 的 feature request，`DEFINE TABLE` 只支持
`CHANGEFEED`（变更流），没有过期时间。所以不能写 `DEFINE TABLE stats TTL 14d` —— 那
是个不存在的语法，写了会在启动建表时直接报错。

**实现方式：清扫跑在 pump 那个 goroutine 里**，第二个 ticker：

```
每小时（或配置的 sweep_interval_ms）：
  DELETE stats WHERE time < time::now() - 14d
```

放 pump 里而不是单独 goroutine / 单独的 cron 容器的理由：

- 复用同一条连接和同一套退避逻辑，DB 挂了清扫自然跟着停，恢复后自愈
- 不需要第二个进程，docker-compose 里少一个服务
- 清理失败不影响写入（两条路径互不阻塞）

**14 天做成配置而不是常量**：`storage.surrealdb.retention_days: 14`。清扫语句用变量
绑定 `time::now() - $retention`，不拼字符串。

**一个必须说清的行为差异**：`stats.jsonl` 是按行数截尾（`maxStatsLines`，保最近 N 条），
DB 是按时间保留（14 天）。两者会在负载差异大时错开 —— 低峰期文件可能只存了 2 天，
高峰期文件可能存了 20 天。这是故意的：文件管「最近 N 条的快速重放」，DB 管「14 天内
的任意查询」，两个目标本来就不一样。文档里写明，避免以后有人以为是一回事。

## 十五、两种运行方式

同一份代码，两种拓扑，只差配置和启动方式。**两种都要支持**，不能只做 compose：

| | A. docker-compose（库 + 网关同栈） | B. 本地（库在宿主机） |
|---|---|---|
| 谁跑数据库 | compose 里的 `surrealdb` 服务 | 宿主机已有实例（systemd / 手动 / 别的 docker 都行） |
| endpoint | `ws://surrealdb:20202` | `ws://127.0.0.1:20202` |
| 网关跑在哪 | compose 里的 `gateway` 服务 | 宿主机二进制（`xylem serve`） |
| 认证 | compose 变量注入 | 同左；无认证实例可留空 |
| 适用 | 干净机器、一条命令起全栈 | 本机已有 SurrealDB |

**为什么本地模式是硬需求，不是可选项**：这台机器上已经有一个 SurrealDB 跑在
`127.0.0.1:8000` 给知识库用（`NS=ops` `DB=kb`）。网关自己的实例监听 `127.0.0.1:20202` ——
两个实例各占一个端口，比共享一个实例更干净：知识库重启不牵连网关，网关建表、清扫也
不会碰到知识库的表。端口选择 `20202` 就是为了避开已经占用的 `8000`。

### A. docker-compose

```yaml
services:
  surrealdb:
    image: surrealdb/surrealdb:4.0.1
    command: start --user ${SURREAL_USER} --pass ${SURREAL_PASS} --bind 0.0.0.0:20202 rocksdb:/data/xylem.db
    volumes:
      - surreal-data:/data
    environment:
      SURREAL_USER: ${SURREAL_USER}
      SURREAL_PASS: ${SURREAL_PASS}
    ports:
      # 宿主机工具（surreal sql / 控制台）走这个口；容器间通信不用它
      - "127.0.0.1:20202:20202"
    healthcheck:
      # 用 HTTP /health 而不是 ws，健康检查不该依赖 WebSocket 握手
      test: ["CMD", "curl", "-fsS", "http://127.0.0.1:20202/health"]
      interval: 5s
      timeout: 3s
      retries: 12

  gateway:
    build: .
    depends_on:
      surrealdb:
        condition: service_healthy
    environment:
      XYLEM_SURREAL_ENDPOINT: ws://surrealdb:20202
      XYLEM_SURREAL_USER: ${SURREAL_USER}
      XYLEM_SURREAL_PASS: ${SURREAL_PASS}
    ports:
      - "127.0.0.1:10178:10178"
```

`depends_on: service_healthy` 让正常路径干净启动。它**不替代**降级逻辑：运行中数据库
重启时，`store` 照样按第八节退避重试，不依赖 compose 的启动顺序。

### B. 本地

```bash
# 0. 没有现成实例时，起一个（20202 避开知识库占用的 8000）
surreal start --user "$SURREAL_USER" --pass "$SURREAL_PASS" \
  --bind 127.0.0.1:20202 rocksdb:~/.xylem/surreal.db

# 1. 确认库在跑（本机已有实例时跳过上一步）
curl -fsS http://127.0.0.1:20202/health

# 2. 开配置（~/.xylem/config.json 的 storage 段）
#    {
#      "storage": {"surrealdb": {
#        "enable": true,
#        "endpoint": "ws://127.0.0.1:20202",
#        "namespace": "xylem", "database": "gateway"
#      }}
#    }

# 3. 需要认证的实例才设这两个变量；无认证实例留空
export XYLEM_SURREAL_USER=root
export XYLEM_SURREAL_PASS=secret

# 4. 起网关
xylem serve
```

本地模式不提供 compose 文件、也不改系统服务 —— 数据库的生命周期归宿主机管，网关只连
不拉起。这与第八节「DB 起不来不影响网关启动」一致：连不上就降级，账本照常写文件。

### 认证优先级

```
XYLEM_SURREAL_USER / XYLEM_SURREAL_PASS（环境变量）
        ↓ 都没有
匿名连接（SurrealDB 未启用认证时的合法用法）
        ↓ 服务端拒绝
启动时报错，提示设环境变量 —— 不静默降级
```

- **配置文件里永远没有密码**：它会被备份、被 `GET /api/config` 返回、被贴进 issue。
- **无认证实例合法**：本地开发常以 `surreal start --unauthenticated` 或默认无凭据启动，
  这时空凭据必须能用，不能因为「没设密码」就拒绝启动。
- **非 loopback + 无认证要警告**：`endpoint` 指向非 `127.0.0.1`/`localhost`/compose 服务名
  且没有凭据时，启动打一条警告。这不阻止启动（可能是内网受信环境），但必须让操作者看见。
- **只有认证失败才退出**，连接失败不退出 —— 前者是配置错误，后者是暂时不可用。

**健康检查用 HTTP 不是 WebSocket**：`curl` 打 `/health` 就够，WebSocket 握手依赖更多
东西，健康检查越简单越不容易误报。
