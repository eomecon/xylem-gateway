# Changelog

<p align="right">
  <a href="../../CHANGELOG.md"><img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%86%92-6e7781?style=flat-square"></a>
  <img alt="English" src="https://img.shields.io/badge/English-%E2%9C%93-2f81f7?style=flat-square">
</p>

All notable changes are documented here. Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
versions follow [SemVer](https://semver.org/).

## [Unreleased]

### Fixed
- Long sessions were treated as over-context: routing compared character counts against a model's token limit
  (a 128k model returned 400 `requested model is not available` at ~130k characters). It now estimates ~4 chars/token
  and retries without the context filter when filtering leaves no candidate
- Upstream prompt cache was always cold: for clients that send no session header (Hermes / Codex / curl / SDK) the
  gateway generated a random `x-opencode-session` per request, while the upstream pins a session to a backend and
  reuses its prefix cache by that header — a random value means every request starts from a cold cache. It now derives
  a stable per-conversation key (client + first user message); an agent-supplied session header still wins

### Added
- Smart selection gained `routing.preference: "intent"`: a rule engine tags each request as
  chat / code / reasoning / long (tool calls, code keywords, long input, under 1ms), then ranks
  candidates inside that intent's quality band and picks the cheapest inside it — the same shape as
  Azure Model Router and OpenRouter cost tiers. Out-of-band models move behind in-band ones, never dropped
- Live health: in-process per `provider/model` request count, error rate and latency estimate; models
  above 15% error rate move behind healthy models of the same provider (needs 5 samples, candidates are
  never dropped). Latency does not decide health, it only orders models inside a quality band
- `/api/stats` gained `by_intent` and `health`; request records carry `intent`, and the console has new
  "By intent" and "Model health" sections
- Stats page gained a "Cache hits" card; `/api/stats` and `stats.jsonl` record `cached_in` per request, and the
  Anthropic / Responses ingress responses now return `cache_read_input_tokens` / `input_tokens_details.cached_tokens`
- Context guard: `routing.context_guard_percent` (configurable on the console's Routing page) returns 400
  `context_length_exceeded` once the estimated prompt reaches that share of the model window, handing context control
  back to the agent's own auto-compact instead of letting the upstream truncate history or fail mid-turn. Each ingress
  wraps it in its own envelope: `code` for OpenAI / Responses, `invalid_request_error` for Anthropic
- `xylem setup --agent hermes` now writes `providers.xylem.session_affinity_header` so Hermes sends its own, more
  precise session id (previously the gateway could only derive a coarser one from the first user message)
- `xylem setup` writes the gateway's real window into every agent: Claude `CLAUDE_CODE_MAX_CONTEXT_TOKENS`, Codex
  `model_context_window` + `model_auto_compact_token_limit`, OpenCode `limit.context`, omp `contextWindow`; the
  compact trigger is 80% of the window so the agent compacts before the gateway guard fires
- `/v1/models` gained OpenAI-style `id` / `object` / `context_window` / `max_input_tokens` / `max_output_tokens`,
  and models accept a `max_output_tokens` setting, so an agent reading the catalog gets the real window and the
  prompt budget instead of guessing
- `/v1/models` now always lists `xylem-v1` (the auto alias) first, with the SMALLEST window among enabled models;
  `routing.auto_context_window` overrides it. Previously the alias an agent is actually configured to send was
  missing, so the agent found no window and fell back to a 256K guess
- A `max_tokens` above the routed model's cap is clamped to it and reported in the
  `X-Xylem-Max-Tokens-Clamped` response header (LiteLLM clamps too, but silently)

### Fixed
- The gateway no longer substitutes a default `max_tokens`. It used to force 4096, which cut Hermes' context
  compression summary at `finish_reason=length`; the incomplete summary aborted compaction and the session was
  reset. LiteLLM, OpenRouter and one-api all forward "unset" untouched
- The context guard now compares the prompt against the INPUT budget (window minus `max_output_tokens`). It used
  to compare against the whole window, so prompt + reply could exceed the real limit together; the
  `context_length_exceeded` figures now state the threshold actually crossed instead of reading as no overflow
  ("800001 tokens > 934464 maximum")
- `xylem setup` resolves the window from the model the agent is actually configured with (new `WindowFor`)
  instead of the largest window on the gateway; every agent's compact trigger is now 80% of the input budget,
  and Claude additionally gets `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`
- Session passthrough now covers Codex's `Session-Id`: all three agent-native session headers
  (`X-Opencode-Session`, `X-Claude-Code-Session-Id`, `Session-Id`) are mapped to the `x-opencode-session` the
  upstream needs, instead of degrading to a random value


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
