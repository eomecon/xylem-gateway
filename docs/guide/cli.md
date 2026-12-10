# CLI

单二进制 `xylem`：无参数打印帮助，子命令负责网关与 Agent 配置。

```
xylem serve [--addr :10178]              启动网关（默认 :10178）
xylem login [--gateway URL]              设备码登录：浏览器确认后 token 存到 ~/.xylem/credentials.json
xylem agent init [--gateway URL] [--model M] [--force] [--timeout 5m] [--no-browser]
                                         superagent 装机：设备码登录后写 ~/.xylem/agent.yaml（只含网关地址 + 令牌）
xylem tui [--gateway URL]                交互式：选 Agent → 选模型 → 预览并写入（无 token 时自动登录）
xylem status                             网关状态、可用模型、各 Agent 当前配置
xylem agents                             支持的 Agent 与安装检测结果
xylem setup --agent claude,codex \
            --model auto|provider:model \
            [--gateway URL] [--token TOKEN] [--dry-run] [--yes]
xylem lang [zh|en]                       查看 / 设置界面语言
xylem version [--check|--no-check]       打印版本；终端下检测到新版本会提示按 Enter 更新
xylem upgrade                            直接更新到最新版本（不提示）
```

## login

设备码登录（OAuth device flow 形态）：客户端申请设备码，浏览器打开确认页点「允许」，
网关签发一台设备一个 token，存到 `~/.xylem/credentials.json`（权限 600）。

```bash
xylem login                       # 默认连 http://127.0.0.1:10178，自动打开浏览器
xylem login --gateway http://192.168.1.10:10178
```

终端会打印确认地址和设备码；无人值守机器上没有浏览器时，手动打开打印出的 URL 即可。
token 90 天有效，网关重启不失效（存 SurrealDB），可在控制台撤销。

**不需要任何人手填密钥**：本机进程（127.0.0.1）直接信任；远程或容器场景跑一次
`xylem login`，之后所有命令自动带上 token。

## agent init

superagent 的装机命令（`xylem agent`，单数；复数 `xylem agents` 管的是第三方编码 agent
的检测与安装，两者不是一回事）。

```bash
xylem agent init                                  # 默认连 http://127.0.0.1:10178
xylem agent init --gateway http://192.168.1.10:10178 --model xylem-auto-1.1
```

流程：申请设备码 → 打印验证 URL 与用户码 → 轮询取 token → 写 `~/.xylem/agent.yaml`（权限 0600）。

| 参数 | 说明 |
|---|---|
| `--gateway` | 网关地址，默认 `http://127.0.0.1:10178` |
| `--model` | 默认模型；留空则交给网关智能选型 |
| `--force` | 覆盖已存在的 `agent.yaml`（默认拒绝覆盖，且在申请设备码之前就拒绝） |
| `--timeout` | 等待授权的最长时间，默认 `5m`，且不超过设备码有效期（10 分钟） |
| `--no-browser` | 不自动打开浏览器 |

写出的文件只有四个字段：

```yaml
gateway: http://127.0.0.1:10178
token: <网关签发的设备 token>
model: xylem-auto-1.1
created_at: 2026-12-10T00:10:30Z
```

**硬约束**：`agent.yaml` 里出现厂商密钥字段（`api_key` / `secret` / `sk-` 前缀的值，含嵌套与列表）
时，加载直接报错退出——agent 只持 gateway token，不持厂商密钥。

## tui

| 参数 | 说明 |
|---|---|
| `--gateway` | 网关地址，默认 `http://127.0.0.1:10178` |

默认连本地网关。如果本地没启动（连接失败），TUI 会弹输入框让你填远程地址，
例如 `http://192.168.1.10:10178`。也可以直接 `xylem tui --gateway http://host:10178`。

## setup

| 参数 | 说明 |
|---|---|
| `--agent` | `claude`、`codex`、`opencode`、`omp`，可逗号分隔同时处理 |
| `--model` | `auto`、模型名或 `provider:model` |
| `--gateway` | 网关地址，默认 `http://127.0.0.1:10178` |
| `--token` | 设备 token；缺省读 `XYLEM_TOKEN` / `XYLEM_API_KEY` / `~/.xylem/credentials.json`，都没有时自动走设备登录 |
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

## models

窗口、输出上限与图像能力不在这里维护，而是从 [models.dev](https://models.dev/api.json) 同步：
上游按厂商/中转站分别列了同一模型的限制，同步时每个模型取一条权威值——有厂商自己的条目就用厂商的，
否则取多数中转站一致的值（单个异常值不会带偏）。仓库里不再存这张表：

```
xylem models                    # 列出本地表（空则自动拉一次）
xylem models sync               # 从 models.dev 拉取 → ~/.xylem/models.json
xylem models sync --from URL    # 指定其他来源（自建分发 / 固定快照）
```

- 新增模型是上游数据变化：`xylem models sync` 一次即可，无需改代码或重新打包
- 查找顺序：精确名优先；带厂商前缀的名字（`coding-zhipu/glm-5.3`）按最后一段匹配，网关里怎么标都能命中
- 只取众多个模型的家族名（厂商前缀、`:free`/`@eu` 之类的尾巴会被剥掉），单家中转站独有的别名不收，避免表里塞满噪声
- 上游带 `name` 时会写进 `display`：`setup` / 网关目录为空时自动补进配置，不用手写人类可读名
- `setup` 取窗口值时：网关目录中该模型的值 > 本地表；本地表只补充未知的模型
- 没网又没同步过：不写窗口参数（不乱猜），联网后 `xylem models sync` 即可补齐
- `--model auto` 一律不写窗口（Claude Code 会移除 `CLAUDE_CODE_MAX_CONTEXT_TOKENS`，omp 不写 `contextWindow`），
  交给网关按请求决定，避免选了别的模型后还带着旧窗口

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

设备 token：`--token` > `XYLEM_TOKEN` > `XYLEM_API_KEY` > `~/.xylem/credentials.json`

本机（`127.0.0.1`）访问网关不需要 token；`XYLEM_AUTH_REQUIRE_LOCAL=1` 可强制本机也校验。
