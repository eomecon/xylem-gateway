# 架构

## 数据流

```
                    ┌─────────────────────────────┐
  Claude Code ──────▶  /v1/messages    (Anthropic) │
  Codex CLI   ──────▶  /v1/responses   (Responses) │──▶ 路由器 ──▶ 上游厂商 A
  Cursor/SDK  ──────▶  /v1/chat/completions (OpenAI)│             ├─▶ 上游厂商 B
                    │        Xylem Gateway         │             └─▶ ...
  Browser     ──────▶  /ui  /api/*                 │
                    └─────────────────────────────┘
```

一次推理请求经过三段：

1. **入口适配**（`app/` + `internal/httpapi`）：按路径选一个 handler，解析请求、校验 key；
2. **协议转换**（`internal/protocol`）：Anthropic / Responses 请求统一转成内部 Chat 结构，响应再转回对应协议；
3. **路由与上游**（`internal/core`）：选型 → 取厂商凭据 → 调上游 → 记录统计。

## 分层

| 层 | 目录 | 职责 |
|---|---|---|
| 入口 | `app/` | `main` + `commands.go` 子命令树 + `routes_gen.go`（由清单生成，`serve.go` 挂到 `ServeMux`） |
| HTTP 适配 | `internal/httpapi` | 一路一个 `net/http` handler，只做解析与响应 |
| 协议转换 | `internal/protocol` | Anthropic / Responses ↔ 内部 Chat 结构 |
| 领域层 | `internal/core` | 厂商注册表、选型算法、上游客户端、统计、配置读写 |
| 分发层 | `internal/install` | 安装脚本与二进制下载 |
| 控制台 | `internal/web` | 静态资源（`go:embed` 打进二进制） |
| 命令 | `internal/cli` | 子命令实现（cobra）：`serve` / `tui` / `setup` / `status` / `agents` |

依赖方向单向：`app → internal/cli`、`httpapi → protocol / core / install / web`，禁止反向引用。

## 目录约定

```
app/                  入口包：main / commands.go / serve.go（路由表生成到 routes_gen.go，勿手改）
routes/routes.json    路由唯一清单
tools/genroutes/      路由生成器（Go 标准库，--check 供 CI）
internal/             各层实现（标准 Go）
public/               控制台源码 → 内嵌到 internal/web
```

路由用标准库 `http.ServeMux`（Go 1.22 的 `METHOD /path/{param}` 模式），路径参数由
`r.PathValue` 读出，不需要第三方 web 框架。

## 生成物

以下文件由工具生成，可以提交但不要手改：

| 文件 | 生成者 | 触发时机 |
|---|---|---|
| `app/routes_gen.go` | `go run ./tools/genroutes` | 修改 `routes/routes.json` |

CI 用 `genroutes --check` 校验生成物与清单一致；除了这一个文件，仓库里没有其它生成代码。
