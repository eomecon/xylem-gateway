# 三档环境

xylem-gateway 在本机跑三套互不干扰的环境：开发、验证、正式。端口、数据目录、镜像 tag 全部错开，
任何一档出问题不会污染另外两档。

---

## 开发（dev）

日常写代码、调试用。

| 项 | 值 |
|---|---|
| 命令 | `make docker`（构建 + 起正式栈） |
| 端口 | gateway `10178`，SurrealDB `20202` |
| 数据目录 | `~/.xylem` |
| 镜像 tag | `xylem-gateway:dev`（本地构建，每次覆盖） |
| 卷 | `sockeye_surrealdb-data` |

**什么时候用**：写代码、本地调试、看日志（`make logs`）、进容器（`make shell`）。

**注意**：`make docker` 会重建镜像并重启容器，正在跑的请求会断。

---

## 验证（verify）

候选镜像的隔离验收环境，端口和数据与正式完全分开。

| 项 | 值 |
|---|---|
| 命令 | `make verify VERSION=rc-<sha>` |
| 端口 | gateway `10179`，SurrealDB `20203` |
| 数据目录 | `~/.xylem-verify` |
| 镜像 tag | `xylem-gateway:rc-<sha>`（由 `docker-build` 构建） |
| 卷 | `xylem-verify_surrealdb-data-verify` |
| compose 项目名 | `xylem-verify`（`-p` 隔离，不与默认项目冲突） |

**什么时候用**：代码改完、准备发布之前，用 `make verify` 一条命令跑完构建→起验证实例→等健康→冒烟→清理。

**一条命令**：

```sh
make verify VERSION=rc-abc123
```

内部流程：
1. `docker-build`：用 `docker-compose.build.yml` 覆盖层构建 `xylem-gateway:rc-abc123`
2. `verify-up`：用独立项目名 `xylem-verify` 起 gateway + surrealdb
3. 健康检查：最多 60 秒（10 次 `curl /health`，间隔 6 秒）；失败时打印网关日志尾 30 行
4. 冒烟：`/health` 返回 ok，`/v1/models` 返回 200 或 401（未带 token 时 401 说明路由在）
5. 清理：`docker compose -p xylem-verify down`（**不加 `-v`**，卷保留）

任何一步失败都会 `exit 1`，且通过 `trap` 保证验证实例被 down 掉，不会留下僵尸容器。

**手动操作**（不常用）：

```sh
make verify-up VERSION=rc-abc123   # 只起不验
make logs-verify                    # 跟日志
make shell-verify                   # 进容器
make verify-down                    # 停掉（卷保留）
```

---

## 正式（prod）

只跑通过 `make verify` 的镜像 tag。

| 项 | 值 |
|---|---|
| 命令 | `make docker-up`（只启动，不构建） |
| 端口 | gateway `10178`，SurrealDB `20202` |
| 数据目录 | `~/.xylem` |
| 镜像 tag | 通过验收的 `rc-<sha>` 或正式发布版本 |
| 卷 | `sockeye_surrealdb-data` |

**什么时候用**：日常服务。正式 compose 只认 `image:`，不 `build:`——`docker compose up` 不会重建镜像。

**⚠️ 任何情况下不要在验证环境里跑正式数据**：验证环境的 `~/.xylem-verify` 是独立目录，与正式的 `~/.xylem` 完全隔离。不要把正式的配置、数据库或 token 复制到验证环境。

---

## 验收通过后怎么晋升

一个候选镜像从构建到上线的完整路径：

```
1. 构建候选
   make verify VERSION=rc-abc123
   # 通过 → 最后一行输出: verify ok: image=xylem-gateway:rc-abc123 gateway=10179

2. 记录镜像 Id（发布记录里留痕）
   docker image inspect xylem-gateway:rc-abc123 --format '{{.Id}}'
   # 例: sha256:e3b0c44298fc1c149afbf4c8996fb924...

3. 正式环境切到这个 tag
   # 在 .env 里设 VERSION=rc-abc123（或 XYLEM_IMAGE=xylem-gateway:rc-abc123）
   make docker-up
   # 或
   docker compose up -d
```

**关键约束**：
- 正式环境**只跑**通过 `make verify` 的 tag，不直接跑 `dev` 或未经冒烟的镜像
- 镜像是本机构建、本机使用，不推 registry
- 晋升时不改镜像内容——正式用的就是验证实例跑过的那个 tag，`docker image inspect` 的 Id 一致
