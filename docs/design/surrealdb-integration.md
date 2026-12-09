# PRD: xylem-gateway SurrealDB 集成

## 一句话

把网关的运行时状态（请求日志、模型冷却、配置）从本地 JSON 文件迁移到 SurrealDB，解锁查询、聚合、实时订阅能力，为多实例部署和知识库集成铺路。

## 谁用、典型场景

### 场景 1：运维查询错误率

```
$ curl http://localhost:10178/api/stats/query \
  -d '{"sql": "SELECT model, count() AS errors FROM stats WHERE error IS NOT NONE AND time > time::now() - 1h GROUP BY model"}'

→ {
  "results": [
    {"model": "claude-opus-4.5", "errors": 12},
    {"model": "gpt-4o", "errors": 3}
  ]
}
```

**现在做不到**：stats.jsonl 要全量加载到内存，手动过滤聚合。

### 场景 2：控制台实时刷新

```
[控制台前端]
1. 建立 WebSocket 连接到 /api/stats/live
2. 订阅 stats 表的变更
3. 每次新请求完成，控制台自动刷新，无需轮询
```

**现在做不到**：控制台每 5 秒轮询 `/api/stats`，延迟高、浪费带宽。

### 场景 3：多实例共享配置

```
[实例 A] 修改配置：添加新 provider
[实例 B] 通过 live query 收到变更通知，自动重载配置
```

**现在做不到**：每个实例读自己的 config.json，修改要同步到所有机器。

### 场景 4：知识库集成（未来）

```
[用户] 查询 "如何配置 Anthropic provider"
[网关]
1. 从 SurrealDB 的 knowledge 表检索相关文档（向量 + BM25）
2. 注入到 agent 上下文
3. 返回答案
```

**现在做不到**：没有向量检索能力，只能靠全文搜索。

## 范围（做）

### F1 请求日志迁移（stats）

**数据模型**：

```sql
DEFINE TABLE stats SCHEMAFULL;
DEFINE FIELD time ON stats TYPE datetime;
DEFINE FIELD source ON stats TYPE string;  -- openai / anthropic / responses
DEFINE FIELD client ON stats TYPE string;  -- Claude Code / Codex CLI / curl
DEFINE FIELD requested ON stats TYPE string;
DEFINE FIELD provider ON stats TYPE string;
DEFINE FIELD model ON stats TYPE string;
DEFINE FIELD status ON stats TYPE string;  -- ok / error
DEFINE FIELD error ON stats TYPE option<string>;
DEFINE FIELD latency_ms ON stats TYPE int;
DEFINE FIELD tokens_in ON stats TYPE int;
DEFINE FIELD tokens_out ON stats TYPE int;
DEFINE FIELD cached_in ON stats TYPE option<int>;
DEFINE FIELD intent ON stats TYPE option<string>;  -- chat / code / reasoning / long
DEFINE FIELD score ON stats TYPE option<float>;

DEFINE INDEX idx_time ON stats FIELDS time;
DEFINE INDEX idx_model ON stats FIELDS model;
DEFINE INDEX idx_status ON stats FIELDS status;
```

**API**：

```
GET /api/stats
→ 返回最近 200 条请求（兼容现有接口）

GET /api/stats/query?sql=SELECT ...
→ 执行 SurrealQL 查询，返回结果

GET /api/stats/live
→ WebSocket 端点，订阅 stats 表的实时变更
```

**降级策略**：
- SurrealDB 不可用时，写回 stats.jsonl（保留现有逻辑）
- 启动时检测 SurrealDB 连接，失败则打印警告并降级

**验收标准**：
- 请求日志写入 SurrealDB，延迟 < 5ms（本地 WebSocket）
- `/api/stats` 返回格式与现有接口兼容
- `/api/stats/query` 支持任意 SurrealQL
- SurrealDB 不可用时，自动降级到文件存储

### F2 冷却状态迁移（cooldown）

**数据模型**：

```sql
DEFINE TABLE cooldown SCHEMAFULL;
DEFINE FIELD model ON cooldown TYPE string;
DEFINE FIELD until ON cooldown TYPE datetime;
DEFINE FIELD level ON cooldown TYPE int;
DEFINE FIELD streak ON cooldown TYPE int;
DEFINE FIELD hard_reason ON cooldown TYPE option<string>;

DEFINE INDEX idx_model ON cooldown FIELDS model UNIQUE;
```

