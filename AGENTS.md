# AGENTS.md

Project conventions for AI coding agents (Codex CLI / Claude Code / Cursor). **Read this before changing code.**

## Language

Plain Go 1.27+, no language extensions: every source file is `.go`, and `gofmt` / `go vet` /
`go test` are the whole toolchain. Routes use the standard library `http.ServeMux` (Go 1.22
`METHOD /path/{param}` patterns, parameters via `r.PathValue`), so there is no web framework.

The project migrated off XGo (2026-12) because the language layer was doing almost nothing here:
35 of 36 files parsed as Go unchanged, and the only real syntax uses were `${}` interpolation
(now `fmt.Sprintf`) and one `for x in` loop. Do not add a language extension back.

## Repo skill: `skills/xylem-gateway-dev`

`skills/xylem-gateway-dev/SKILL.md` is this repo's own agent skill: the build truth chain plus the
failure modes that already shipped as bugs here (stale generated route table, map-order shuffling in
`/api/config`, `/` inside model names, a reused `data-*` attribute deleting a whole provider, an old
`~/xylem` binary serving old JS). Read the file before you start.

## What this project is

A local AI routing gateway. It exposes three entrypoints — OpenAI `POST /v1/chat/completions`,
Anthropic `POST /v1/messages`, OpenAI Responses `POST /v1/responses` — and routes each request to a
real upstream by `auto` selection, model name, or `provider:model`. Ships a Linear-style console
(`/ui/`) and the `xylem` CLI (TUI to pick an agent and model, then write config).

Stack: **Go 1.27+ (stdlib `net/http`, `go:embed`) plus a few ecosystem libraries** (`cobra`, `bubbletea`). Default port `10178`.

## Layout and layering

```
app/                  entry package: main, commands.go, serve.go, routes_gen.go (generated, do not edit)
routes/routes.json    single source of truth for routes
tools/genroutes/      route generator, Go stdlib only (--check for CI)
internal/core/        domain: registry, routing, upstream client, stats, config
internal/protocol/    protocol layer: Anthropic / Responses ↔ internal Chat
internal/httpapi/     HTTP adapters: one net/http handler per route
internal/install/     distribution: install script template (assets/install.sh) + binary download
internal/web/         console assets (public/, embedded via go:embed)
internal/cli/         command implementations (cobra subcommands + bubbletea TUI)
app/commands.go       cobra command tree and main()
```

Rules:

- Every source file is `.go`; there are no `.xgo` / `.yap` files left
- Never put domain logic in `app/routes_gen.go`; it only registers handlers
- Dependencies point one way: `app(commands) → internal/cli`, `httpapi → protocol/core/install/web`; no reverse imports

## Build / run / test

```bash
unset GOROOT                       # local gvm sets a stale GOROOT; must clear it

go build -o xylem ./app            # single binary: gateway + CLI (-o is required, app is a directory)
go build ./... && go test ./...    # compile + unit tests
go vet ./... && test -z "$(gofmt -l .)"   # vet + formatting gate

# or via the Makefile, which already unsets GOROOT: make help
make build                         # same build, version stamped from git describe
make check                         # routes --check + go build/vet/test, failures match CI
make gen                           # regenerate app/routes_gen.go after editing routes/routes.json
make dev                           # rebuild ./xylem on every .go change
make snapshot                      # cross-compile the six release tarballs into dist/
make e2e                           # containerised end-to-end tests (mock upstream); add
                                   # E2E_AGENT=claude to put a real agent in a container too
make vuln                          # govulncheck; GOTOOLCHAIN is pinned inside the target

./xylem serve                      # start gateway on :10178, console at /ui/
./xylem tui                        # TUI: pick agent → pick model → write config
./xylem status                     # gateway status / models / current agent config
```

**No regeneration step for code**: edit `.go`, run `go build`. The only generated file is
`app/routes_gen.go`, refreshed by `make gen` when `routes/routes.json` changes (`make check` fails
if it drifts).

## Code conventions

