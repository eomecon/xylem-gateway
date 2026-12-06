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

## 运行网关

```bash
unset GOROOT            # 若本机 gvm 设置了旧 GOROOT
xgo build .             # 生成 ai-gateway 与 xgo_autogen.go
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

- 网关配置：`config.json`（可用 `AI_GATEWAY_CONFIG` 指定），含厂商、模型、路由规则、平台 key
- Claude Code：`~/.claude/settings.json`（`ANTHROPIC_BASE_URL` + `ANTHROPIC_AUTH_TOKEN` + `modelOverrides`）
- Codex CLI：`~/.codex/config.toml`（`[model_providers.xylem]`，`wire_api = "responses"`）

改了 Codex 的 provider 后，如果 TUI 报 `model provider ... is no longer configured`，
说明常驻 app-server 缓存了旧配置：`pkill -f 'codex app-server'` 后重开。
