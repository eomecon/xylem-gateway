# Changelog

本文件记录对外可见的变更。格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [SemVer](https://semver.org/lang/zh-CN/)。

## [Unreleased]

### Added
- 控制台静态资源用 `go:embed` 打包进二进制，`/ui/` 不再依赖运行目录
- 配置文件迁移到 `~/.xylem/config.json`（首次启动自动迁移旧 `config.json`，目录 0700 / 文件 0600）
- 请求统计页：客户端类型（Claude Code / Codex CLI / curl…）与来源入口

### Changed
- 代码分层：`internal/{core,protocol,httpapi,install,web}`，实现代码全部为 `.xgo`
- yap 应用统一到 `app/` 包，根目录不再有 `.yap` 与手写 `.go`
- 路由统一由 `routes/routes.json` 生成（`scripts/gen_routes.py`）
- CLI 字符串拼接改用 XGo `${}` 插值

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