- All code comments are written in English; user-facing text goes through `internal/i18n` (`T` / `Tf`)
- String building uses `fmt.Sprintf` (or `+` for plain concatenation). A literal `${...}` that must
  reach the output unchanged (e.g. Hermes' `key_env` reference) is written as a plain string
- Errors are returned, never panicked on, in library code; `panic` only for impossible states
- Use existing error types: `core.BadRequestError{Message: ...}` / `core.NotFoundError{...}`; status codes come from `core.ErrStatus`
- Run `gofmt` before committing; CI rejects unformatted files

## Adding or changing a route

1. Edit `routes/routes.json` (the only entry point): `method`, `path` (`/api/providers/{name}` with
   `{param}` segments), `handler` (function in `internal/httpapi`), `desc`
2. Implement the handler in `internal/httpapi/handlers.go`
   (`func(w http.ResponseWriter, r *http.Request[, params...])`; path parameters are appended in the
   order they appear in `path`)
3. Run `make gen` (`go run ./tools/genroutes`) to regenerate `app/routes_gen.go`
4. The generator validates the manifest before writing: the method must be a real HTTP verb, `path`
   must be rooted and free of spaces/`?`/`#`, parameters must be `{name}` and unique, the handler must
   be an exported Go identifier, and the same method+path may not appear twice. `--check` runs the
   same validation, so a bad manifest fails in CI, not at runtime

## Smart selection (`auto`) conventions

- Exactly three addressing modes: `auto` (or an empty `model`), `model`, and `provider:model`
  (`internal/core/router.go` `parseModelRef`). **Any** name that matches neither a configured model nor
  a configured provider is treated as `auto` — that is deliberate: agents may pin their own alias and
  still get smart selection, so a request must never 400 just because its model name is unknown
- The reserved alias is `xylem-auto-1.1` (`cli.AutoAlias`). It is what `xylem setup` / `xylem tui`
  write when the user picks smart selection, and it lives in `internal/cli/agents.go`
  (`Agent.Alias`), `internal/cli/tui.go` (`(*tui).alias`), and `internal/cli/opencode.go` (the
  `models` map entry). Claude Code does not know the alias, so the window it assumes would be a
  default (1m, far too big); `WindowFor` therefore resolves `auto` to the **smallest** known window
  among the routable models and `claudeApply` writes it as `CLAUDE_CODE_MAX_CONTEXT_TOKENS`. Never
  borrow a native Anthropic model ID (`modelOverrides`/`modelPicker`) to fake a window — that hides
  the real name from `xylem status`. `claudeApply` deletes leftover `modelOverrides` entries that
  point at the alias (`legacyAutoAlias` = `xylem-v1`)
- Claude Code prints one `unrecognized model` line on startup for the alias. It is expected: the
  gateway decides per request, so no native ID is both honest and accurate. Do not "fix" it by
  renaming the alias or resurrecting `modelOverrides`
- Selection is intent-based, in two steps: `classifyIntent` (`router_intent.go`) labels a turn
  chat/code/reasoning/long from its shape and LAST user message only, then `scoreBreakdown`
  (`router_scorer.go`) applies a quality band plus cost/latency weights (defaults per intent,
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
- **Streaming is real, and the three frame formats are contracts.** `stream: true` means the gateway
  asks the upstream for SSE and relays it chunk by chunk (`internal/core/stream.go` parses the two
  upstream dialects into `core.Chunk`; `internal/protocol/stream.go` writes the three client
  dialects). Do not "simplify" it back to buffering the whole answer — that is what it replaced, and
  the first-token latency is the whole point. A provider without streaming support must **fall back**
  to the one-shot path and replay the answer as frames, never fail the turn. Tool-call `arguments`
  arrive in fragments and are passed through as-is: the client concatenates them per index, so
  parsing them early breaks the tool call. After the first chunk has been delivered a failure must
  **not** fail over to the next provider — the client already saw part of the answer, and replaying
  it would duplicate the text.
- **The end-to-end tests run in containers, and the agent goes in too.** `make e2e` starts the
  gateway, a mock upstream and the assertion client on a private container network. An agent under
  test (`E2E_AGENT=claude`) runs in a container as well: an agent on the host is the one thing a
  host-side test cannot isolate, because it writes its own settings and session state. Keep it that
  way — the point is that `~/.claude` on the host must not change during a test run, and there is an
  assertion for exactly that. The mock upstream (`tools/mock-upstream`) is deliberate: the tests
  assert on the gateway, not on a third party, so they stay deterministic and cost no quota. A real
  upstream is a separate mode (`E2E_MODE=real`) that requires the credentials to be passed in
  explicitly, so no quota is ever spent by accident.
- **CI runs only the deterministic layer.** `make check` (routes --check, build, vet, test,
  gofmt) is what CI does. The containerised end-to-end tests and the vulnerability scan
  (`make vuln`) are **not** in CI and must not be added back: the e2e tests build images and
  start containers, which is slow and heavyweight for every push, and they need a DNS helper
  (aardvark-dns) that podman depends on and no runner is guaranteed to have; govulncheck pulls
  its toolchain from the network on every run, so it fails for reasons that have nothing to do
  with the change under test. The point of keeping them out is that a red CI has to mean "my
  change broke something" — a check that can fail for external reasons destroys that signal.
  After a feature lands, run `E2E_AGENT=claude make e2e` locally.

## Adding an agent

Every agent entry in `internal/cli/agents.go` must declare **both** how to configure it and how to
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
# 1) Rename [未发布]/[Unreleased] to the new version section (add the date), both files
# 2) git commit
# 3) Tag to trigger .github/workflows/release.yml
git tag -a vX.Y.Z.W -m "vX.Y.Z.W: <theme>" && git push origin main && git push origin vX.Y.Z.W
gh release edit vX.Y.Z.W --notes-file /tmp/notes.md     # six-section template
```

The CHANGELOG **entries** are written in the feature PR (into the `[未发布]` / `[Unreleased]`
section); releasing only renames that section. Rewriting the CHANGELOG at release time loses
the specifics — after a few PRs the tier numbers and thresholds are gone, and the entries
degrade into restating PR titles. Writing a version section inside the feature PR is also
wrong: the version is not decided yet (it follows the four-part rule below).

Versioning is **four-part** `MAJOR.MINOR.PATCH.BUILD` (e.g. `v2.1.1.0`), not plain SemVer:
the first three segments follow SemVer, and the fourth is a build segment that absorbs
changes which do not deserve their own release (dependency bumps, CI, docs, refactors).
Decide top-down — MAJOR only for breaking changes, MINOR for new user-visible capability,
PATCH for a fix that changes a result, BUILD only when the first three stay put. Never
advance two segments in one release, and never release the same four numbers twice.

Full rule with examples: `docs/dev/release.md`.
Note template: `.github/RELEASE_NOTES_TEMPLATE.md`; auto-categorization: `.github/release.yml`.

## Known pitfalls

1. **GOROOT**: the shell exports `GOROOT=.../go1.27.1`; without `unset GOROOT` the build reports a version mismatch
2. **`go build ./app` without `-o`** → `build output "app" already exists and is a directory`
3. **Codex caches the old provider**: after editing `~/.codex/config.toml`, a TUI error
   `model provider ... is no longer configured` means the resident app-server holds stale state;
   run `pkill -f 'codex app-server'` and reopen
4. **Claude Code model name**: `ANTHROPIC_MODEL` carries the alias (`xylem-auto-1.1`) — never a
   borrowed Anthropic ID plus `modelOverrides`, that hides the real name and gives the alias a
   default window. The window is set with `CLAUDE_CODE_MAX_CONTEXT_TOKENS`; the gateway treats the
   unknown alias as `auto`
5. **Release CDN delay**: for 1–2 minutes after publishing, `releases/latest/download/...` may still serve the previous version
6. **Never `pkill` the gateway from inside the gateway process**: use `kill <pid>` or an external process manager
7. **`GOTOOLCHAIN` must be pinned for `make vuln`**: the default "auto" downloads the oldest
   toolchain that can build govulncheck (1.26.x) and analyses the project with that older one,
   which fails with "package requires newer Go version go1.27". The Makefile pins it to
   `go env GOVERSION`
8. **`make help` breaks on `##` continuation lines**: the help target greps `^## `, so a
   continuation written as `##` shows up as its own entry. Use `#` for continuation lines

## Development workflow

**Work goes through Issue → branch → PR, not straight onto `main`.** The full procedure is
`docs/dev/workflow.md` — read it before starting a non-trivial change.

The short version: an **Issue** records what is being solved and, just as importantly, what is
explicitly *not* being solved; a **branch** carries one Issue's work; a **PR** records why the
change was made and how it was verified; **release** is a separate step on its own.

| when | do |
|---|---|
| a task with a clear boundary | open an Issue (现象 / 期望 / 范围 / 验收), claim it in a comment, branch off `main` |
| the boundary is unclear | open an Issue labelled `needs-design` and ask the questions — do not start coding |
| the branch is ready to be read as a whole | open a PR, fill in 做了什么 / 为什么 / 怎么验的 / 影响面 |
| a one-line fix (typo, obvious doc polish) | skip the Issue; branch + PR, say "无关联 issue" |
| the PR needs a decision | stop and wait: merging, releasing, and any change to an Issue's scope |
| the user said "提交" | commit; without it, leave the changes in the working tree |

Never merge, never release, and never silently widen an Issue's scope. Use the existing labels
(`feature` `bug` `refactor` `ci` `build` `docs` `chore`, plus `needs-design`) — `release.yml`
categorises the changelog by them, and a made-up label lands in "其他变更".

Write Issue and PR bodies **to a file** (`--body-file`), never inline: they contain code blocks
and indentation that inline quoting mangles. Same reason as `git commit -F`.

**Push with the ordinary command.** This machine resolves GitHub URLs to SSH globally
(`url.git@github.com:.insteadOf https://github.com/`), so `git push origin <branch>` works
even for `.github/workflows/` changes — the HTTPS OAuth token lacks `workflow` scope and
GitHub rejects those pushes. Do not reach for a special push URL, and do not try to widen
the token's scopes.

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
- the generated route table (`app/routes_gen.go`) matches `routes/routes.json` — `make gen` first,
  never commit a stale generated file
- no debug leftovers (`fmt.Println`, `/tmp` paths, commented-out blocks)

**Never** in a feature commit: `git push`, a version bump, or a tag. Pushing and
releasing are separate, explicit instructions from the user. The CHANGELOG entry *is* part of
the feature commit — written into the `[未发布]` section, not into a version section.
