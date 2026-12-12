<p align="right">
   <strong>简体中文</strong> | <a href="docs/en/README.md">English</a>
</p>

# Xylem

单二进制 AI 网关。把多家厂商收进一个本地端点，协议自动互转，厂商 key 不出本机。

![控制台](docs/assets/console.png)

[![ci](https://github.com/eomecon/xylem/actions/workflows/ci.yml/badge.svg)](https://github.com/eomecon/xylem/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/eomecon/xylem)](https://github.com/eomecon/xylem/releases/latest)
[![go](https://img.shields.io/badge/go-1.27%2B-blue)](go.mod)
[![license](https://img.shields.io/github/license/eomecon/xylem)](LICENSE)

`安装` · `5 分钟接入` · `支持矩阵` · `和同类比` · `文档` · `排错`

## 它解决什么

Claude Code 只认 Anthropic、Codex 只认 Responses、别的工具只认 OpenAI Chat……
每接一家厂商就要改一次客户端配置，key 散落在各个工具里。

Xylem 让客户端只认 `http://127.0.0.1:10178`，剩下的它来转。

## 能做什么

- [x] **3 套协议互转** —— OpenAI Chat / Anthropic Messages / OpenAI Responses，请求与流式响应都转
- [x] **5 个 Agent 一键接入** —— `xylem tui` 选完按 Enter，配置写进各自文件并自动备份
- [x] **失败自动降级** —— 厂商冷却后改走备用模型，响应带 `x_fallback` 标记
- [x] **模型表自动同步** —— 从 models.dev 拉取，新增模型不用改代码、不用重打包
- [x] **零依赖单文件** —— `xylem` 一个二进制，网关 + CLI + 控制台静态资源都在里面

## 快速开始（5 分钟）

### 1. 安装

```bash
# macOS / Linux（默认装到 /usr/local/bin，不可写时退回 ~/.local/bin）
curl -fsSL https://eomecon.com/xylem/install.sh | sh
```

```powershell
# Windows（PowerShell，10 1803+ 自带的 tar.exe 解包）
irm https://eomecon.com/xylem/install.ps1 | iex
```

> 支持 `--repo gitee` / `--repo gitcode` 选源（不指定按地区自动选），`XYLEM_VERSION=v2.8.0` 固定版本。

### 2. 准备配置并启动

创建最小配置（只填一个厂商即可）：

```bash
mkdir -p ~/.xylem
cat > ~/.xylem/config.json << 'EOF'
{
  "providers": {
    "openai": {
      "base_url": "https://api.openai.com/v1",
      "api_key": "sk-..."
    }
  }
}
EOF
chmod 600 ~/.xylem/config.json
```

启动网关：

```bash
xylem serve
```

> 网关运行在 `http://127.0.0.1:10178`，控制台 `http://127.0.0.1:10178/ui/`。

### 3. 接入 Agent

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

## 支持矩阵

| Agent | 入口协议 | 写入文件 |
|---|---|---|
| Claude Code | Anthropic Messages | `~/.claude/settings.json` |
| Codex CLI | OpenAI Responses | `~/.codex/config.toml` |
| OpenCode | OpenAI Chat | `~/.config/opencode/config.json` |
| omp | OpenAI Chat | `~/.omp/config.json` |
| Hermes Agent | OpenAI Chat | `~/.hermes/config.json` |

## 和同类比

| 特性 | Xylem | LiteLLM | one-api |
|---|---|---|---|
| 单二进制 | ✓ | ✗（Python） | ✗（Go 但需编译） |
| 本地部署 | ✓ | ✓ | ✓ |
| key 不出本机 | ✓ | ✗ | ✗ |
| Agent 配置写入 | ✓ | ✗ | ✗ |
| 失败自动降级 | ✓ | ✓ | ✗ |
| 模型表自动同步 | ✓ | ✗ | ✗ |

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

MIT License - see [LICENSE](LICENSE) for details.