**API**：

```
GET /api/cooldown
→ 返回所有冷却中的模型

POST /api/cooldown/clear
→ 清除指定模型的冷却状态
```

**事务保证**：
- 更新冷却状态 + 更新健康度统计，必须在同一事务内
- 避免中间状态被读到（冷却已更新但健康度未更新）

**降级策略**：
- SurrealDB 不可用时，写回 cooldown.json
- 启动时从 cooldown.json 导入初始数据到 SurrealDB

**验收标准**：
- 冷却状态写入 SurrealDB
- 事务保证原子性
- SurrealDB 不可用时，自动降级到文件存储

### F3 配置迁移（config，可选）

**数据模型**：

```sql
DEFINE TABLE config SCHEMAFULL;
DEFINE FIELD key ON config TYPE string;
DEFINE FIELD value ON config TYPE any;
DEFINE FIELD updated_at ON config TYPE datetime;

DEFINE INDEX idx_key ON config FIELDS key UNIQUE;
```

**API**：

```
GET /api/config
→ 返回完整配置

PUT /api/config
→ 更新配置（事务）

GET /api/config/live
→ WebSocket 端点，订阅配置变更
```

**多实例同步**：
- 实例 A 修改配置 → 写入 SurrealDB
- 实例 B 通过 live query 收到变更 → 自动重载

**降级策略**：
- SurrealDB 不可用时，读写本地 config.json
- 启动时从 config.json 导入到 SurrealDB（如果 SurrealDB 为空）

**验收标准**：
- 配置写入 SurrealDB
- 多实例通过 live query 同步
- SurrealDB 不可用时，自动降级到文件存储

### F4 控制台集成

**实时订阅**：
- 控制台通过 WebSocket 订阅 stats 变更
- 每次新请求完成，控制台自动刷新

**查询界面**：
- 提供 SurrealQL 查询输入框
- 支持保存常用查询

**验收标准**：
- 控制台实时刷新，延迟 < 1s
- 支持自定义 SurrealQL 查询

### F5 数据迁移工具

**CLI 命令**：

```
xylem migrate stats --from stats.jsonl --to surrealdb://localhost:8000
xylem migrate cooldown --from cooldown.json --to surrealdb://localhost:8000
xylem migrate config --from config.json --to surrealdb://localhost:8000
```

**验收标准**：
- 从 JSON/JSONL 导入到 SurrealDB
- 导入过程可中断恢复
- 导入后数据一致性校验

## 范围（不做）

- **不做向量检索**：SurrealDB 支持向量索引，但知识库集成是另一个 PRD
- **不做分布式部署**：SurrealDB 支持集群，但当前单实例足够
- **不做数据分片**：stats 表按时间分区，但 SurrealDB 自动处理
- **不做备份恢复**：SurrealDB 自带 `EXPORT` / `IMPORT`，不需要额外工具
- **不做权限管理**：SurrealDB 支持 RBAC，但当前单用户场景不需要

## 技术选型

### SurrealDB 版本

- **服务端**：SurrealDB 4.0.1（当前最新稳定版）
- **Go SDK**：`github.com/surrealdb/surrealdb.go/v2` v2.0.1
- **Go 版本**：1.24+（当前项目 1.26，满足）

### 连接方式

- **协议**：WebSocket（`ws://localhost:8000`）
- **理由**：支持 live queries、事务、自动重连
- **备选**：HTTP（`http://localhost:8000`），不支持 live queries

### 认证

- **用户**：root（`root` / `root`）
- **命名空间**：`xylem`
- **数据库**：`gateway`

### 命名约定

- 表名：小写复数（`stats`, `cooldown`, `config`）
- 字段名：小写下划线（`tokens_in`, `latency_ms`）
- 索引名：`idx_<字段>`（`idx_time`, `idx_model`）

## 实施计划

### Phase 1：stats 迁移（2 周）

**Week 1**：
1. 本地安装 SurrealDB 4.0.1
2. 创建 `internal/store/stats.go`，封装 SurrealDB 操作
3. 实现 `RecordStats()` 写入 SurrealDB
4. 实现降级逻辑：SurrealDB 不可用时写 stats.jsonl

