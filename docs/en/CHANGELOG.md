# Changelog

<p align="right">
  <a href="../../CHANGELOG.md"><img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%86%92-6e7781?style=flat-square"></a>
  <img alt="English" src="https://img.shields.io/badge/English-%E2%9C%93-2f81f7?style=flat-square">
</p>

All notable changes are documented here. Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
versions follow [SemVer](https://semver.org/).

## [Unreleased]

### Changed
- The model table is no longer maintained in this repo: `xylem models sync` now pulls
  [models.dev](https://models.dev/api.json), picks one authoritative entry per family (the lab's own entry
  first, otherwise what most gateways agree on) and writes `~/.xylem/models.json`. A new model needs one
  sync — no code change, no rebuild. `--from URL|path` still pins a mirror or snapshot; with no network and
  no table, no window is written
- The console's “Add model” now asks for the model name only: window, output, image support and the
  display name come from the model table; quality / cost / latency moved under “Advanced”. Duplicate
  names and empty names are rejected
- Fix deleting a model whose id contains `/` (e.g. `coding-zhipu/glm-5.3`), which failed with
  `not_found`: deletion is now `DELETE /api/models?provider=&name=`, and the console sends the name as
  is instead of joining `provider/name` into one string and splitting it again
- Provider list now has a fixed order: `GET /api/config` used to iterate the internal map, so the
  order changed on every refresh; it is sorted by name first, making both the console and the
  written config stable
- The route generator is now Go (`tools/genroutes`, standard library only), so the repo contains no
  Python: same behavior and usage (`make gen` / `--check`), and CI plus local runs need only the Go
  toolchain
- The generator now validates `routes/routes.json`: `file` must be a bare name inside `app/` ending in
  `.yap` (a path like `../x.yap` is rejected instead of being written outside the app), duplicate
  `file` entries and two routes collapsing onto one handler type are errors, and `handler` must be an
  exported Go identifier. `--check` runs the same validation, so a bad manifest fails in CI rather
  than inside a generated file at `xgo build` time. The repo root is found by `go.mod` instead of a
  12-level limit
- Fixed: adding the first provider from the console failed on a fresh install (no
  `~/.xylem/config.json` yet). The fallback empty registry carried no config path, so saving failed
  with `rename .tmp: no such file or directory`; it is now bound to the default path, and a missing
  config file no longer prints a warning

### Deprecated
- **0.6.0 is deprecated (2026-12-07)**: the main line was hard-rolled back from `v0.6.0` to `v0.5.0`
  and the 0.6.0 release is marked deprecated — do not install or upgrade to it. Withdrawn: intent-aware
  auto selection (`routing.preference: "intent"`), live model health, the context guard, the
  `/v1/models` window fields, cache-hit stats, and the matching console changes

## [0.5.0] - 2026-12-06

### Added
- Agent install state and one-key install: the TUI shows `✗ not installed` / `↑ vX.Y.Z available` and Enter runs the official installer, then continues to model selection; `xylem agents` reports the same state and `xylem agents --install <id> [--dry-run]` does it headlessly
- Hermes Agent support: `xylem setup --agent hermes` registers `providers.xylem` through `hermes config set` (with `extra_headers.User-Agent: hermes-agent`); the key lives in `$HERMES_HOME/.env`
- Windows support: `xylem_windows_amd64/arm64.tar.gz` assets and `scripts/install.ps1` (installs to `%LOCALAPPDATA%\xylem\bin`, appends it to the user PATH); CI gained a Windows cross-compile job
- `xylem version` offers an update when a newer release exists (Enter downloads and replaces the binary, previous one kept as `.bak-<timestamp>`); `xylem upgrade`, `--check` / `--no-check` / `XYLEM_NO_UPDATE_CHECK`
- Console "Add provider" drawer: the "Get API key ↗" link follows the selected preset (OpenAI / Anthropic / OpenCode) and hides for custom providers

### Changed
- TUI upgraded to Bubble Tea v2 (`charm.land/bubbletea/v2` v2.2.0) and Lip Gloss v2 (`charm.land/lipgloss/v2` v2.1.1): `View()` returns `tea.View`, keys arrive as `tea.KeyPressMsg`
- Client detection now names Hermes Agent / OpenCode / omp (previously the UA's first word or OpenAI SDK)
- Self-update moves the old binary aside before writing on Windows; codex app-server shutdown uses `taskkill`

### Fixed
- Hermes Agent requests showed up as `OpenAI SDK`; they now register a named `providers.xylem` provider with a UA override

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
