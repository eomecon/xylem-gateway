# Xylem Gateway

自托管的 AI 路由网关。**单个二进制 `xylem`** 同时承担网关与 Agent 接入 CLI：
用一个本地端点统一承接 Claude Code、Codex CLI 等 Agent 的请求，
再按策略路由到真实上游厂商；平台 key 与厂商 key 都留在网关上，客户端永远拿不到上游凭据。

- **三套协议入口**：OpenAI Chat Completions、Anthropic Messages、OpenAI Responses（供 Codex CLI）
- **三种寻址方式**：`auto` 智能选型、指定模型名、`provider:model` 锁定厂商
- **可观测**：请求统计页记录每次调用是否到达、命中了哪个模型、客户端类型与耗时
- **可运维**：Web 控制台管理厂商/模型/路由，厂商与模型均可单独启停
- **纯 XGo 实现**：yap Classfile + `.xgo` 分层，构建产物是单个静态二进制

默认监听 `:10178`。

## 架构

```
                    ┌─────────────────────────────┐
  Claude Code ──────▶  /v1/messages    (Anthropic) │
  Codex CLI   ──────▶  /v1/responses   (Responses) │──▶ 路由器 ──▶ 上游厂商 A
  Cursor/SDK  ──────▶  /v1/chat/completions (OpenAI)│             ├─▶ 上游厂商 B
                    │        Xylem Gateway         │             └─▶ ...
  Browser     ──────▶  /ui  /api/*                 │
                    └─────────────────────────────┘
```

| 层 | 目录 | 职责 |
|---|---|---|
| 接口层 | `app/` | yap 应用包：`main.yap` + 路由 `.yap`（全部由清单生成） |
| HTTP 适配 | `internal/httpapi` | 一路由一个 `net/http` handler |
| 协议转换 | `internal/protocol` | Anthropic / Responses ↔ 内部 Chat 结构 |
| 领域层 | `internal/core` | 厂商注册表、选型算法、上游客户端、统计、配置读写 |
| 分发层 | `internal/install` | 安装脚本与 CLI 二进制下载 |
| 控制台 | `internal/web` | 静态资源（`go:embed` 打包进二进制） |
| 命令 | `internal/cli` | 子命令实现（cobra）：setup / status / agents / TUI |
| 入口 | `app/commands.xgo` | cobra 子命令树 + `serve` 启动网关 |

## 快速开始