**Week 2**：
1. 实现 `/api/stats/query` 端点
2. 实现 `/api/stats/live` WebSocket 端点
3. 编写数据迁移工具 `xylem migrate stats`
4. 集成测试：验证查询、实时订阅、降级

**验收**：
- 请求日志写入 SurrealDB，延迟 < 5ms
- `/api/stats/query` 支持任意 SurrealQL
- SurrealDB 不可用时，自动降级到文件存储

### Phase 2：cooldown 迁移（1 周）

**Week 3**：
1. 创建 `internal/store/cooldown.go`
2. 实现 `UpdateCooldown()` 事务
3. 实现降级逻辑
4. 编写数据迁移工具 `xylem migrate cooldown`

**验收**：
- 冷却状态写入 SurrealDB
- 事务保证原子性
- SurrealDB 不可用时，自动降级

### Phase 3：控制台集成（1 周）

**Week 4**：
1. 控制台改用 WebSocket 订阅 stats 变更
2. 添加 SurrealQL 查询输入框
3. 支持保存常用查询

**验收**：
- 控制台实时刷新，延迟 < 1s
- 支持自定义 SurrealQL 查询

### Phase 4：config 迁移（可选，1 周）

**Week 5**：
1. 创建 `internal/store/config.go`
2. 实现多实例同步（live query）
3. 实现降级逻辑
4. 编写数据迁移工具 `xylem migrate config`

**验收**：
- 配置写入 SurrealDB
- 多实例通过 live query 同步

## 判定口径

### 性能

- **写入延迟**：stats 写入 SurrealDB < 5ms（本地 WebSocket）
- **查询延迟**：`SELECT count() FROM stats` < 100ms（100 万条记录）
- **实时订阅**：变更推送到控制台 < 1s

### 可靠性

- **降级触发**：SurrealDB 不可用时，5s 内切换到文件存储
- **数据一致性**：事务保证冷却 + 健康度更新的原子性
- **恢复**：SurrealDB 恢复后，自动切回，不丢失中间数据

### 兼容性

- **API 兼容**：`GET /api/stats` 返回格式与现有接口一致
- **数据迁移**：从 JSON/JSONL 导入 SurrealDB，无数据丢失
- **降级透明**：用户无感知，日志记录降级事件

## 依赖与待定

| 依赖 | 状态 | 备注 |
|------|------|------|
| SurrealDB 4.0.1 | 待安装 | Docker 或二进制 |
| Go SDK v2.0.1 | 待集成 | `go get github.com/surrealdb/surrealdb.go/v2` |
| WebSocket 库 | ✅ 已有 | `internal/sse` 可复用 |
| 控制台前端 | ✅ 已有 | 需改造为 WebSocket 订阅 |

## 风险与缓解

### 风险 1：SurrealDB 服务不可用

**影响**：网关无法写入日志、更新冷却状态

**缓解**：
- 降级到文件存储（保留现有逻辑）
- 启动时检测 SurrealDB 连接，失败则打印警告
- 监控 SurrealDB 健康状态，告警

### 风险 2：WebSocket 连接断开

**影响**：实时订阅中断

**缓解**：
- SDK 内置自动重连（`WithReconnectAttempts(10)`）
- 重连失败后降级到轮询

### 风险 3：数据迁移丢失

**影响**：历史日志、冷却状态丢失

**缓解**：
- 迁移前备份 JSON/JSONL 文件
- 迁移后校验数据一致性
- 保留原文件 7 天，可回滚

### 风险 4：性能退化

**影响**：SurrealDB 查询比文件存储慢

**缓解**：
- 本地 WebSocket，延迟 < 5ms
- 索引优化（time, model, status）
- 查询结果缓存（1s TTL）

## 给下一位的交接

1. 本地安装 SurrealDB 4.0.1（Docker 推荐）
2. 创建 `internal/store/` 目录，封装 SurrealDB 操作
3. 实现 Phase 1 的 stats 迁移
4. 编写数据迁移工具
5. 集成测试：验证查询、实时订阅、降级

## 变更记录

- **v1.0** (2026-12-09): 初版
