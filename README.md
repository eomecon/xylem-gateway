# Xylem Gateway

本地 AI 路由网关：对外提供 OpenAI（`/v1/chat/completions`）、Anthropic（`/v1/messages`）、OpenAI Responses（`/v1/responses`）三套入口，按「智能选型 / 指定模型 / 指定厂商」路由到真实上游，并带一个 Linear 风格的 Web 控制台。

## 安装 CLI

```bash
curl -fsSL https://raw.githubusercontent.com/eomecon/xylem-gateway/main/install.sh | bash
```

装到 `~/.local/bin/xylem`，支持 `XYLEM_VERSION=v0.1.0`、`XYLEM_INSTALL_DIR=...` 覆盖。
也可以直接从正在运行的网关分发：`curl -fsSL http://127.0.0.1:10178/install | bash`。

安装完成后：

```bash
xylem            # 交互式：选择 Agent（Claude Code / Codex CLI）与模型，写入配置
xylem status     # 网关状态 / 可用模型 / 各 Agent 当前配置
xylem setup --agent codex --model auto        # 非交互写入（--dry-run 预览）
```


## 代码分层（纯血 XGo）

```
app/                  yap 应用包：main.yap + 15 个路由 .yap（全部由 routes/routes.json 生成，勿手改）
                      构建：xgo build -o ai-gateway ./app
internal/httpapi/     HTTP 适配层：每个路由一个 net/http handler
internal/protocol/    协议层：Anthropic / OpenAI Responses ↔ 内部 Chat 转换
internal/core/        领域层：厂商注册表、路由选择、上游客户端、统计、配置读写
internal/install/     分发层：安装脚本与 CLI 二进制下载
cmd/xylem/            CLI（bubbletea TUI，纯 .xgo）
```

- 实现代码全部是 `.xgo`；仅保留 `xgo_autogen.go`（编译器生成，勿手改）与 `*_test.go`
- 改完 `.xgo` 需跑一次 `xgo build <pkg>` 重新生成对应的 `xgo_autogen.go`
- 路由统一管理：只改 `routes/routes.json`，再执行 `python3 scripts/gen_routes.py`
  （yap 只注册「包目录下」的 .yap，不支持子目录/软链；因此整个应用放进 app/ 包，
   根目录保持干净，`scripts/gen_routes.py --check` 由 CI 校验一致性）

## 运行网关

```bash
unset GOROOT            # 若本机 gvm 设置了旧 GOROOT
xgo build -o ai-gateway ./app   # 生成 ai-gateway（yap 应用在 app/ 包）
./ai-gateway            # 默认监听 :10178，控制台 /ui
```

构建 CLI 二进制（发布用）：

```bash
go build -o xylem ./cmd/xylem
```

## 发布

打 `v*` tag 即触发 `.github/workflows/release.yml`：交叉编译 darwin/linux × amd64/arm64，
打包 `xylem_<os>_<arch>.tar.gz` + `checksums.txt` 并创建 GitHub Release。

```bash
git tag -a v0.1.1 -m "..." && git push origin v0.1.1
```

## 配置

- 网关配置：`~/.xylem/config.json`（0600；可用 `AI_GATEWAY_CONFIG` 覆盖），含厂商、模型、路由规则、平台 key
  - 旧版仓库根目录的 `config.json` 会在首次启动时自动迁移，旧文件保留可自行删除
- Claude Code：`~/.claude/settings.json`（`ANTHROPIC_BASE_URL` + `ANTHROPIC_AUTH_TOKEN` + `modelOverrides`）
- Codex CLI：`~/.codex/config.toml`（`[model_providers.xylem]`，`wire_api = "responses"`）

改了 Codex 的 provider 后，如果 TUI 报 `model provider ... is no longer configured`，
说明常驻 app-server 缓存了旧配置：`pkill -f 'codex app-server'` 后重开。
