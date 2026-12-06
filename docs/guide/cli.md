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
xylem version                            打印版本（由 tag 注入）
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

两者写入前都会备份为 `*.bak-<时间戳>`。写入 Codex 配置后，若检测到 app-server 早于配置修改时间，
会先 SIGTERM 让其重启（否则 TUI 读到的是旧 provider 列表）。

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
