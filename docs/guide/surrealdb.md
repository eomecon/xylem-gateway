# SurrealDB 集成：启动指南

网关的运行时状态（请求日志、模型冷却）可以投影到 SurrealDB，获得结构化查询、聚合和
实时订阅。**默认关闭**（`storage.surrealdb.enable: false`），不开这个开关时行为与旧版
完全一致。设计取舍见 [docs/design/surrealdb-integration-design.md](../design/surrealdb-integration-design.md)。

两种启动方式，同一份代码：

| | A. docker-compose | B. 本地 |
|---|---|---|
| 数据库谁跑 | compose 里的 `surrealdb` 服务 | 宿主机自己起的实例 |
| 网关跑在哪 | compose 里的 `gateway` 服务 | 宿主机二进制（`xylem serve`） |
| endpoint | `ws://surrealdb:20202` | `ws://127.0.0.1:20202` |
| 适用 | 干净机器、一条命令起全栈 | 本机已有 SurrealDB 或不想进容器 |

端口固定 **20202**，因为 `127.0.0.1:8000` 已被这台机器上知识库用的 SurrealDB
（`NS=ops DB=kb`）占用 —— 两个实例各占一个端口，互不干扰。

## A. docker-compose 启动（推荐）

**一键启动**：

```bash
git clone https://github.com/eomecon/xylem.git   # 或 gitcode.com / gitee.com 上的同名路径
cd xylem
make stable-docker
```

`make stable-docker` 会自动：
- 从 `.env.example` 创建 `.env`（如果不存在）
- 创建 `config/` 目录和 `config.json`（启用 SurrealDB）
- 构建 `xylem-gateway:stable` 镜像并启动 gateway + surrealdb 容器

**手动配置**（可选）：

编辑 `.env` 设置 SurrealDB 凭据：

```bash
SURREAL_USER=root
SURREAL_PASS=换成你自己的强密码
```

编辑 `config/config.json` 调整配置（默认已启用 SurrealDB）：

```json
{
  "storage": {
    "surrealdb": {
      "enable": true,
      "endpoint": "ws://surrealdb:20202",
      "namespace": "xylem",
      "database": "gateway"
    }
  }
}
```

**验证**：

```bash
docker compose ps                     # 两个服务都应为 healthy
curl -fsS http://127.0.0.1:20202/health
curl -fsS http://127.0.0.1:10178/health
```

**常用命令**：

```bash
make stable-logs    # 查看日志
make stable-docker-down    # 停止服务
docker compose down -v   # 停止并删除数据卷
```

**4. TUI 连远程网关**

网关跑在容器里（或远程机器），TUI 默认连 `127.0.0.1:10178` 连不上。两种方式：

```bash
# 方式 A：显式指定
xylem tui --gateway http://<host>:10178

# 方式 B：直接 xylem tui，连不上时弹输入框让你填
xylem tui
# → 本地网关未启动，请输入远程网关地址
# → gateway: http://<host>:10178▌
```

## B. 本地启动

**1. 起数据库**（本机已有实例时跳过；注意 20202 避开知识库占用的 8000）

```bash
export SURREAL_USER=root
export SURREAL_PASS=换成你自己的强密码
surreal start --user "$SURREAL_USER" --pass "$SURREAL_PASS" \
  --bind 127.0.0.1:20202 surrealkv:~/.xylem/surreal.db

curl -fsS http://127.0.0.1:20202/health   # 验证
```

**2. 开配置**

`~/.xylem/config.json` 的 `storage` 段：

```json
{
  "storage": {
    "surrealdb": {
      "enable": true,
      "endpoint": "ws://127.0.0.1:20202",
      "namespace": "xylem",
      "database": "gateway"
    }
  }
}
```

**3. 凭据用环境变量，不进配置文件**

```bash
export XYLEM_SURREAL_USER=root
export XYLEM_SURREAL_PASS=换成你自己的强密码
```

无认证的实例（`surreal start --unauthenticated`）两个变量留空即可，空凭据合法。

**4. 启动网关并验证**

```bash
xylem serve
curl -fsS http://127.0.0.1:10178/health
```

网关日志里出现 `[xylem] surrealdb store: pump started` 表示投影已启动；出现
`surrealdb store unavailable, falling back to file ledger` 表示数据库连不上、已降级回
文件账本（网关照常工作，不退出）。

## 配置字段

`~/.xylem/config.json` 的 `storage.surrealdb`：

| 字段 | 默认 | 含义 |
|---|---|---|
| `enable` | `false` | 总开关。false 时行为与旧版完全一致 |
| `endpoint` | `ws://127.0.0.1:20202` | WebSocket 地址。compose 内是 `ws://surrealdb:20202` |
| `namespace` | `xylem` | SurrealDB namespace |
| `database` | `gateway` | SurrealDB database |
| `allow_raw_sql` | `false` | 是否放行 `/api/stats/query` 裸 SurrealQL。仅监听 loopback 时才建议开 |
| `batch_size` | `200` | pump 单批投影条数 |
| `flush_interval_ms` | `1000` | pump 刷写间隔 |
| `retention_days` | `14` | 历史保留天数，超期被清扫（定时 `DELETE`，不是原生 TTL） |
| `sweep_interval_ms` | `3600000` | 清扫间隔 |

环境变量（不进配置文件，见下方「认证」）：

| 变量 | 含义 |
|---|---|
| `XYLEM_SURREAL_ENDPOINT` | 覆盖配置的 `endpoint`（compose 模式用） |
| `XYLEM_SURREAL_USER` / `XYLEM_SURREAL_PASS` | 凭据。**只在配置文件之外读**，`GET /api/config` 不会泄露 |

## 认证规则

```
XYLEM_SURREAL_USER / XYLEM_SURREAL_PASS（环境变量）
        ↓ 都没有
匿名连接（无认证实例合法）
        ↓ 服务端拒绝
启动时报错并提示设环境变量
```

- **只有认证失败才退出**；连接失败不退出（降级回文件账本，网关照跑）。
- endpoint 指向非 loopback 且没有凭据时，启动打一条警告（不阻止，可能内网受信）。
- 密码永远不进 `config.json` —— 它会被备份、被 `GET /api/config` 返回、被贴进 issue。

## 排错

| 症状 | 原因 | 处理 |
|---|---|---|
| 启动报 `surrealdb auth failed` | 凭据缺失或错误 | 设 `XYLEM_SURREAL_USER/PASS`；无认证实例把这两个变量删掉 |
| 日志出现 `falling back to file ledger` | 数据库连不上 | 检查 `curl http://127.0.0.1:20202/health`；网关在降级工作，DB 恢复后泵自动接上 |
| 端口冲突 | 20202 已被别的进程占用 | `lsof -i :20202` 查占用；或改配置的 `endpoint` 和库的 `--bind` |
| 历史查询 404 | `enable: false` | `/api/stats/history` 只在开启后注册 |
| 想跑裸 SurrealQL | 默认关闭注入面 | 开 `allow_raw_sql: true` 且确认只监听 `127.0.0.1`，再用 `/api/stats/query` |
