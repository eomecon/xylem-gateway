# Xylem Gateway

<p align="right">
  <img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%9C%93-2f81f7?style=flat-square">
  <a href="docs/en/README.md"><img alt="English" src="https://img.shields.io/badge/English-%E2%86%92-6e7781?style=flat-square"></a>
</p>

[![ci](https://github.com/eomecon/xylem/actions/workflows/ci.yml/badge.svg)](https://github.com/eomecon/xylem/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/eomecon/xylem)](https://github.com/eomecon/xylem/releases/latest)
[![agents](https://img.shields.io/badge/agents-5-2f81f7)](docs/guide/cli.md)
[![go](https://img.shields.io/badge/go-1.27%2B-blue)](go.mod)
[![license](https://img.shields.io/github/license/eomecon/xylem)](LICENSE)

把多个模型厂商统一到一个本地端点。Claude Code、Codex CLI、OpenCode、omp、Hermes Agent 等直接接入（未安装/可更新时在 TUI 里按 Enter 安装），
网关负责协议转换、模型选型与上游凭据保管：客户端只认一个地址，厂商 key 不出本机。

## 能力

- **三套协议入口**：OpenAI Chat Completions、Anthropic Messages、OpenAI Responses（Codex CLI 使用）
- **Agent 状态检测与一键安装**：`xylem agents` 对比本机版本与上游（npm registry / GitHub Releases），
  标出未安装与可更新；TUI 里按 Enter 执行官方安装脚本，完成后自动回到列表并继续配置
- **三种寻址方式**：`auto` 智能选型、指定模型名、`provider:model` 锁定厂商
- **模型表来自上游**：窗口 / 输出 / 图像能力不再由仓库手工维护，`xylem models sync` 从
  [models.dev](https://models.dev/api.json) 拉取并折算成本地表——新增模型不用改代码、不用重新打包；
  `auto` 不写死窗口，由网关按请求决定
- **可观测**：统计每次请求是否到达、命中哪个模型、来自哪个客户端、耗时多少
- **可运维**：Web 控制台管理厂商 / 模型 / 路由，厂商与模型均可单独启停
- **单二进制**：`xylem` 同时是网关与 CLI；静态资源打包在内，无运行时依赖
- **中英双语**：CLI、控制台与日志均支持中文 / 英文，默认跟随系统语言

默认监听 `:10178`，控制台 `http://127.0.0.1:10178/ui/`。添加模型时只填模型名称，
窗口 / 输出 / 图像能力、显示名都由模型表自动补全（质量、成本、延迟等路由权重收在“高级选项”里，可不管）。

## 快速开始

**1. 安装**

```bash
# macOS / Linux（从官网取脚本；默认装到 /usr/local/bin，不可写时退回 ~/.local/bin）
curl -fsSL https://eomecon.com/xylem/install.sh | sh

# 固定版本 / 自定义安装目录
curl -fsSL https://eomecon.com/xylem/install.sh | sh -s -- v2.8.0
curl -fsSL https://eomecon.com/xylem/install.sh | XYLEM_INSTALL_DIR=$HOME/bin sh

# 选下载源：github（默认）、gitee、gitcode；不指定时按地区自动选（大陆走 Gitee）
curl -fsSL https://eomecon.com/xylem/install.sh | sh -s -- --repo gitee
curl -fsSL https://eomecon.com/xylem/install.sh | sh -s -- --repo gitcode
```

```powershell
# Windows（PowerShell，10 1803+ 自带的 tar.exe 解包）
irm https://eomecon.com/xylem/install.ps1 | iex
```

可用环境变量：`XYLEM_VERSION`（版本）、`XYLEM_INSTALL_DIR`（目录）、`XYLEM_BASE_URL`（镜像，需同时给版本）、`XYLEM_REPO`（换仓库）。
Windows 装到 `%LOCALAPPDATA%\xylem\bin\xylem.exe` 并加入用户 PATH。脚本按 `checksums.txt` 校验后再落盘。

**2. 准备配置并启动**

```bash
mkdir -p ~/.xylem && cp config/example.json ~/.xylem/config.json
chmod 600 ~/.xylem/config.json        # 填入厂商 base_url 与 key
xylem serve                           # 或 xylem serve --addr :8080
```

**3. 接入 Agent**

```bash
xylem tui                              # 交互式：选 Agent → 选模型 → 写入配置
xylem setup --agent codex --model auto # 非交互（--dry-run 只预览）
xylem status                           # 网关状态 / 可用模型 / 各 Agent 当前配置
```

写入目标：Claude Code → `~/.claude/settings.json`；Codex CLI → `~/.codex/config.toml`；
写入前自动备份为 `*.bak-<时间戳>`。从源码构建见 [开发文档](docs/dev/development.md)。

**（可选）Docker 一键启动**

克隆仓库后 `make stable-docker` 自动构建并启动正式栈（gateway + SurrealDB）：

```bash
git clone https://github.com/eomecon/xylem.git   # 或 gitcode.com / gitee.com 上的同名路径
cd xylem
make stable-docker
```

`make stable-docker` 会自动创建 `.env`、构建 `xylem-gateway:stable` 镜像并启动容器。
网关监听 `:10178`，SurrealDB 监听 `:20202`。详见 [SurrealDB 启动指南](docs/guide/surrealdb.md)。
只想写代码调试、不想动正式数据时，用 `make dev`（本地二进制，`:10179`，数据在 `~/.xylem-verify`）。

**（可选）SurrealDB 集成**

请求日志的结构化查询、实时订阅、14 天历史保留需要 SurrealDB，**默认关闭**，
不开时行为与旧版完全一致。部署有 docker-compose 全栈与本地两种方式，步骤、配置字段、
认证与排错见 [SurrealDB 集成：启动指南](docs/guide/surrealdb.md)。

## 文档

按用途分三类，全部索引见 [docs/](docs/README.md)。

| 分类 | 文档 | 内容 |
|---|---|---|
| 使用 | [配置](docs/guide/configuration.md) | `~/.xylem/config.json` 字段、权限、迁移 |
| 使用 | [CLI](docs/guide/cli.md) | 子命令、参数优先级、写入位置 |
| 使用 | [排错](docs/guide/troubleshooting.md) | 常见问题与已知坑 |
| 使用 | [SurrealDB](docs/guide/surrealdb.md) | Docker Compose / 本地两种启动、配置字段、认证与排错 |
| 设计 | [架构](docs/design/architecture.md) | 数据流、分层职责、目录约定、生成物 |
| 设计 | [协议入口](docs/design/protocols.md) | 三套入口、请求转换、SSE、鉴权现状 |
| 设计 | [路由](docs/design/routing.md) | 寻址方式、优先级、兜底、停用开关 |
| 开发 | [开发](docs/dev/development.md) | 工具链、构建、加路由、代码规范 |
| 开发 | [发布](docs/dev/release.md) | 版本号、tag 流程、发布正文 |

## 安全边界

- 只有三个推理入口校验 key（`Authorization: Bearer` 或 `X-Api-Key`）
- `/api/*`、`/ui/`、`/v1/models`、`/install`、`/download/xylem` 目前不校验——**不要直接暴露公网**
- 统计追加到 `~/.xylem/stats.jsonl`（重启保留，超过 5000 行自动截断到最近 2000 行）

## 参与开发

仓库内置代理约定 [`AGENTS.md`](AGENTS.md)（Claude Code 经 `CLAUDE.md` 导入）：构建命令、分层规则、
验证清单与已知坑都在里面。实现语言是标准 Go，路由用 `net/http` 的 `ServeMux`，没有代码生成
工具链（`app/routes_gen.go` 由 `go run ./tools/genroutes` 从 `routes/routes.json` 生成）。

常用命令已收进根目录 `Makefile`：`make help` 看全部，`make build` 编译，`make check` 跑与 CI
同等的门禁，`make dev` 改动即重编，`make snapshot` 本地产出六平台发版包。

## 发布

打 `v*` tag 触发 Actions，交叉编译 darwin/linux/windows × amd64/arm64，产出 `xylem_<os>_<arch>.tar.gz`
与 `checksums.txt`。完整流程见 [docs/dev/release.md](docs/dev/release.md)，变更记录见 [CHANGELOG.md](CHANGELOG.md)。

## License

[MIT](LICENSE)
