# AGENTS.md

Project conventions for AI coding agents (Codex CLI / Claude Code / Cursor). **Read this before changing code.**

## Install the xgo-dev skill first (required)

All implementation code here is [XGo](https://github.com/goplus/xgo) (`.xgo` + yap Classfile). Load the
official practice skill [eomecon/xgo-dev](https://github.com/eomecon/xgo-dev) before writing code, and
follow it instead of forcing Go habits onto XGo:

```bash
# Recommended: install via the skills CLI (Claude Code / Cursor)
npx skills add eomecon/xgo-dev -g -a claude-code
npx skills add eomecon/xgo-dev -g -a cursor

# Manual
git clone https://github.com/eomecon/xgo-dev.git
mkdir -p ~/.claude/skills && cp -R xgo-dev/skills/xgo-dev ~/.claude/skills/xgo-dev
```

The skill covers Mini Spec, Classfile (yap / cobra / gsh / spx), Domain Text Literals
(json / tpl / regexp backtick tags), LLGo (`c"` / `py"`, requires `-llgo`), XGo 1.8 syntax
(`for..in`, autoclosure, autolambda) and agentic workflows.

**Three rules that matter for this repo** (hard constraints from the skill):

- yap is a Classfile: the file name is the route; never write `package main` / `func main` in `.yap`
- `.yap` only parses and calls a handler; business logic lives in `.xgo`
- Domain Text backtick tags are not LLGo `c"` / `py"`; this repo does not need `-llgo`

## Repo skill: `skills/xylem-gateway-dev`

`skills/xylem-gateway-dev/SKILL.md` is this repo's own agent skill: the build truth chain plus the
failure modes that already shipped as bugs here (stale `xgo_autogen.go` passing `go build`, map-order
shuffling in `/api/config`, `/` inside model names, a reused `data-*` attribute deleting a whole
provider, an old `~/xylem` binary serving old JS). Install it like `xgo-dev`
(`npx skills add eomecon/xylem-gateway`) or just read the file before you start.

## What this project is

A local AI routing gateway. It exposes three entrypoints — OpenAI `POST /v1/chat/completions`,
Anthropic `POST /v1/messages`, OpenAI Responses `POST /v1/responses` — and routes each request to a
real upstream by `auto` selection, model name, or `provider:model`. Ships a Linear-style console
(`/ui/`) and the `xylem` CLI (TUI to pick an agent and model, then write config).

Stack: **XGo (yap Classfile + `.xgo`) plus Go ecosystem libraries**. Default port `10178`.

## Layout and layering

```
app/                  yap app package: main.yap + route .yap files (generated, do not edit)
routes/routes.json    single source of truth for routes
tools/genroutes/      route generator, Go stdlib only (--check for CI)
internal/core/        domain: registry, routing, upstream client, stats, config
internal/protocol/    protocol layer: Anthropic / Responses ↔ internal Chat
internal/httpapi/     HTTP adapters: one net/http handler per route
internal/install/     distribution: install script template (assets/install.sh) + binary download
internal/web/         console assets (public/, embedded via go:embed)
internal/cli/         command implementations (cobra subcommands + bubbletea TUI)
app/commands.xgo      cobra command tree and main()
```

Rules:

- Implementation code is `.xgo`; `.go` is limited to `xgo_autogen.go` (generated) and `*_test.go`
- Never put domain logic in `.yap`; a `.yap` file only calls one handler
- Dependencies point one way: `app(commands) → internal/cli`, `httpapi → protocol/core/install/web`; no reverse imports

## Build / run / test

```bash
unset GOROOT                       # local gvm sets a stale GOROOT; must clear it

xgo build -o xylem ./app           # single binary: gateway + CLI (-o is required, app is a directory)
go build ./... && go test ./...    # compile + unit tests (including generated code)
go vet ./...

# or via the Makefile, which already unsets GOROOT: make help
make build                         # same build, version stamped from git describe
make check                         # routes --check + go build/vet/test, failures match CI
make autogen                       # refresh every xgo_autogen.go after editing .xgo
make dev                           # rebuild ./xylem on every .xgo change
make snapshot                      # cross-compile the six release tarballs into dist/

./xylem serve                      # start gateway on :10178, console at /ui/
./xylem tui                        # TUI: pick agent → pick model → write config
./xylem status                     # gateway status / models / current agent config
```

**After changing any `.xgo`, rerun `xgo build <pkg>`** to refresh `xgo_autogen.go`; otherwise `go build`
compiles stale code. Packages: `./internal/core ./internal/protocol ./internal/httpapi
./internal/install ./internal/web ./internal/cli`, then `xgo build -o xylem ./app`.

## Code conventions (pure XGo)

- All code comments are written in English; user-facing text goes through `internal/i18n` (`T` / `Tf`)
- String building uses `"${a} = ${b}"`, not `fmt.Sprintf` (except width/precision formatting)
- Prefer `[1,2,3]` / `{"k": v}` literals, but keep explicit forms where outer type inference matters
  (struct fields, nested `map[string]any`)
- **Do not** replace `if err != nil` with `!`: library code must return errors; `!` means panic
- Do not rewrite `for _, x := range` as `for..in` unless value semantics are clear (`for v in xs` binds a **value**)
- Use existing error types: `core.BadRequestError{Message: ...}` / `core.NotFoundError{...}`; status codes come from `core.ErrStatus`

## Adding or changing a route

1. Edit `routes/routes.json` (the only entry point): `file` is the yap file name, `handler` a function in `internal/httpapi`
2. Implement the handler in `internal/httpapi/handlers.xgo` (`func(w http.ResponseWriter, r *http.Request[, params...])`)
3. Run `make gen` (`go run ./tools/genroutes`) to regenerate `app/`
4. Routes with path parameters declare `params: ["name"]`; the generator expands `this.Context.Param("name")`
5. The generator validates the manifest before writing: `file` must be a bare name inside `app/` ending in
   `.yap` (no paths, no `main.yap`), `handler` must be an exported Go identifier, and two routes may not
   collapse onto the same handler type (`#` is stripped, so `x_#name.yap` collides with `x_name.yap`).
   `--check` runs the same validation, so a bad manifest fails in CI rather than at `xgo build`

Verified behavior: yap **only registers `.yap` files in the package directory** — subdirectories, symlinks
and a `yap/` folder do not work. That is why the whole app lives in the `app/` package.

## Smart selection (`auto`) conventions

- Exactly three addressing modes: `auto` (or an empty `model`), `model`, and `provider:model`
  (`internal/core/router.xgo` `parseModelRef`). **Any** name that matches neither a configured model nor
  a configured provider is treated as `auto` — that is deliberate: agents may pin their own alias and
  still get smart selection, so a request must never 400 just because its model name is unknown
- The reserved alias is `xylem-auto-1.1` (`cli.AutoAlias`). It is what `xylem setup` / `xylem tui`
  write when the user picks smart selection, and it lives in `internal/cli/agents.xgo`
  (`Agent.Alias`), `internal/cli/tui.xgo` (`(*tui).alias`), and `internal/cli/opencode.xgo` (the
  `models` map entry). Claude Code does not know the alias, so the window it assumes would be a
  default (1m, far too big); `WindowFor` therefore resolves `auto` to the **smallest** known window
  among the routable models and `claudeApply` writes it as `CLAUDE_CODE_MAX_CONTEXT_TOKENS`. Never
  borrow a native Anthropic model ID (`modelOverrides`/`modelPicker`) to fake a window — that hides
  the real name from `xylem status`. `claudeApply` deletes leftover `modelOverrides` entries that
  point at the alias (`legacyAutoAlias` = `xylem-v1`)
- Claude Code prints one `unrecognized model` line on startup for the alias. It is expected: the
  gateway decides per request, so no native ID is both honest and accurate. Do not "fix" it by
  renaming the alias or resurrecting `modelOverrides`
- Selection is intent-based, in two steps: `classifyIntent` (`router_intent.xgo`) labels a turn
  chat/code/reasoning/long from its shape and LAST user message only, then `scoreBreakdown`
  (`router_scorer.xgo`) applies a quality band plus cost/latency weights (defaults per intent,
  overridable via `routing.intent`). Scores are recorded per request (`RequestLog.Score` +
  `intent_stats`) so a pick can be audited. There is no `routing.preference`/`routing.strategy`
  knob and no intent-specific model table any more — do not reintroduce one; tune the band/weights
  instead. Provider order IS the `providers` array order (priority and failover), while model array
  order only breaks score ties. If the ranking changes, update `docs/design/routing.md` in the same
  commit
- Renaming the alias is a cross-cutting edit — registry/router comments, the three CLI defaults above,
  i18n (`tui.confirm_auto`, `tui.auto_label`), the console hint in `internal/web/public/index.html`,
  `docs/design/routing.md`, `docs/guide/troubleshooting.md`, and the tests that use `xylem-auto-1.1`
  (`internal/cli/agents_test.go`, `internal/core/gateway_test.go`, `stats_test.go`,
  `internal/protocol/responses_test.go`, `internal/httpapi/stream_test.go`). Old configs keep working
  because unknown names degrade to `auto`, so it is **not** a breaking change — say that explicitly
  in the CHANGELOG
- Stats keep both sides of the decision (`requested` vs the routed `model`) — never collapse them, or
  the console can no longer show that `auto` was in play

## Adding an agent

Every agent entry in `internal/cli/agents.xgo` must declare **both** how to configure it and how to
install/update it. An entry without an install method is incomplete and must not be merged.

Required fields on `Agent`:

| Field | Purpose |
|---|---|
| `ConfigAt` / `Current` / `Apply` | config file path, current model/base, writer (idempotent, `.bak` backup, `DryRun`) |
| `Detect` | installed version, used for the `✓` badge and version comparison |
| `Latest` | upstream latest version: npm registry (`registry.npmjs.org/<pkg>/latest` → `version`) or GitHub releases (`api.github.com/repos/<o>/<r>/releases/latest` → `tag_name`) |
| `Install` | per-OS install command, see below |

Install commands (Unix: `sh -c "curl -fsSL <url> | bash|sh"`, Windows: `powershell -Command "irm <url>.ps1 | iex"`):

| Agent | Linux / macOS / WSL | Windows |
|---|---|---|
| Claude Code | `curl -fsSL https://claude.ai/install.sh \| bash` | `irm https://claude.ai/install.ps1 \| iex` |
| Codex CLI | `curl -fsSL https://chatgpt.com/codex/install.sh \| sh` | `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 \| iex"` |
| OpenCode | `curl -fsSL https://opencode.ai/v2/install \| bash` | no CLI installer — show `https://opencode.ai/docs/#desktop` (desktop app) |
| omp | `curl -fsSL https://omp.sh/install \| sh` | `irm https://omp.sh/install.ps1 \| iex` |
| Hermes Agent | `curl -fsSL https://hermes-agent.nousresearch.com/install.sh \| bash` | `iex (irm https://hermes-agent.nousresearch.com/install.ps1)` |

Special cases:

- **Hermes Agent** keeps settings in `$HERMES_HOME/config.yaml` (default `~/.hermes`) and secrets in
  `$HERMES_HOME/.env`. Never rewrite `config.yaml`; go through `hermes config set <key> <value>`.
  The gateway is a named provider `providers.xylem` (`api`, `key_env: XYLEM_GATEWAY_KEY`,
  `extra_headers.User-Agent: hermes-agent`) plus `model.provider=xylem`, `model.base_url`,
  `model.default`, `model.api_mode=chat_completions`. The UA override is what lets the gateway
  attribute requests to Hermes Agent in stats — do not drop it.

TUI behavior that must keep working:

- agent list shows `✗ 未安装` or `↑ vX.Y.Z 可更新` next to the installed version
- `Enter` on a missing/outdated agent runs the install command (`tea.ExecProcess`, terminal released to
  the installer), then re-detects and continues to model selection; failures stay on the list with the error
- `xylem agents` prints the same status; `xylem agents --install <id> [--dry-run]` runs it headless

Verification: `xylem agents` badges match reality, and a pty run shows the badge and install hint
(`scripts/pty_probe.py --cmd ./xylem --args tui`).

## Config and data

- Config: `~/.xylem/config.json` (dir 0700 / file 0600); `AI_GATEWAY_CONFIG` overrides the path
- A legacy in-repo `config.json` is migrated on first load (the old file is kept)
- The config file holds platform and vendor keys: **never commit, print, log, or copy into test fixtures**
- `GET /api/config` masks keys; if a saved value is still the mask, the original key is preserved

## Verification checklist (run after every change)

```bash
go run ./tools/genroutes --check           # routes manifest matches generated files
go build ./... && go test ./...
curl -s localhost:10178/health             # {"status":"ok"}
curl -s -H "Authorization: Bearer $XYLEM_API_KEY" localhost:10178/v1/models
curl -s -o /dev/null -w "%{http_code}\n" localhost:10178/ui/
```

When touching agent integration, also verify:

- Agent install/update: `xylem agents` shows `✗ 未安装` / `↑ vX.Y.Z 可更新`; `xylem agents --install <id> --dry-run` prints the command without running it
- Claude Code: `claude -p "reply with exactly: ok"`
- Codex CLI: `codex exec "reply with exactly: ok"` (goes through `/v1/responses`)
- `GET /api/stats` shows the calls, with `client` recognized as Claude Code / Codex CLI

## Release

```bash
# 1) Update CHANGELOG.md and docs/en/CHANGELOG.md
# 2) git commit
# 3) Tag to trigger .github/workflows/release.yml
git tag -a vX.Y.Z -m "vX.Y.Z: <theme>" && git push origin main && git push origin vX.Y.Z
gh release edit vX.Y.Z --notes-file /tmp/notes.md     # six-section template
```

SemVer. Note template: `.github/RELEASE_NOTES_TEMPLATE.md`; auto-categorization: `.github/release.yml`.

## Known pitfalls

1. **GOROOT**: the shell exports `GOROOT=.../go1.27.1`; without `unset GOROOT` the build reports a version mismatch
2. **`xgo build ./app` without `-o`** → `build output "app" already exists and is a directory`
3. **Codex caches the old provider**: after editing `~/.codex/config.toml`, a TUI error
   `model provider ... is no longer configured` means the resident app-server holds stale state;
   run `pkill -f 'codex app-server'` and reopen
4. **Claude Code model name**: `ANTHROPIC_MODEL` carries the alias (`xylem-auto-1.1`) — never a
   borrowed Anthropic ID plus `modelOverrides`, that hides the real name and gives the alias a
   default window. The window is set with `CLAUDE_CODE_MAX_CONTEXT_TOKENS`; the gateway treats the
   unknown alias as `auto`
5. **Release CDN delay**: for 1–2 minutes after publishing, `releases/latest/download/...` may still serve the previous version
6. **Never `pkill` the gateway from inside the gateway process**: use `kill <pid>` or an external process manager

## Commit conventions

**Format**: `type(scope): 中文短句` — the title is Chinese, imperative, one line, no trailing period.
Multi-line bodies are written to a file and committed with `git commit -F <file>`; never inline
`-m "…"` with quotes or newlines.

**Type** — choose what the diff actually does, not what sounds most important:

| type | use when |
|---|---|
| `feat` | a new user-visible capability or endpoint exists after the commit |
| `fix` | an input that previously produced the wrong result now produces the right one |
| `refactor` | structure changes, behavior and tests unchanged |
| `docs` / `ci` / `build` | documentation only / `.github/` workflows / Makefile, deps, toolchain |
| `chore` | everything else (release bookkeeping, version bumps, cleanups with no behavior) |

Add `!` after the type (or a `BREAKING CHANGE:` footer) **only** when an existing contract breaks —
config field removed/renamed, CLI flag changed, wire format changed. A new optional field is not a break.

**Scope** — one lowercase word for the touched area, reuse the existing vocabulary rather than invent:
`ui` `routing` `router` `protocol` `budget` `window` `guard` `cache` `cli` `tui` `agents` `install`
`i18n` `config` `docs` `build`. Omit the scope instead of inventing a vague one.

**Body** — blank line after the title, then:

1. One or two sentences on **why**: the failure, limitation, or motive that the diff does not show.
   Skip it when the title already says everything.
2. One `- ` bullet per independent change, each saying what changed and its effect.
3. Quantitative claims carry their evidence: measured numbers, sample counts, thresholds.

Do not restate the diff, list touched files, or write a changelog paragraph — `git show --stat` has
the files, and CHANGELOG.md has the release prose.

**Split rule** — one commit per reason-to-revert. Two unrelated concerns never share a commit; a doc
line that describes the same change may ride along. If a message needs "and also", split it.

**Gates before `git commit`**:

- `make check` passes (routes `--check`, `go build`, `go vet`, `go test`) — or the body states what
  was not run and why
- no `config.json` and no vendor key is staged; `git status` shows only the intended paths
- regenerated files (`xgo_autogen.go`, `app/*.yap`) are consistent with their sources — run
  `make autogen` / `make gen` first, never commit a stale generated file
- no debug leftovers (`fmt.Println`, `/tmp` paths, commented-out blocks)

**Never** in a feature commit: `git push`, a version bump, a tag, or a CHANGELOG rewrite. Pushing and
releasing are separate, explicit instructions from the user.
