# Changelog

<p align="right">
  <a href="../../CHANGELOG.md"><img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%86%92-6e7781?style=flat-square"></a>
  <img alt="English" src="https://img.shields.io/badge/English-%E2%9C%93-2f81f7?style=flat-square">
</p>

All notable changes are documented here. Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
versions follow [SemVer](https://semver.org/).

## [Unreleased]

### Added
- Console "Add provider" drawer: the "Get API key ↗" link follows the selected preset (OpenAI / Anthropic / OpenCode) and hides for custom providers


### Added
- Windows support: `xylem_windows_amd64/arm64.tar.gz` release assets and `scripts/install.ps1`
  (installs to `%LOCALAPPDATA%\xylem\bin` and appends it to the user PATH); `xylem version` self-update now
  moves the running binary aside before writing on Windows, and codex app-server shutdown uses `taskkill`
- CI gained a Windows cross-compile job


### Fixed
- Hermes Agent requests showed up as `OpenAI SDK` in stats: the setup now registers a named `providers.xylem`
  with a `User-Agent: hermes-agent` header, so the gateway attributes them to Hermes Agent

### Changed
- Client detection also names Hermes Agent / OpenCode / omp (previously they fell back to the UA's first word or OpenAI SDK)


### Added
- Hermes Agent support: `xylem setup --agent hermes` runs `hermes config set` for `model.provider=custom`,
  `base_url`, `default`, `api_mode`; the key lives in `$HERMES_HOME/.env` (`XYLEM_GATEWAY_KEY`) and is referenced from config
- Hermes Agent appears in the TUI list with the same Enter-to-install flow (official install.sh / install.ps1)


### Added
- TUI agent list shows install state (`✗ not installed` / `↑ vX.Y.Z available`); Enter installs or updates in place, then continues
- `xylem agents` reports the same state (compares against npm registry / GitHub Releases)
- `xylem agents --install <id>` installs or updates without prompting; `--dry-run` prints the command only
- Install scripts for all four agents (Claude Code / Codex / OpenCode / omp; PowerShell on Windows, OpenCode points to the desktop app)


### Changed
- TUI upgraded to Bubble Tea v2 (`charm.land/bubbletea/v2` v2.2.0) and Lip Gloss v2 (`charm.land/lipgloss/v2` v2.1.1):
  `View()` returns `tea.View` (AltScreen is declarative), keys use `tea.KeyPressMsg`, text input reads `msg.Text`


### Added
- `xylem version` offers an update when a newer release exists: press Enter in a terminal to download and replace the current binary (previous one kept as `.bak-<timestamp>`)
- `xylem upgrade` subcommand for prompt-free upgrades; `--check` / `--no-check` / `XYLEM_NO_UPDATE_CHECK` control the check


## [0.4.0] - 2026-12-06

### Added
- `xylem setup --agent opencode`: writes OpenCode v2 `opencode.json(c)` (`providers.xylem` + `model`); also available in the TUI
- `xylem setup --agent omp`: writes omp `models.yml` (`providers.xylem`) and `config.yml` (`modelRoles.default`)
- `/v1/chat/completions` accepts `stream: true`: wraps the non-streaming upstream result as OpenAI SSE (tool calls and `[DONE]` included), so opencode connects directly
- `message.content` accepts part arrays (`[{"type":"text","text":...}]`), so clients like omp work out of the box

## [0.3.0] - 2026-12-06

### Added
- Chinese/English UI: CLI output, web console and gateway logs support `zh` / `en`, following the system locale by default
- `xylem lang [zh|en]` plus a global `--lang` override; the choice is stored as `language` in `~/.xylem/config.json`
- Language switch moved to the sidebar footer; the console defaults to Chinese and suppresses the browser translate prompt
- Adding a model can pick from the provider's own `/models` list (`GET /api/providers/:name/models`), falling back to manual input
- Request stats persist to `~/.xylem/stats.jsonl`: no reset on restart, trimmed to the latest 2000 lines beyond 5000

### Changed
- The config file is always written with a two-space indent for readable edits and diffs
- "Save config" only appears on the routing page, marking unsaved changes
- Bilingual README / CHANGELOG; docs split into docs/{guide,design,dev,en}
- Source comments are English; removed unreferenced scripts, functions and message keys

## [0.2.0] - 2026-12-06

### Breaking changes
- **Gateway and CLI merged into a single binary `xylem`**: `ai-gateway` is no longer produced
  - Start the gateway: `xylem serve [--addr :10178]`
  - Interactive UI: `xylem tui`; running `xylem` with no arguments prints help
  - Release artifacts are now only `xylem_<os>_<arch>.tar.gz`
- **Go module path** changed to `github.com/eomecon/xylem-gateway`

### Added
- Console assets embedded via `go:embed`; `/ui/` no longer depends on the working directory
- Config moved to `~/.xylem/config.json` (dir 0700 / file 0600, legacy `config.json` migrated on first load)
- Stats page shows client type (Claude Code / Codex CLI / curl…), entry protocol, resolved model and latency
- CLI subcommands organized with cobra (`serve` / `tui` / `setup` / `status` / `agents` / `version`)

### Changed
- Layered code: `internal/{core,protocol,httpapi,install,web,cli}`, all implementation in `.xgo`
- yap app consolidated under `app/`; no `.yap` or hand-written `.go` at repo root
- Routes generated from `routes/routes.json` (`scripts/gen_routes.py`, consistency checked in CI)
- Added `AGENTS.md` / `CLAUDE.md` and CI workflows; README rewritten

## [0.1.2] - 2026-12-06

### Fixed
- `xylem version` always printed 0.1.0: version is now injected at build time via `-ldflags "-X main.cliVersion=${tag}"`

## [0.1.1] - 2026-12-06

### Added
- Release also ships the gateway binary `ai-gateway` (darwin/linux × amd64/arm64)
- README: install, run, release and configuration notes

## [0.1.0] - 2026-12-06

### Added
- `xylem` CLI (bubbletea TUI): pick an agent (Claude Code / Codex CLI) and a model, then write the config
- `POST /v1/responses`: OpenAI Responses ↔ Chat bridge with tools, function calls and SSE events
- GitHub Releases artifacts (4 platforms for the CLI) plus one-line install via `curl -fsSL .../install.sh | bash`