**1. 构建并运行网关**（需要 Go 1.27+ 与 [XGo](https://github.com/goplus/xgo) 1.8+）

```bash
unset GOROOT                     # 若本机 gvm 设置了旧 GOROOT
xgo build -o xylem ./app         # 产物同时是网关与 CLI
./xylem serve                    # 控制台 http://127.0.0.1:10178/ui/
./xylem serve --addr :8080       # 自定义监听地址
```

首次启动前准备配置（网关不会自动创建，缺少时启动报错）：

```bash
mkdir -p ~/.xylem && cp config.example.json ~/.xylem/config.json
chmod 600 ~/.xylem/config.json
```

**2. 安装 xylem**

```bash
curl -fsSL https://raw.githubusercontent.com/eomecon/xylem-gateway/main/install.sh | bash
```

安装到 `~/.local/bin/xylem`，支持 `XYLEM_VERSION=vX.Y.Z`、`XYLEM_INSTALL_DIR=...`。
内网环境也可以直接从正在运行的网关取包：`curl -fsSL http://127.0.0.1:10178/install | bash`。

**3. 接入 Agent**

```bash
xylem tui                              # 交互式：选 Agent → 选模型 → 写入配置
xylem setup --agent codex --model auto # 非交互写入（--dry-run 只预览）
xylem status                           # 网关状态 / 可用模型 / 各 Agent 当前配置
```

写入目标：Claude Code → `~/.claude/settings.json`；Codex CLI → `~/.codex/config.toml`。
两者都会先备份为 `*.bak-<时间戳>`。

## 对外接口

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/health` | 健康检查 |
| GET | `/v1/models` | 当前启用的模型清单 |
| POST | `/v1/chat/completions` | OpenAI 兼容入口 |
| POST | `/v1/messages` | Anthropic 兼容入口 |
| POST | `/v1/responses` | OpenAI Responses 入口（支持 tools / function call / SSE） |
| GET\|PUT | `/api/config` | 读取（key 掩码）/ 保存完整配置 |
| GET\|POST | `/api/providers` | 厂商列表 / 新增厂商 |
| DELETE | `/api/providers/:name` | 删除厂商 |
| POST | `/api/models` | 新增模型 |
| DELETE | `/api/models/:provider/:name` | 删除模型 |
| GET | `/api/stats` | 请求统计与最近留痕 |
| GET | `/install` | CLI 安装脚本 |
| GET | `/download/xylem` | CLI 二进制 |
| GET | `/ui/` | Web 控制台 |

鉴权（当前实现）：配置平台 key 后，三个推理入口 `/v1/chat/completions`、`/v1/messages`、
`/v1/responses` 需携带 `Authorization: Bearer <key>` 或 `X-Api-Key: <key>`。
`/health`、`/v1/models`、`/api/*`、`/ui/`、`/install`、`/download/xylem` 目前不校验 key——
网关默认只应监听本机或内网，**不要直接暴露到公网**。

## 路由规则

| 请求里的 `model` | 行为 |
|---|---|
| `auto` 或留空 | 按 `routing.preference` 选型（`quality` / `cost` / `balanced`），并在上下文窗口不足时跳过 |
| 具体模型名 | 跨厂商按优先级精确匹配 |
| `provider:model` | 锁定该厂商，不跨厂商兜底 |
| 未知模型名 | 视为 `auto`（便于 Agent 使用自定义别名，如 `xylem-v1`） |

- 首选厂商失败后按 `routing.fallback_chain` 依次兜底；配置了多账号时在厂商内轮转
- 厂商与模型都支持 `enabled: false` 停用，停用项不会出现在 `/v1/models`、也不会被选中
- 控制台「路由规则」页可切换 `priority` / `round_robin` 与选型偏好

## 配置

`~/.xylem/config.json`（目录 `0700`、文件 `0600`；`AI_GATEWAY_CONFIG` 可覆盖路径）：

```json
{
  "api_key": "sk-<平台 key，客户端→网关>",
  "providers": [
    {
      "name": "opencode",
      "api_type": "openai",
      "base_url": "https://opencode.ai/inference/go/v1",
      "api_key": "<厂商 key>",
      "timeout_ms": 120000,
      "models": [
        { "name": "deepseek-v4.1-flash", "display": "DeepSeek V4.1 Flash",
          "quality": 0.8, "cost": 0.02, "latency_ms": 900, "max_context": 128000 }
      ]
    }
  ],
  "routing": { "preference": "balanced", "preference_order": ["opencode"], "fallback_chain": ["opencode"] }
}
```

- `GET /api/config` 返回时对 `api_key` 打掩码；保存时若值仍是掩码则保留原值
- 旧版仓库根目录的 `config.json` 在首次加载时自动迁移到 `~/.xylem/`，旧文件保留

## CLI 参考

```
xylem serve [--addr :10178]              启动网关（默认 :10178）
xylem tui                                TUI：选 Agent → 选模型 → 预览并写入
xylem                                   打印帮助
xylem status                             网关状态、可用模型、各 Agent 当前配置
xylem agents                             支持的 Agent 与检测结果
xylem setup --agent claude,codex \
            --model auto|provider:model \
            [--gateway URL] [--key KEY] [--dry-run] [--yes]
xylem version
```

网关地址优先级：`--gateway` > `XYLEM_GATEWAY_URL` > `http://127.0.0.1:10178`；
平台 key 优先级：`--key` > `XYLEM_API_KEY` > `~/.xylem/config.json`。

## 开发

```bash
python3 scripts/gen_routes.py            # 由 routes/routes.json 生成 app/*.yap
python3 scripts/gen_routes.py --check    # 校验（CI 用）
go build ./... && go test ./...          # 编译与单测
go vet ./...
```

新增路由三步：

1. 在 `routes/routes.json` 加一条（`file` 是 yap 文件名，`handler` 是 handler 函数名，路径参数写 `params`）
2. 在 `internal/httpapi/handlers.xgo` 实现 `func(w http.ResponseWriter, r *http.Request)` 形态的 handler
3. `python3 scripts/gen_routes.py` 重新生成

约束：实现代码只写 `.xgo`（`.go` 仅限 `xgo_autogen.go` 与 `*_test.go`）；改完 `.xgo` 必须重跑
`xgo build <pkg>` 更新生成物。yap 只注册包目录下的 `.yap`，因此整个应用放在 `app/` 包。

## 发布

打 `v*` tag 触发 `.github/workflows/release.yml`，交叉编译 darwin/linux × amd64/arm64，
产出 `xylem_<os>_<arch>.tar.gz` 与 `checksums.txt` 并创建 Release（v0.2.0 起网关与 CLI 合并为一个二进制，不再单独发布 `ai-gateway`）。

```bash
# 1) 整理 CHANGELOG.md 的 [Unreleased]
git commit -am "chore(release): vX.Y.Z"
git tag -a vX.Y.Z -m "vX.Y.Z: <一句话主题>"
git push origin main && git push origin vX.Y.Z
# 2) 等 Actions 完成，再补发布正文
gh release edit vX.Y.Z --notes-file notes.md
```

版本号遵循 SemVer（修复 → PATCH，新增能力 → MINOR，不兼容改动 → MAJOR）。
发布正文使用六段式（亮点 / 新增 / 修复 / 破坏性变更 / 升级 / 校验），
模板见 `.github/RELEASE_NOTES_TEMPLATE.md`，自动分类规则见 `.github/release.yml`。

## 用 AI 代理开发

仓库内置代理约定 [`AGENTS.md`](AGENTS.md)（Claude Code 通过 `CLAUDE.md` 导入）：构建命令、
分层规则、路由添加方式、验证清单与已知坑都在里面。写代码前先装 XGo 官方实践技能：

```
https://github.com/eomecon/xgo-dev
```

```bash
npx skills add eomecon/xgo-dev -g -a claude-code   # 或 -a cursor
```

## 已知约束

- **XGo 工具链**：本机若装有 gvm，需 `unset GOROOT`；`xgo build ./app` 必须带 `-o xylem`（`app` 是目录名）
- **Codex app-server 缓存**：改完 `~/.codex/config.toml` 若 TUI 报 `model provider ... is no longer configured`，
  执行 `pkill -f 'codex app-server'` 后重开
- **Claude Code 模型名**：`ANTHROPIC_MODEL` 必须是它认识的 ID（用 `claude-sonnet-4-6`），
  实际别名放 `modelOverrides`；网关对未知模型名按 `auto` 处理
- **Release CDN**：新建 Release 后 1–2 分钟内 `releases/latest/download/...` 可能仍返回上一版
- **统计非持久化**：计数与最近 200 条留痕保存在内存，网关重启清零
- **管理面未鉴权**：`/api/*` 与 `/ui/` 无鉴权，改动配置前请确认访问范围
