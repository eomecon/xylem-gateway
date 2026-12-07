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
| 入口 | `app/` | yap 应用包：路由 `.yap`（全部由清单生成）+ `commands.xgo` 子命令树 |
| HTTP 适配 | `internal/httpapi` | 一路一个 `net/http` handler，只做解析与响应 |
| 协议转换 | `internal/protocol` | Anthropic / Responses ↔ 内部 Chat 结构 |
| 领域层 | `internal/core` | 厂商注册表、选型算法、上游客户端、统计、配置读写 |
| 分发层 | `internal/install` | 安装脚本与二进制下载 |
| 控制台 | `internal/web` | 静态资源（`go:embed` 打进二进制） |
| 命令 | `internal/cli` | 子命令实现（cobra）：`serve` / `tui` / `setup` / `status` / `agents` |

依赖方向单向：`app → internal/cli`、`httpapi → protocol / core / install / web`，禁止反向引用。

## 目录约定

```
app/                  yap 应用包（.yap 全部生成，勿手改）
routes/routes.json    路由唯一清单
tools/genroutes/      路由生成器（Go 标准库，--check 供 CI）
internal/             各层实现（.xgo）
public/               控制台源码 → 内嵌到 internal/web
```

yap 只注册**包目录下**的 `.yap`，子目录与软链都不生效，因此整个应用放在 `app/` 包，根目录保持干净。

## 生成物

以下文件由工具生成，可以提交但不要手改：

| 文件 | 生成者 | 触发时机 |
|---|---|---|
| `*/xgo_autogen.go` | `xgo build <pkg>` | 修改了该包的 `.xgo` / `.yap` |
| `app/*.yap` | `go run ./tools/genroutes` | 修改 `routes/routes.json` |
| `app/serve_gen.xgo` | 同上 | 同上 |

CI 校验生成物存在与路由清单一致；「改 `.xgo` 后重新生成」需要本地装有 XGo（见[开发](../dev/development.md)）。
