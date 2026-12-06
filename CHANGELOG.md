# Changelog

<p align="right">
  <img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%9C%93-2f81f7?style=flat-square">
  <a href="docs/en/CHANGELOG.md"><img alt="English" src="https://img.shields.io/badge/English-%E2%86%92-6e7781?style=flat-square"></a>
</p>

本文件记录对外可见的变更。格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [SemVer](https://semver.org/lang/zh-CN/)。

## [0.6.0] - 2026-12-06

### 新增
- 智能选型新增 `routing.preference: "intent"`：规则引擎按「是否带工具 / 代码关键词 / 长文本」把请求分成
  chat / code / reasoning / long（不到 1ms），再按意图划质量带、带内挑最便宜的（做法同 Azure Model Router
  与 OpenRouter cost tier）。带外模型不剔除，只排到带内之后
- 实时健康度：进程内按 `厂商/模型` 统计请求数、错误率、延迟估计，错误率 > 15% 的模型在同厂商内排到健康模型
  之后（至少 5 个样本才生效，从不剔除候选）。延迟不参与健康判定，只用于质量带内部排序
- `/api/stats` 增加 `by_intent` 与 `health`；请求记录带 `intent` 字段，控制台新增「按意图分布」「模型健康度」两块
- 统计页新增「缓存命中」卡片，`/api/stats` 与 `stats.jsonl` 记录每条请求的 `cached_in`；
  Anthropic / Responses 入口的响应也会回传 `cache_read_input_tokens` / `input_tokens_details.cached_tokens`
- 上下文守卫：`routing.context_guard_percent`（控制台「路由规则」页可配）在估算 prompt 达到模型窗口的该比例时
  返回 400 `context_length_exceeded`，交给 Agent 自己的 auto-compact 压缩历史，避免上游截断或中途报错。
  三个入口都按各自协议封装错误：OpenAI / Responses 用 `code`，Anthropic 用 `invalid_request_error`
- `xylem setup --agent hermes` 现在写入 `providers.xylem.session_affinity_header`，让 Hermes 用自己更精确的
  会话 id（此前只能由网关按首条 user 消息推导）
- `xylem setup` 把网关的真实窗口写进每个 Agent：Claude `CLAUDE_CODE_MAX_CONTEXT_TOKENS`、
  Codex `model_context_window` + `model_auto_compact_token_limit`、OpenCode `limit.context`、
  omp `contextWindow`；压缩阈值统一取窗口的 80%，让 Agent 在网关守卫之前自己压缩
- `/v1/models` 增加 OpenAI 风格字段 `id` / `object` / `context_window` / `max_input_tokens` / `max_output_tokens`，
  模型新增 `max_output_tokens` 配置项，Agent 读模型目录即可得到真实窗口与 prompt 预算
- `/v1/models` 首位固定下发 `xylem-v1`（auto 别名），窗口取启用模型里的最小值；可用
  `routing.auto_context_window` 覆盖。此前别名不在列表里，Agent 查不到窗口就落 256K 兜底
- `max_tokens` 超过被路由模型上限时夹到上限，并通过响应头 `X-Xylem-Max-Tokens-Clamped`
  说明原值与实际值（做法与 LiteLLM 一致，但夹取不再静默）

### 修复
- 长会话被误判为超出上下文：路由估算按字符数直接对比模型的 token 上限（128k 模型在约 13 万字符时就 400
  `requested model is not available`）。改为按约 4 字符/token 估算，并在过滤后为空时退化为不限制上下文重试
- 上游前缀缓存长期冷启动：网关给没有自带 session 头的客户端（Hermes / Codex / curl / SDK）每次请求随机生成
  `x-opencode-session`，而上游按该头固定后端并复用 prompt 缓存，随机值等于每次都从冷缓存开始。改为按会话
  （客户端 + 首条 user 消息）派生出稳定 key，agent 自带的 session 头仍然优先
- 网关不再给未设置 `max_tokens` 的请求补默认值。此前统一补 4096，把 Hermes 的上下文压缩摘要
  截断成 `finish_reason=length`，摘要不完整导致压缩中止、会话被重置。
  LiteLLM / OpenRouter / one-api 都是原样透传
- 上下文守卫改按 **输入预算**（窗口 − `max_output_tokens`）判断，此前按总窗口判断，
  prompt + 回复可能一起超出真实上限；`context_length_exceeded` 的报错数字改为实际越过的阈值，
  此前出现「800001 tokens > 934464 maximum」这种读起来并未超限的信息
- `xylem setup` 取窗口时改用 Agent 实际配置的模型（新增 `WindowFor`），此前取所有模型的最大值；
  各家 Agent 的压缩阈值改为输入预算的 80%，Claude 额外写入 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`
- 会话头透传补上 Codex 的 `Session-Id`：三家 Agent 的原生会话头（`X-Opencode-Session`、
  `X-Claude-Code-Session-Id`、`Session-Id`）都会转成上游需要的 `x-opencode-session`，
  不再退化成随机值


## [0.5.0] - 2026-12-06

### 新增
- Agent 安装状态与一键安装：TUI 列表显示 `✗ 未安装` / `↑ vX.Y.Z 可更新`，按 Enter 执行官方安装脚本，
  完成后自动回到列表继续选模型；`xylem agents` 输出同样状态，`xylem agents --install <id> [--dry-run]` 供脚本调用
- 接入 Hermes Agent：`xylem setup --agent hermes` 通过 `hermes config set` 注册 `providers.xylem`
  （含 `extra_headers.User-Agent: hermes-agent`），key 存 `$HERMES_HOME/.env`
- Windows 支持：发布 `xylem_windows_amd64/arm64.tar.gz`，新增 `scripts/install.ps1`
  （装到 `%LOCALAPPDATA%\xylem\bin` 并写入用户 PATH）；CI 增加 Windows 交叉编译检查
- `xylem version` 检测到新版本时提示：终端下按 Enter 直接更新（旧版本保留为 `.bak-时间戳`）；
  新增 `xylem upgrade`、`--check` / `--no-check` / `XYLEM_NO_UPDATE_CHECK`
- 控制台新增厂商抽屉：「获取密钥 ↗」链接随预设切换（OpenAI / Anthropic / OpenCode），自定义时不显示

### 变更
- TUI 升级到 Bubble Tea v2（`charm.land/bubbletea/v2` v2.2.0）与 Lip Gloss v2（`charm.land/lipgloss/v2` v2.1.1）：
  `View()` 返回 `tea.View`、按键改用 `tea.KeyPressMsg`
- 客户端识别新增 Hermes Agent / OpenCode / omp（此前落到 UA 首词或 OpenAI SDK）
- 自更新在 Windows 上改为「移走旧二进制再写入」，结束 codex app-server 改用 `taskkill`

### 修复
- Hermes Agent 请求在统计里显示为 `OpenAI SDK`：改为注册带 UA 覆盖的 `providers.xylem` 命名 provider

## [0.4.0] - 2026-12-06

### 新增
- `xylem setup --agent opencode`：写入 OpenCode v2 的 `opencode.json(c)`（`providers.xylem` + `model`），TUI 同步支持
- `xylem setup --agent omp`：写入 omp 的 `models.yml`（`providers.xylem`）与 `config.yml`（`modelRoles.default`）
- `/v1/chat/completions` 支持 `stream: true`：非流式调用上游后包装为 OpenAI SSE（含工具调用与 `[DONE]`），opencode 可直接接入
- `message.content` 支持分块数组（`[{"type":"text","text":...}]`），omp 等客户端可直接接入

## [0.3.0] - 2026-12-06

### 新增
- 中英双语：CLI 提示、控制台页面与网关日志支持 `zh` / `en`，默认跟随系统语言
- `xylem lang [zh|en]` 与全局 `--lang` 覆盖；选择写入 `~/.xylem/config.json` 的 `language`
- 控制台语言切换移到侧栏左下，前端默认中文并关闭浏览器自动翻译提示
- 新增模型时可直接从厂商 `/models` 下拉选择（`GET /api/providers/:name/models`），取不到时仍可手动输入
- 请求统计持久化到 `~/.xylem/stats.jsonl`：重启不清零，超过 5000 行自动截断到最近 2000 行

### 变更
- 配置文件写盘统一两空格缩进，方便手改与 diff
- 「保存配置」按钮只在路由页出现，改动后显示未保存标记
- README / CHANGELOG 双语，文档按用途拆到 docs/{guide,design,dev,en}
- 源码注释统一英文；清理未引用的脚本、函数与文案键

## [0.2.0] - 2026-12-06

### 破坏性变更
- **网关与 CLI 合并为单二进制 `xylem`**：不再产出 `ai-gateway`
  - 启动网关：`xylem serve [--addr :10178]`
  - 交互界面：`xylem tui`；`xylem` 无参数时打印帮助
  - Release 制品只剩 `xylem_<os>_<arch>.tar.gz`
- **Go module 路径**改为 `github.com/eomecon/xylem-gateway`

### 新增
- 控制台静态资源用 `go:embed` 打包进二进制，`/ui/` 不再依赖运行目录
- 配置文件迁移到 `~/.xylem/config.json`（目录 0700 / 文件 0600，首次加载自动迁移旧 `config.json`）
- 请求统计页展示客户端类型（Claude Code / Codex CLI / curl…）、入口协议、命中模型与耗时
- CLI 子命令改由 cobra 组织（`serve` / `tui` / `setup` / `status` / `agents` / `version`）

### 变更
- 代码分层：`internal/{core,protocol,httpapi,install,web,cli}`，实现代码全部为 `.xgo`
- yap 应用统一到 `app/` 包，根目录不再有 `.yap` 与手写 `.go`
- 路由统一由 `routes/routes.json` 生成（`scripts/gen_routes.py`，CI 校验一致性）
- 新增 `AGENTS.md` / `CLAUDE.md` 与 CI 工作流；README 重写

## [0.1.2] - 2026-12-06

### Fixed
- `xylem version` 恒为 0.1.0：改为构建时用 `-ldflags "-X main.cliVersion=${tag}"` 注入

## [0.1.1] - 2026-12-06

### Added
- Release 同时发布网关二进制 `ai-gateway`（darwin/linux × amd64/arm64）
- README：安装、运行、发布与配置说明

## [0.1.0] - 2026-12-06

### Added
- `xylem` CLI（bubbletea TUI）：选择 Agent（Claude Code / Codex CLI）与模型并写入配置
- `POST /v1/responses`：OpenAI Responses ↔ Chat 桥接，支持 tools / function call 与 SSE 事件
- GitHub Releases 制品（4 平台 CLI）+ `curl -fsSL .../install.sh | bash` 一键安装
