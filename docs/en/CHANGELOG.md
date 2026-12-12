# Changelog

<p align="right">
  <a href="../../CHANGELOG.md"><img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%86%92-6e7781?style=flat-square"></a>
  <img alt="English" src="https://img.shields.io/badge/English-%E2%9C%93-2f81f7?style=flat-square">
</p>

All notable changes are documented here. Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).
Versions are three-part `MAJOR.MINOR.PATCH` since 2.6.0, following
[SemVer](https://semver.org/); a release is cut only for changes that deserve one (dependency
bumps, CI, docs and refactors wait for the next version). See `docs/dev/release.md`.

## [Unreleased]

### Fixed
- **Streamed answers rendered twice**: closing a stream (`ChatStream` / `AnthropicStream` / `ResponsesStream`) is now idempotent — the closing frames (`[DONE]` / `message_stop` / `response.completed`) are written once; and the `ErrNotStreamable` fallback only closes the stream when a chunk already reached the client instead of replaying the whole answer.

## [2.8.0] - 2026-12-12

### Changed
- **Console is now a left-sidebar admin panel**: the top navigation bar became a left sidebar; configuration and data are split into three views — Providers & Models (config), Request Stats (data), Settings (platform key, toolkit). The sidebar collapses to icons on narrow screens.
- **Request Stats switched to a two-column layout**: the six overview cards span the full width on top; below them the left column holds the stat breakdowns and the right column keeps the widened "Recent requests" card, sticky while scrolling so it is visible without scrolling to the bottom.
- **"Fallback & failure reasons" simplified**: the outer card is gone and its four summary cards sit bare in one row (their descriptions moved into a hover tooltip; the question-mark cursor is removed). The failure-reason, recent-fallback and budget tables are kept in a separate "Fallback details" card.
- **Light/dark theme switch**: sun/moon toggle at the bottom-left, persisted in `localStorage`, following the system preference on first visit, with a full light palette. GitHub icon added at the bottom-left.
- **Install script rewritten with mink-style usage** (`scripts/install.sh`): POSIX `sh` (`| sh` and `| bash` both work), a positional version arg `sh -s -- vX.Y.Z`, env vars `XYLEM_VERSION` / `XYLEM_INSTALL_DIR` / `XYLEM_BASE_URL` (mirror, requires a version) / `XYLEM_REPO`; installs to `/usr/local/bin` by default (`~/.local/bin` when not writable); resolves `latest` via the `/releases/latest` redirect; checksum verification kept.
- **One-line install block on the landing page**: the `/ui/` hero now shows the `curl | sh` command plus pinned-version / custom-directory / Windows hints.
- **Landing page and console split**: `/ui/` is the landing page; the console moved to `/ui/console/`.
- **Make collapsed to a 2×2 entry matrix**: dev/stable × local/docker; the production compose only consumes an image and no longer builds.

### Fixed
- **XYLEM_HOME priority fixed**: `ConfigDir()` / `modelspec.LocalPath()` moved `XYLEM_HOME` ahead of `UserHomeDir()`, so `make dev`'s isolated directory (`~/.xylem-verify`) actually takes effect and no longer reads the production `~/.xylem` (permission denied).
- **Grayish-white haze on buttons in dark mode**: added the legacy class names `.small` / `.ghost` / `.danger` / `.primary` used by the dynamic buttons in app.js and reset the `.btn` base background, removing the browser default light-gray fill.

## [2.7.0] - 2026-12-12
- **Console: edit providers and test connections**: new `PUT /api/providers/{name}` replaces a provider's configuration wholesale, and `POST /api/providers/{name}/test` sends a minimal request to verify connectivity (without polluting health/cooldown stats). The provider card gains an "Edit" button, and the edit form gains a "Test connection" button.

