# CLI

单二进制 `xylem`：无参数打印帮助，子命令负责网关与 Agent 配置。

```
xylem serve [--addr :10178]              启动网关（默认 :10178）
xylem tui                                交互式：选 Agent → 选模型 → 预览并写入
xylem status                             网关状态、可用模型、各 Agent 当前配置
xylem agents                             支持的 Agent 与安装检测结果
xylem setup --agent claude,codex \
            --model auto|provider:model \
            [--gateway URL] [--key KEY] [--dry-run] [--yes]
xylem lang [zh|en]                       查看 / 设置界面语言
xylem version [--check|--no-check]       打印版本；终端下检测到新版本会提示按 Enter 更新
xylem upgrade                            直接更新到最新版本（不提示）
```

## setup

| 参数 | 说明 |
|---|---|
| `--agent` | `claude`、`codex`、`opencode`、`omp`，可逗号分隔同时处理 |
| `--model` | `auto`、模型名或 `provider:model` |
| `--gateway` | 网关地址，默认 `http://127.0.0.1:10178` |
| `--key` | 平台 key；缺省读环境变量或配置文件 |
| `--dry-run` | 只打印将要写入的内容 |
| `--yes` | 不询问确认 |

写入位置：

| Agent | 文件 | 写入内容 |
|---|---|---|
| Claude Code | `~/.claude/settings.json` | `ANTHROPIC_BASE_URL`、`ANTHROPIC_MODEL`、`modelOverrides`、`CLAUDE_CODE_MAX_CONTEXT_TOKENS` |
| Codex CLI | `~/.codex/config.toml` | `model_provider`、`model`、`[model_providers.xylem]` |
| OpenCode | `~/.config/opencode/opencode.json(c)` | `model = xylem/<模型>`、`providers.xylem`（package / baseURL / models） |
| omp | `~/.omp/agent/models.yml` + `config.yml` | `providers.xylem`（api / baseUrl / models）、`modelRoles.default = xylem/<模型>` |
| Hermes Agent | `~/.hermes/config.yaml` + `.env` | `providers.xylem`（api / key_env / `extra_headers.User-Agent: hermes-agent`）、`model.provider=xylem`、`base_url`、`default`（key 写 `.env`） |

两者写入前都会备份为 `*.bak-<时间戳>`。写入 Codex 配置后，若检测到 app-server 早于配置修改时间，
会先 SIGTERM 让其重启（否则 TUI 读到的是旧 provider 列表）。

## Agent 安装与更新

`xylem agents` 会同时比较本机版本与上游最新版本（Claude Code / Codex 查 npm registry，
OpenCode / omp 查 GitHub Releases）：

```
claude   Claude Code  ✓ 2.1.337
opencode OpenCode     ↑ 可更新 → 2.4.5
```

- TUI 中在 Agent 列表按 `Enter`：未安装或可更新时先执行安装脚本，完成后自动回到列表并继续选模型
- 无提示安装：`xylem agents --install opencode`；加 `--dry-run` 只打印将执行的命令

| Agent | Linux / macOS / WSL | Windows |
|---|---|---|
| Claude Code | `curl -fsSL https://claude.ai/install.sh \| bash` | `irm https://claude.ai/install.ps1 \| iex` |
| Codex CLI | `curl -fsSL https://chatgpt.com/codex/install.sh \| sh` | `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 \| iex"` |
| OpenCode | `curl -fsSL https://opencode.ai/v2/install \| bash` | 桌面版：`https://opencode.ai/docs/#desktop` |
| omp | `curl -fsSL https://omp.sh/install \| sh` | `irm https://omp.sh/install.ps1 \| iex` |
| Hermes Agent | `curl -fsSL https://hermes-agent.nousresearch.com/install.sh \| bash` | `iex (irm https://hermes-agent.nousresearch.com/install.ps1)` |

## 更新

```bash
xylem version              # 终端里发现新版本：按 Enter 更新，其他输入跳过
xylem version --check      # 非交互环境强制检查（只提示，不更新）
xylem version --no-check   # 跳过检查
xylem upgrade              # 直接升级，适合脚本
```

- 只在 stdin 与 stdout 都是终端时提示；管道/CI 不会触发更新
- 升级方式：下载对应平台 `xylem_<os>_<arch>.tar.gz`，解包后覆盖当前可执行文件，旧版本保留为 `xylem.bak-<时间戳>`
- `XYLEM_NO_UPDATE_CHECK=1` 可完全关闭检查

## 语言

```bash
xylem lang          # 显示当前语言与来源
xylem lang en       # 写入 ~/.xylem/config.json
xylem --lang en status   # 只对本次命令生效
```

优先级：`--lang` > `XYLEM_LANG` > `config.language` > 系统语言。

## 参数优先级

网关地址：`--gateway` > `XYLEM_GATEWAY_URL` > `http://127.0.0.1:10178`

平台 key：`--key` > `XYLEM_API_KEY` > `~/.xylem/config.json` 的 `api_key`
