# 两档环境 × 两种跑法

xylem-gateway 本机只分两档数据环境：**验证**（verify）和**正式**（stable）。每档都有两种跑法：
**本地二进制**（`make dev` / `make stable`，不碰 docker）和 **docker**（`make dev-docker` / `make stable-docker`）。
端口、数据目录、compose 项目名、镜像 tag 全部错开，任一套出问题不会污染另一套。

一张表记住全部：

|              | 本地二进制（不用镜像） | Docker（用镜像） |
|--------------|------------------------|------------------|
| **临时验证** | `make dev`             | `make dev-docker` |
| **正式**     | `make stable`          | `make stable-docker` |

| 目标 | 跑法 | 端口 | 数据目录 | 镜像 tag / 项目名 |
|------|------|------|----------|-------------------|
| `make dev` | 本地 `./xylem serve`，改 `*.go` 自动重建重启 | gateway `10179` | `~/.xylem-verify` | — |
| `make dev-docker` | compose 验证栈 | `10179` / surreal `20203` | `~/.xylem-verify` | `xylem-gateway:dev`，项目 `xylem-verify` |
| `make stable` | 本地 `./xylem serve` | gateway `10178` | `~/.xylem` | — |
| `make stable-docker` | compose 正式栈 | `10178` / surreal `20202` | `~/.xylem` | `xylem-gateway:stable`，项目 `xylem-gateway` |

---

## 验证（verify）——日常写代码、调试、验收

### `make dev`（最快，推荐日常用）

编译后本地跑，改 `*.go` 自动重建并重启进程。数据用 `~/.xylem-verify`，和正式完全隔离。

```sh
make dev
# dev: http://localhost:10179  data=/data/home/kube/.xylem-verify  (watching *.go — Ctrl-C to stop)
```

- 打开 `http://localhost:10179/ui/`（落地页）/ `http://localhost:10179/ui/console/`（控制台）
- `Ctrl-C` 停。
- 数据目录靠 `XYLEM_CONFIG_DIR=~/.xylem-verify` 注入（`XYLEM_CONFIG_DIR` 优先级最高、无条件生效）。

### `make dev-docker`（验证容器化产物）

构建 `xylem-gateway:dev` 镜像并起验证栈（端口 `10179` / surreal `20203`，独立 compose 项目 `xylem-verify`）。

```sh
make dev-docker
# VERIFY gateway   http://localhost:10179   (image xylem-gateway:dev)
```

配套：

```sh
make dev-logs            # 跟验证栈日志
make dev-shell           # 进验证栈容器
make dev-docker-down     # 停掉（卷保留）
```

**为什么不会再"拉镜像"**：镜像 tag 固定为 `xylem-gateway:dev`，build 和 run 用同一个值，compose 永远在本机找到镜像，不会去 registry 拉。

---

## 正式（stable）

### `make stable-docker`（正式部署，只认镜像）

构建 `xylem-gateway:stable` 镜像并起正式栈（端口 `10178` / surreal `20202`）。
项目名固定 `xylem-gateway`，与主工作区起的正式容器同一个——从 worktree 里跑也不会起成新栈撞端口。

```sh
make stable-docker
# PROD gateway   http://localhost:10178   (image xylem-gateway:stable)
```

配套：

```sh
make stable-logs         # 跟正式日志
make stable-shell        # 进正式容器
make stable-restart      # 只重启进程，不重建镜像
make stable-docker-down  # 停掉（卷保留）
```

### `make stable`（不用容器时，本地跑正式数据）

本地二进制跑正式数据 `~/.xylem`、端口 `10178`。因为 `10178` 平时被正式容器占着，
它会先检查端口：被占用就提示先 `make stable-docker-down`。

```sh
make stable
```

---

## 数据隔离要点

- **验证**永远用 `~/.xylem-verify`，**正式**用 `~/.xylem`，两个目录互不重叠。
- ⚠️ 不要把正式的配置、数据库或 token 复制进验证目录。
- 验证栈的 compose 项目名是 `xylem-verify`（`-p` 隔离），正式是 `xylem-gateway`；
  两套容器、网络、卷各自独立，可同时运行（`10179` 与 `10178` 并存）。
- 镜像是本机构建、本机使用，**不推 registry**。

---

## 常用工具目标（与运行无关）

```sh
make build      # 编译 ./app -> ./xylem
make check      # pre-commit 门禁（genroutes --check + build + vet + test）
make test       # 单测
make e2e        # 容器化端到端（mock upstream，按需本地跑）
make vuln       # govulncheck 依赖扫描（按需本地跑）
make snapshot   # 交叉编译发布包到 dist/
make help       # 列出全部目标
```
