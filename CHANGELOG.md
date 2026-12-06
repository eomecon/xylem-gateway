# Changelog

<p align="right">
  <img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%9C%93-2f81f7?style=flat-square">
  <a href="docs/en/CHANGELOG.md"><img alt="English" src="https://img.shields.io/badge/English-%E2%86%92-6e7781?style=flat-square"></a>
</p>

本文件记录对外可见的变更。格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [SemVer](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### 新增
- 控制台新增厂商抽屉：「获取密钥 ↗」链接随预设切换（OpenAI / Anthropic / OpenCode），自定义时不显示


### 新增
- Windows 支持：发布 `xylem_windows_amd64/arm64.tar.gz`，新增 `scripts/install.ps1`
  （装到 `%LOCALAPPDATA%\xylem\bin` 并写入用户 PATH）；`xylem version` 自更新在 Windows 上
  改为「移走旧二进制再写入」，结束 codex app-server 改用 `taskkill`
- CI 增加 Windows 交叉编译检查


### 修复
- Hermes Agent 请求在统计里显示为 `OpenAI SDK`：改为注册带 `User-Agent: hermes-agent` 头的
  `providers.xylem` 命名 provider，网关按 UA 识别为 `Hermes Agent`

### 变更
- 客户端识别新增 Hermes Agent / OpenCode / omp（此前落到 UA 首词或 OpenAI SDK）


### 新增
- 接入 Hermes Agent：`xylem setup --agent hermes` 通过 `hermes config set` 写入 `model.provider=custom`、
  `base_url`、`default`、`api_mode`，key 存 `$HERMES_HOME/.env`（`XYLEM_GATEWAY_KEY`）并由配置引用
- Hermes Agent 进入 TUI 列表，未安装/可更新时同样支持 Enter 安装（官方 install.sh / install.ps1）


### 新增
- TUI Agent 列表显示安装状态：`✗ 未安装` / `↑ vX.Y.Z 可更新`，按 Enter 直接安装或更新，完成后自动继续
- `xylem agents` 输出同样的状态（对比 npm registry / GitHub Releases 的最新版本）
- `xylem agents --install <id>` 无提示安装/更新，`--dry-run` 只打印命令
- 四个 Agent 的安装脚本：Claude Code / Codex / OpenCode / omp（Windows 走 PowerShell，OpenCode Windows 提示桌面版）


### 变更
- TUI 升级到 Bubble Tea v2（`charm.land/bubbletea/v2` v2.2.0）与 Lip Gloss v2（`charm.land/lipgloss/v2` v2.1.1）：
  `View()` 返回 `tea.View`（AltScreen 改为声明式）、按键改用 `tea.KeyPressMsg`、文本输入取 `msg.Text`


### 新增
- `xylem version` 检测到新版本时提示：终端下按 Enter 直接更新（下载对应平台包并覆盖当前二进制，旧版本保留为 `.bak-时间戳`）
- `xylem upgrade` 子命令：无提示直接升级；`--check` / `--no-check` / `XYLEM_NO_UPDATE_CHECK` 控制检查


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