### Fixed
- **401/403 now triggers rerouting**: new `auth_failed` failure category — 401/403 (without a
  quota phrase) no longer fall into `client_error` and return immediately; instead the request
  moves to the next provider with a different key (#40)

## [2.6.0] - 2026-12-11

### Changed
- **Production compose uses the image only, no longer builds**: the gateway service in
  `docker-compose.yml` switches from `build:` to `image: ${XYLEM_IMAGE:-xylem-gateway:${VERSION:-dev}}`,
  so `docker compose up` never rebuilds; building moves to the `docker-compose.build.yml` overlay.
  `make docker` still builds locally and starts; new `make docker-build` builds without starting
  (first step of #33)
- **Ports and container names parameterised**: gateway port `XYLEM_PORT` (default 10178), SurrealDB
  port `XYLEM_SURREAL_PORT` (default 20202); fixed `container_name` removed from both services
  (container names are global, two compose projects would collide)
- **`.env.example` documents the environment variables**: `VERSION`, `XYLEM_IMAGE`, `XYLEM_PORT`,
  `XYLEM_SURREAL_PORT`, `XYLEM_HOME`, each with a one-line note on production vs verification values

### Added
- **Failure-aware rerouting**: when an upstream refuses to serve, the request moves to the next one
  inside the same turn instead of handing the client a generic error. Classification lives in one
  function (`internal/core/fallback.go`): 429 rate limits, 402/`insufficient_quota`, 503/529
  `at capacity`/`overloaded`, other 5xx, connection and timeout failures all reroute; 400/401/403/
  404/413/422 — the request's own problem — are returned unchanged. At most 2 reroutes per request
  (`routing.fallback.max_reroutes`), each upstream is tried once, and when everything fails the
  client gets the **last upstream's own status and body** (no longer flattened into a 500). A
  streamed request reroutes only before the first chunk reaches the client — after that the error
  is handed over, never replayed. Every `stats.jsonl` record gains a `fallback` field (attempts,
  reason enum, final target), `GET /api/fallback` aggregates it, and the console's Requests page
  has a new "reroutes and failure reasons" card
- **Token allowances (estimated, optional)**: `providers[]` / `models[]` accept
  `daily_token_limit` and `monthly_token_limit`. When set, the estimated usage becomes the first
  ordering constraint (over-allowance candidates move behind, never dropped). The numbers are
  estimates — no vendor exposes a real balance API, which the code comments, i18n strings and
  console all say
- **`GET /api/fallback`**: reroute counts by failure reason and by target upstream, the latest
  rerouted requests, and the estimated allowances
- **`make verify` runs the full acceptance pipeline in one command**: build → start verify stack
  (ports 10179/20203, isolated project name `xylem-verify`) → wait healthy (up to 60s, 10 curl
  attempts) → smoke test (`/health` + `/v1/models`) → tear down (`down` without `-v`). Any step
  failing exits 1 and a `trap` guarantees the verify stack is brought down; a health-check failure
  prints the last 30 lines of the gateway log for debugging
- **`docs/dev/environments.md`**: practical guide to the three environments (dev / verify / prod) —
  commands, ports, data directories, where the image tag comes from, when to use each, and how a
  verified image is promoted to production
- **`xylem agent init`**: the first slice of superagent P0. After the device-code flow
  (`POST /api/auth/device` → approve in the browser → poll `POST /api/auth/device/token`) it writes
  the gateway address and the gateway-issued device token to `~/.xylem/agent.yaml` (0600, atomic).
  An existing file is never overwritten without `--force`, and the refusal happens before a device
  code is requested; polling is bounded (5m by default, never beyond the device code lifetime)
- **Vendor credentials are rejected at load time**: an `agent.yaml` that carries a field named
  `api_key` / `secret` or a value with the `sk-` prefix (nested maps and lists included) fails to
  load — an agent holds only a gateway token
- `xylem agent` (singular, the superagent itself) and `xylem agents` (plural, detection and install
  of third-party coding agents) are two commands; the latter is unchanged

### Fixed
- **A cooling model is no longer tried first on every request**: when every enabled model of a
  provider is cooling down, that provider now moves behind the ready ones (the `preferHealthy`
  order is healthy+ready → degraded+ready → healthy+cooling → degraded+cooling) and the provider
  attempt order in `HandleWithFallback` / `StreamWithFallback` follows the same rule. Before this,
  cooldown only reordered models within one provider, so a provider cooling from 429s was still hit
  first on every request and each hit pushed its cooldown back to two hours — it never expired. When
  every provider is cooling the configured order is kept, so the first provider is still attempted
  and its real upstream error reaches the client instead of "no available models"

## [v2.5.1.0] - 2026-12-10

### Added
- **Toolkit format migrated to .xskill**: designed xylem-skill v1 (JSON header + fenced
  sections, each with its own hash). `toolkit/` fully migrated: 8 skills converted from
  `catalog.json` + `<name>/SKILL.md` to `<name>.xskill`. Spec: `docs/design/toolkit-format.md`,
  implementation: `internal/skillfile`
- **Cross-repository include**: syntax `[source!]skill#section`, one level only (no recursion),
  content fetched via `Resolver` interface (format layer has no network code)
- **Device code login**: device code flow, tokens stored as SHA-256 in `auth_token` table,
  90-day expiry
- **Database authoritative for toolkit bodies**: `toolkit_skill` table stores body, loaded on
  demand; files are import source / fallback read path
- **sync imports even when git fails**: read-only mount is a normal deployment; git failures
  become warnings, local `.xskill` files still imported
- **Single-skill endpoint supports If-None-Match → 304**: 7 KB skills re-downloaded every task
  was not worth it
- **CLI migration entry**: `xylem toolkit convert <dir> [--write] [--prune]`, dry run by default

### Changed
- sha256 semantics unified to "served content (body)" hash, not container file hash (only this
  value is reproducible under both database and file paths)
- `POST /api/toolkit/sync` imports even when git fails (read-only mount is a normal deployment)
- toolkit subcommand sets `DisableFlagParsing`; otherwise cobra rejects `--write` as an unknown
  flag before `RunToolkit` sees it

## [v2.5.0.0] - 2026-12-09

### Added
- **TUI supports remote gateway**: `xylem tui --gateway http://host:10178` explicitly targets
  a remote gateway; when the default `127.0.0.1:10178` is unreachable, the TUI prompts for an
  address instead of exiting. `ConnectError` distinguishes transport failures (dial/timeout)
  from HTTP errors (401/500): the former enters the prompt, the latter follows the existing path
- **SurrealDB projection skeleton**: `internal/store` package with Sink interface
  (Ping/UpsertBatch/Close) + SurrealDB implementation + Fake test double. `storage.surrealdb`
  config section (enable/endpoint/namespace/database/retention_days etc.); credentials read
  only from `XYLEM_SURREAL_USER/PASS` env vars, never in the config file. `store.Open()` has
  three return shapes: `(nil, nil)` = disabled or DB unreachable (degraded); `(nil, err)` =
  auth failure (config mistake that won't self-heal, fatal at startup). recordID uses content
  hash for idempotent re-push. Design doc: `docs/design/surrealdb-integration.md`, startup
  guide: `docs/guide/surrealdb.md`
- **Deterministic scoring for `/api/route`**: no more full-catalog response for every input.
  Skills are scored by trigger(3.0) / name(2.0) / domain(1.5) / action(1.5) / tag(1.0) /
  long description words(0.5); hits return score-descending, a total miss falls back to the
  full catalog. Each candidate carries `score` and `reason` (e.g. `trigger:调试`) so ranking
  is auditable. `top_n` in the request body caps the list; ties break on skill name so the
  candidate order never drifts for the same input. ASCII keywords match whole words only
  (`fix` does not hit `fixture`), CJK falls back to substring. Measured on 12 typical inputs:
  9/10 top-1 hits, p50 latency 0.8ms, zero token cost
- **Toolkit system**: `GET /api/toolkit` serves the skill catalog with ETag caching (304 on
  unchanged), `GET /api/toolkit/{name}` serves a single SKILL.md with sha256 verification,
  `POST /api/toolkit/upload` imports a catalog.json or a single SKILL.md offline, and
  `POST /api/toolkit/sync` clones/pulls the latest skills from the xylem-toolkit repo
- **Console "Toolkit" view**: skill cards (name / description / domain / triggers) with
  GitHub-sync and offline-import buttons; the 1871-line single-file index.html is split into
  style.css / app.js / index.html
- **CLI `xylem toolkit`**: `list` / `sync` / `import <file>` / `show <name>` via the gateway API

### Fixed
- **`Retry-After` never took effect**: `extractRetryAfter` was a TODO-only stub returning 0,
  so a 429 fell back to the cooldown ladder instead of the upstream's own recovery time. It could
  not have worked anyway: `upstreamError()` built `UpstreamError` from status and body alone,
  dropping `resp.Header`. `UpstreamError` now carries `Header`, and `extractRetryAfter` reads the
  HTTP header first (both delta-seconds and HTTP-date wire forms), then falls back to the error
  body's `retry_after` / `resets_in` / `reset_after` / `reset_at` fields. The value is clamped to
  1 hour so a broken upstream answering `Retry-After: 86400` cannot park a model for a day
- **Data race on the global `registry` pointer**: `InitRegistry` / `CurrentRegistry` read and wrote
  the package-level pointer unlocked, and `stats.go` read it directly. A `sync.RWMutex` now guards
  it; the lazy load runs outside the lock (it touches the filesystem, and holding the write lock
  would serialize every reader behind one disk read) and installs first-come-first-served so a
  racing lazy load cannot clobber `InitRegistry`. Stats snapshots use the new `loadRegistry()`,
  which preserves the old "skip if not installed" semantics without faulting the config in
- **Accidental embedded repo**: `xylem toolkit sync` clones xylem-toolkit into `./toolkit`,
  which was once committed as a gitlink; removed from the index and added to `.gitignore`

## [2.4.0.1] - 2026-12-08

### Fixed
- **`/v1/responses` streaming had an empty `response.completed.output`**: `ResponsesStream.Finish()`
  hardcoded an empty output array — text deltas were sent as `output_text.delta` events but never
  accumulated, so done events and completed.output were always empty. Codex CLI reads the final text
  from completed.output, which rendered as an empty reply on the streaming path
- **Tool calls were never closed**: the `function_call_arguments.done` event was missing and
  `completed.output` contained no function_call items. Both events existed in v2.1.0's
  `writeResponsesSSE` and were lost when v2.3.0 switched to real streaming

## [2.4.0.0] - 2026-12-08

### Added
- **Per-model tiered cooldown**: a model that keeps failing is moved to the back of the candidate
  list for a while, with tiers 1m / 5m / 10m / 30m / 60m / 90m / 120m, and steps back down tier by
  tier once it recovers — so a broken model stops slowing every request down. Cooling-down models are
  **never dropped**: when everything is cooling, the error passes through
- 3 consecutive failures step up a tier, 3 consecutive successes step down; hard errors
  (401 / 403 / 429 / 402) step up immediately without waiting for samples
- Cooldown state is persisted to `~/.xylem/cooldown.json` (atomic write) and survives restarts —
  a restart no longer makes the gateway retry a model it just marked as unusable
- The console's "Model health" table gains a "Cooldown" column showing the tier and remaining time
- A `routing.cooldown` config section tunes the tiers and thresholds; defaults apply when omitted

## [2.3.0.0] - 2026-12-07

### Added
- All three entries now support **real streaming**: with `stream: true` the gateway asks the upstream
  for SSE, parses it chunk by chunk, re-frames each chunk for the client's protocol and flushes it
  right away. Before, `/v1/chat/completions` fetched the whole answer and chunked it afterwards, and
  `/v1/messages` ignored the `stream` field and returned one body — so the first-token latency was
  the latency of the entire answer, which hurts most on long answers
- Two upstream dialects are supported (the OpenAI `data:` frames and the Anthropic named events),
  both parsed into a protocol-neutral `core.Chunk`; three client dialects are written back out
  (`chat.completion.chunk`, the Anthropic event sequence, the Responses event sequence)
- Tool call arguments are passed through as they arrive: the upstream splits the JSON into
  fragments and the client concatenates them per index

### Fixed
- `/v1/messages` now honours the `stream` field the client sends. Claude Code always asks for a
  stream; the gateway used to answer with one body, which the client accepted but without the
  first-token latency
- A streaming request now carries `tools` and `tool_choice`, so tool calls survive the streaming
  path too

### Changed
- An upstream that cannot stream falls back to the one-shot call and the answer is replayed as
  frames: the client still gets a valid stream, only the first-token latency is back to that of
  the complete answer
- After the first chunk has been delivered a failure no longer fails over to the next provider (the
  client already saw part of the answer, and replaying it would duplicate the text); failures before
  the first chunk still fail over in provider order

## [2.2.0.0] - 2026-12-07

Known tech debt cleared: the stats ledger no longer grows without bound, downloads are verified
against the published checksums, the toolchain is pinned to the release that fixes the stdlib
vulnerabilities, versioning is four-part, and the protocol/config regression net is in place.

### Added
- Versioning is now four-part `MAJOR.MINOR.PATCH.BUILD` (e.g. `v2.2.0.0`): the first three segments
  follow SemVer, the fourth is a build segment for changes that do not deserve their own release
  (dependency bumps, CI, docs). With three segments, a "bump a dependency + fix CI" commit had to
  take a PATCH, squeezing out the fixes users actually feel. See `docs/dev/release.md`

### Fixed
- The `POST /v1/messages` response now carries the `type: "message"` and `role: "assistant"` fields
  the Anthropic Messages shape requires. Claude Code tolerates their absence, strict Anthropic SDK
  clients do not — the response is a valid Messages object now
- `PUT /api/config` answers 400 on a malformed body (was 500), so a bad config from the console no
  longer reads as "the server is broken"; the request body is capped at 16MB (it was a bare
  `io.ReadAll`, so one client could exhaust the process memory)
- The install scripts and `xylem upgrade` now verify the downloaded artifact: `scripts/install.sh`,
  `scripts/install.ps1` and the self-updater all fetch the release's `checksums.txt` and compare
  byte for byte, aborting on a mismatch. The self-updater replaces the running binary, and this
  step did not exist at all before
- `~/.xylem/stats.jsonl` rotates while the process runs: once the appended lines pass 5000 the file
  is rewritten atomically with its tail, and startup reads only the tail instead of the whole file.
  A long-running process no longer leaves an unbounded ledger

### Changed
- `go.mod` pins `toolchain go1.27.4`: the 12 standard library vulnerabilities govulncheck reports
  (net/http, http2, crypto/tls, crypto/x509, mime/multipart) are fixed in that release. Machines on
  an older toolchain download it automatically (`GOTOOLCHAIN=auto`)
- CI gained a `govulncheck` step, so standard library vulnerabilities are no longer caught only when
  someone remembers to run it

### Tests
- The regression net for protocols and config is filled in: `internal/httpapi` from 14% to 70%
  coverage (all three protocol entrypoints, auth, model list shape, config CRUD),
  `internal/protocol` 68% → 87% (Responses entrypoint, SSE event sequence, tool forwarding),
  `internal/core` 78% → 87% (error code mapping, upstream model list, preserving a broken config),
  `internal/i18n`, `internal/install`, `internal/web` from 0% to 80–91%
- New Chinese/English message parity check: both catalogs must carry the same keys and the same
  placeholders, and a missing one fails the build

## [2.1.0] - 2026-12-07

The implementation is back on standard Go, the model list speaks the OpenAI/Anthropic shape, and the
write/decode paths are hardened.

### Changed
- The implementation language moved from XGo back to standard Go: 36 `.xgo` files (8,213 lines)
  compiled after a rename alone; only one untyped list literal, one unused import and 11 `${}`
  string interpolations needed hand edits. Routes moved from 17 `.yap` Classfiles to
  `http.ServeMux` (Go 1.22 `{param}` patterns via `r.PathValue`), with `app/routes_gen.go`
  generated from `routes/routes.json`
- Removed `xgo_autogen.go` (~11k generated lines) plus the `goplus/cobra` and `goplus/yap`
  dependencies. Building no longer needs the xgo toolchain, `make fmt` is plain gofmt, and CI
  drops the "generated files exist" job for a gofmt gate
- Why it was worth it: no autogen after renaming a constant (a stale generated file used to make
  `go vet` report `undefined` in tests), debug line numbers are real again instead of `//line`
  rewrites, and the binary is ~400KB smaller. No user-facing interface change
- Internal de-duplication: the atomic writer (`internal/fsx`), SSE framing (`internal/sse`) and the
  User-Agent rule table each had several copies and now have one; upstream bodies are read whole and
  then unmarshalled, which is ~4x faster than the streaming decoder on the same payload

### Fixed
- `GET /v1/models` now returns the OpenAI/Anthropic shape: `{"object":"list","data":[…],
  "has_more":false}`, each entry carrying `id`, `display_name`, `type` and `context_length`
  (equal to `max_context`), plus `auto` and `xylem-auto-1.1` alias entries whose window is the
  smallest among enabled models (no routing decision can exceed it). This fixes clients such as
  Hermes that probe the endpoint for the context window and used to show auto as their default
  256K; OpenAI and Anthropic SDKs read the same list
- Upstream success bodies are decoded with a 64MB cap (there was none), returning an explicit error
  when exceeded; a second JSON document in the same response is no longer silently accepted
- Config, agent config and `xylem update` writes are all "temp file + rename" now: a process killed
  mid-write no longer leaves a half-written file, config directories are 0700 and files 0600

## [2.0.0] - 2026-12-07

Intent-based selection replaces routing rules: the same candidates score differently per intent,
provider order is drag-and-drop on the provider page, and every pick is auditable in the ledger.

### Added
- Live model health (restored from 0.6.0): the gateway tracks per `provider/model` the request count,
  error count and latency estimate inside the process. A model with at least 5 samples and an error
  rate above 15% is moved behind its healthy siblings **of the same provider** when candidates are
  ranked — reordered only, never dropped, so a full outage still surfaces the upstream error instead
  of a misleading "no available models". Latency never decides health. The console's request-stats
  page gains a “Model health” table and `GET /api/stats` gains a `health` field
  (`requests` / `errors` / `error_rate` / `latency_ms` / `healthy`). Counters live in the process and
  reset on restart.
- Cache hit statistics (restored from 0.6.0): upstream cache hits now survive the protocol bridge —
  OpenAI-compatible `prompt_tokens_details.cached_tokens`, Anthropic `cache_read_input_tokens` and
  DeepSeek `prompt_cache_hit_tokens` are normalised into `usage.cached_tokens` and recorded per request
  as `cached_in` in the ledger. The Anthropic entry point returns `usage.cache_read_input_tokens` /
  `cache_creation_input_tokens` (Claude Code shows cache savings from them) and the Responses entry
  point returns `usage.input_tokens_details.cached_tokens`. The console overview gains a “Cache hits”
  card showing the cached share of recent input tokens, or “–” when the upstream reports none.
  Anthropic upstreams exclude cached reads/creations from `input_tokens`, so the gateway normalises
  the prompt total internally (input + cache_read + cache_creation) and splits it back into
  `input_tokens` (the uncached part) plus `cache_read` on the way out. Without that split Claude Code
  would count the same tokens twice and the hit rate could exceed 100%.

### Changed
- Smart selection is now **intent-driven**: every request is first classified as `chat` / `code` /
  `reasoning` / `long` (tool-carrying turns, code wording, analysis wording, documents above 200KB),
  then scored with a quality band plus cost/latency weights. The band keeps a cheap model from
  displacing a clearly stronger one; both band and weights are overridable per intent via
  `routing.intent`. The class lands in the request ledger (`intent`) and in stats (`by_intent`), and
  the console's request-stats page gains a “By intent” card.
- **Routing rules are gone**: `routing.preference`, `routing.strategy`, `routing.fallback_chain` and
  the console's “Routing” page no longer exist. Provider priority is the `providers` array order in
  the config file, and it is also the failover order; the provider page reorders by dragging a card or
  pressing `↑` `↓`, and models reorder the same way (their order only breaks score ties). A legacy
  `routing.preference_order` is read once for migration and dropped on save.
- Context estimates are now in tokens (characters/4) against `max_context`. Raw characters were used
  before, so a 128k model rejected a request of only ~30k tokens. If every candidate overflows, the
  limit is lifted for one retry instead of failing the turn.
- The console's “Providers & Models” page gains a “How routing works” card listing the default band
  and weights for the four intents.
- Scores are auditable: each request ledger line carries the winning model's breakdown
  (`band_base` / `cost_term` / `latency_term` / `health_penalty` inside `score`, summing to the
  total), and `/api/stats` gains `intent_stats` — per intent requests, errors, input/output tokens,
  cache hits and the average winning score, i.e. every ratio's numerator next to its denominator.
  The console's intent card becomes a table, and the recent-requests route column shows the total
  with the full breakdown on hover, so “why this model” can be checked after the fact.

## [1.0.0] - 2026-12-07

1.0 draws a single line: **nothing is lost at the protocol bridge any more**. Both the Anthropic
`/v1/messages` entry point and the OpenAI-compatible one carry tool calls in and out, reasoning content
flows back to either kind of upstream, and smart selection exposes one readable alias,
`xylem-auto-1.1`, whose window the gateway derives from the routable models instead of faking a native
model ID. Everything below has changed since 0.6.0.

### Changed
- Fixed the Anthropic entry point (`POST /v1/messages`) dropping tools: `tools` / `tool_choice` were
  discarded before the upstream call, so the model never saw the tool schema and could only write the
  call as prose — DeepSeek emits its own `<|DSML|>` markup, which the client then prints as text
  (under Claude Code: "the model typed the Bash command instead of running it"). Tools are now forwarded
  as OpenAI function schemas, `tool_choice` (`auto`/`any`/`tool`/`none`) is mapped, assistant `tool_use`
  and user `tool_result` blocks round-trip as `tool_calls` and `role=tool` messages, and upstream
  `tool_calls` come back as `tool_use` blocks with `stop_reason: tool_use`.
  Verified: Claude Code ran `echo XY-TOOL-OK` through the gateway and returned its real stdout
- Fixed reasoning output being dropped entirely: `reasoning_content` (OpenAI-compatible upstreams) and
  `thinking` blocks (Anthropic upstreams) were neither stored nor forwarded. That meant multi-turn tool
  loops lost the previous turn's chain (deepseek-reasoner requires it back), and a small `max_tokens`
  left the visible answer empty because the budget was spent thinking (`max_tokens=60` returned
  `content:[]`). Reasoning now lands in `Message.ReasoningContent` and is echoed upstream; when there is
  no visible text and no tool call the thinking is returned as a text block (`stop_reason` stays
  `max_tokens`, so the truncation is still visible), and with a real answer the thinking never leaks into
  `content`
- Fixed tool passthrough to `api_type: anthropic` upstreams: the gateway only ever called
  `Chat(ctx, model, messages, …)`, which sends role+content and nothing else, so `tools` and
  `tool_calls` disappeared on that hop — the same tool worked against an OpenAI-compatible upstream and
  was written out as prose against an Anthropic one. Both upstream kinds now implement `ChatWithTools`:
  `tools` are remapped to `{name, description, input_schema}`, `tool_choice` is mapped back, assistant
  `tool_calls` become `tool_use` blocks and `role=tool` becomes `tool_result` blocks (merged into the
  neighbouring user turn and placed first, as Anthropic requires); coming back, `tool_use` becomes
  `tool_calls` and `stop_reason` is normalized to `stop` / `length` / `tool_calls`, with signed
  `thinking` blocks echoed unchanged
- The smart-selection alias moved from `xylem-v1` to `xylem-auto-1.1` (`cli.AutoAlias`): it is what
  `xylem setup` / `xylem tui` write, and `xylem status` now shows the name the user actually picked.
  `xylem setup --agent claude` no longer borrows a native model ID and renames it through
  `modelOverrides`; it writes the alias and sets the window explicitly with
  `CLAUDE_CODE_MAX_CONTEXT_TOKENS` (auto uses the smallest window among the available models, so no
  routing decision can overflow), and stale alias mappings in `modelOverrides` are removed.
  **Not a breaking change**: the gateway treats unknown model names as `auto`, so old configs keep
  working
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
- **Go module path** changed to `github.com/eomecon/xylem`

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
