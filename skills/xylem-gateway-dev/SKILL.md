---
name: xylem-gateway-dev
description: Use when editing xylem-gateway Go code, routes or console. Build chain and known traps.
---

# xylem-gateway-dev

Agent skill for this repo: the Go build chain and the traps that already caused real bugs here.
Read it before touching code, routes, or the console — it is the "what actually bites" companion
to `AGENTS.md` (which holds conventions; this holds failure modes).

## When to use

- Editing `internal/**/*.go`, `routes/routes.json`, or the generated `app/routes_gen.go`
- Editing `internal/web/public/index.html` (the `/ui/` console) and needing to verify real behavior
- Debugging: `model not found`, "deleting a model deleted the provider", provider list order changing
  on every refresh, "I changed the frontend but the browser still runs the old one"
- Working on the test suite: `references/containerized-e2e.md` has the e2e layers, the
  assertions and why each one exists, and the traps that cost an hour each

## Build truth chain

```
edit .go                → go build ./app        # no code generation step
edit routes/routes.json → make gen              # rewrites app/routes_gen.go
then                    → make fmt && make check && make build
```

- There is no language layer and no `xgo_autogen.go` any more: the `.go` you edit is the code that
  compiles. A build error always points at the real file and the real line.
- The only generated file is `app/routes_gen.go`. Hand-edit `routes/routes.json`, run `make gen`;
  `make check` fails when the two drift. `findRoot` keys off `go.mod`, so the tool runs from any
  subdirectory.
- `routes/routes.json` is validated before anything is written: the method must be a real HTTP verb,
  `path` must be rooted and free of spaces/`?`/`#`, `{param}` names must be unique, the handler must
  be an exported Go identifier, and method+path must not repeat.
- The Makefile does `unexport GOROOT`. If you call go by hand, `unset GOROOT` yourself or the build
  reports a version mismatch.

## Traps (each one already shipped as a bug)

**Secret masking can corrupt the source.** Editing a line that contains a call like
`maskKey(reg.PlatformKey)` can land in the file as the literal `***(reg.PlatformKey)`
(`invalid indirect of reg.PlatformKey`). Do not put such a call inside a struct literal:
build `cf` first, then assign `cf.APIKey = maskKey(reg.PlatformKey)` on its own line. After a
suspicious edit, `search_files` for `\*\*\*(` before building.

**Range over a map = random order.** `ModelRegistry.Providers` is `map[string]*ProviderConfig`.
Everything that turns the map into output must collect keys, `sort.Strings`, then read by key.
`configToFile` (`internal/core/config_api.go:181`) is the only such conversion point today —
`GET /api/config` and the console both render its slice, so an unsorted `range` there reshuffles the
provider list on every refresh (`ListProviders` being sorted is irrelevant: the console does not use it).
Verify with 5+ consecutive requests; one assertion cannot catch randomness. And a test needs several
iterations too (`TestConfigToFileSortsProviders`).

**Model names contain `/`.** Upstream ids look like `coding-zhipu/glm-5.3`. Do not use path params
(`DELETE /api/models/:provider/:name` — `%2F` splits wrong and yields
`model not found: provider=x model=<first segment>`), and do not join `provider/name` in the frontend
only to `split("/")` it again. Use `?provider=&name=` with `encodeURIComponent`
(`internal/httpapi/handlers.go:187`).

**Never reuse one `data-*` attribute for two scopes.** When the per-model Delete button also carried
`data-del-provider`, `closest("[data-del-provider]")` matched the model button first, so clicking
"delete model" ran the provider branch and wiped the whole provider (and its keys) from the config.
Model button: `data-del-model` + `data-model-provider`; provider button: `data-del-provider`
(`internal/web/public/index.html:1150`, `:1172`, dispatch at `:1725-1732`).

**A registry built without its config path cannot save.** `CurrentRegistry` (`internal/core/gateway.go:20`)
falls back to an empty registry when the config file is missing; if that struct is hand-built without
`configPath`, every write returns `rename .tmp: no such file or directory` — the console's first
"add provider" on a fresh install. Use `NewEmptyRegistry(path)` (`internal/core/registry.go:156`).
Check this whenever you touch config loading: a fresh `HOME` is the test.

**A stale binary in `$HOME` wins.** `xylem serve` may resolve to an older `~/xylem` copy whose
embedded `index.html` predates your edit — the browser then runs old JS against the new API. Start
with the repo's absolute path and confirm `/proc/<pid>/exe`. `--version` does not exist; compare
size/mtime/`/proc` instead. Do not `pkill -f "xylem serve --addr …"` (it kills the calling shell):
kill by PID and confirm with `ss -ltn`.

**During the XGo→Go migration, `${}` is the silent one.** XGo interpolated `${expr}` inside string
literals; Go keeps it literal, so code still compiles and only wrong output proves it. Converting
`internal/cli/agents.go` surfaced 11 sites in 9 shapes: 2 failed with "declared and not used"
(`dst := "${path}.bak-${ts}"`), the rest (`env.${k} = ${v}`, `base_url = '${base}'`) would have
written literally `${k}` into agent configs. When touching string building there, grep for `${` and
prefer `fmt.Sprintf`; keep a literal `${...}` only where the consumer expands it (Hermes
`key_env`). Related Go-vs-XGo differences the migration had to fix: XGo tolerated one package-level
unused import (`sync` in `router_health.go`), and `println` is Go's stderr builtin, not stdout —
install hints use `fmt.Println`.

**No autogen means test files see the real source.** The old failure mode (rename a constant in a
`.xgo`, then `go vet` reports `undefined` in the `*_test.go` because it compiled the previous
generated file) is gone. If you ever see `undefined` now, the constant really is missing.

**`AGENTS.md` is a protected file.** Editing it prompts the user for approval; a timeout is a
refusal and re-trying through terminal is forbidden. If the routing bullet there still describes
`routing.preference`, ask the user to approve the update instead of shipping docs that disagree.

**The auto alias is the value of `ANTHROPIC_MODEL` itself** (`cli.AutoAlias` = `xylem-auto-1.1`).
Do not borrow a native Claude model ID and rename it through `modelOverrides`/`modelPicker`: the
config then shows a name the user never picked, and Claude Code gives the alias a default window.
The window is `CLAUDE_CODE_MAX_CONTEXT_TOKENS`, and `WindowFor` resolves `auto` to the **smallest**
window among the routable models so no routing decision can overflow. Claude Code still logs one
`[claude-code:unrecognized_model]` line — expected, the gateway decides per request. Renaming the
alias is cross-cutting: `AutoAlias`/`legacyAutoAlias` (`agents.go`), `alias()` (`tui.go`), the
models map (`opencode.go`), `tui.confirm_auto` (`i18n.go`), the router comment, the console hint
plus its `index.html` translation-map key, `AGENTS.md`, `docs/design/routing.md`,
`docs/guide/troubleshooting.md`, both CHANGELOGs, and the tests.

## Intent selection and provider order

Selection is two steps, in this order:

1. `classifyIntent` (`internal/core/router_intent.go`) labels the turn `chat` / `code` /
   `reasoning` / `long`. Inputs are the request shape and the **last user message only** — `tools`
   present ⇒ `code`, ≥200KB of content ⇒ `long`, otherwise weighted keyword scores
   (`codeSignals` / `reasoningSignals`, strong = 3, weak = 1, ties go to `code`). Scanning the whole
   transcript would label every agent turn `code`, because their system prompts always carry code
   vocabulary. The result lands on `ChatRequest.Intent` (`json:"-"`, never client-settable),
   `RequestLog.Intent` and `StatsSnapshot.ByIntent`.
2. `scoreModel` (`internal/core/router_scorer.go`) ranks one provider's models:
   `band membership + costWeight*(1-normCost) + latencyWeight*(1-normLat) - errorRate*2`. Band
   membership dominates: a model below `best*(1-quality_band)` scores `-10+quality`, so a cheap weak
   model can never outscore a price-penalized strong one — purely additive scoring saturates and the
   cheap model wins every intent. Out-of-band candidates stay in the list (ranked by quality); never
   drop them, or a degraded pool becomes "no models available". Defaults live in
   `defaultIntentPolicy`; `routing.intent` overrides field by field.

Provider priority IS the `providers` array order, and it is the failover order too:
`mergeProviderOrder` (`registry.go`) builds `providerOrder`, `configToFile` writes providers in that
order, and `HandleWithFallback` walks it. A legacy `routing.preference_order` is merged once and then
dropped on save. `RoutingConfig` holds only `Intent`; `preference` / `strategy` / `fallback_chain`
and the console "Routing" page are gone — do not reintroduce a preference knob or per-intent model
tables. The providers page reorders by drag or `↑`/`↓` (`commitOrder` → `persistConfig`).

`rankModels` sorts stably, so the model array order is the tie-break and the console's per-model
`↑`/`↓` is therefore meaningful. `estimateContextLength` returns tokens (`chars/4`); comparing raw
characters made 128k models reject ~30k-token prompts.

### Failure-aware rerouting (`internal/core/fallback.go`)

`HandleWithFallback` and `StreamWithFallback` share one per-request `fallbackPolicy`:
`ClassifyFailure` maps an error onto `FallbackReason` (`rate_limited`, `quota_exceeded`,
`capacity`, `upstream_5xx`, `network` retryable; `client_error` not), the policy bounds reroutes
(`routing.fallback.max_reroutes`, default 2, pointer so an explicit 0 works), dedupes on
`provider/model`, and accumulates `ChatRequest.Fallback`, which lands in the ledger.

- A `client_error` (400/401/403/404/413/422, or `context.Canceled`) must return **immediately** —
  it used to walk every provider and burn quota on an answer that can never differ.
- When every candidate fails, return the **last upstream error verbatim**; `ErrStatus` now passes an
  `*UpstreamError` status through (429 stays 429), and `ErrorResponse` labels it `upstream_error`.
  Do not re-wrap it into a generic 500 — the client's retry depends on the status.
- Streaming: `streamVia` returns `delivered`; once a chunk reached the client the loop returns the
  error instead of trying the next provider (otherwise the client renders the answer twice). The
  entry points create the SSE writer **on the first chunk**, not before: `sse.New` commits 200, so
  an eager writer makes "return the upstream's 429" impossible for streamed requests.
- Account rotation inside one provider is a key-level retry, not a reroute: it does not consume
  the reroute budget. Cooldown ordering likewise only reorders.
- Token allowances (`daily_token_limit` / `monthly_token_limit`) are **estimates** counted from
  `stats.jsonl` (`budget.go`); nothing queries a vendor balance because no vendor exposes one.
  `preferWithinBudget` only reorders candidates — merging it into a drop would turn "over
  estimate" into "no available models".

**Cooldown state leaks between tests unless isolated.** `cooldownPath()` falls back to the real
`~/.xylem/cooldown.json`, so a test that 429s provider "primary" cools it for the *next* test (or
the user's gateway), which reads as "the 400 was answered by another provider". `core`'s
`TestMain` now sets `XYLEM_COOLDOWN`; any helper that loads a registry should `t.Setenv` its own
path. Same rule as `XYLEM_STATS`.

### Model cooldown ordering

`preferHealthy` (`router.go`) reorders one provider's candidates in four groups. Cooldown outranks
health: a cooling model is known-unusable right now, while a degraded one can still answer.

```text
healthyReady → degradedReady → healthyCooling → degradedCooling
```

Across providers, `cooldownAwareProviderOrder` (`router_cooldown.go`) is applied to the failover order
in both `HandleWithFallback` and `StreamWithFallback`: a provider whose **every enabled model** is
cooling down moves behind the ready ones (the configured order is kept inside each group), and when
**every provider is cooling** the original order is returned unchanged, so the request still attempts
the first provider and its real upstream error reaches the client instead of `no available models`.
An explicit `providerFilter` (`provider:model` / a provider ref) is never reordered, and a provider
with no enabled models is not treated as cooling. Cooldown only ever reorders — it never drops a
candidate.

Scores are auditable on purpose. `scoreBreakdown` returns a `ScoreBreakdown` (band_base, cost_term,
latency_term, health_penalty, inputs) that rides on `RouteDecision.Score`, then onto
`RequestLog.Score` and each ledger line. `GetStats` adds `intent_stats` (per intent requests, errors,
tokens_in/out, cached_in, score_samples, avg_score); keep `AddStatLocked` and the view converter in
sync or the console table silently drops a column. When adding a scoring term: put it in
`ScoreBreakdown`, add it to `b.Score`, and show it in the console's `scoreDetail` — otherwise the
tooltip no longer adds up to the total.

Tests: `TestClassifyIntent`, `TestIntentSelectionWeights`, `TestIntentPolicyOverride`,
`TestLongIntentRequiresWindow`, `TestProviderArrayOrderIsPriority`, `TestLegacyPreferenceOrderMigrates`,
`TestScoreBreakdownIsAuditable`, `TestStatsIntentNumerators`.

## Protocol bridge

**The Anthropic bridge must forward tools, block by block.** `anthropicTurn` used to run content
through `anthropicText` first, which flattens a block array into one string and returns nil — every
`tool_use` / `tool_result` vanished, upstream never saw `tools`, and DeepSeek then wrote the call as
prose (`<|DSML|> invoke name="Bash">`), which Claude Code printed instead of running Bash. Dispatch on
the first byte (`"` = JSON string, `[` = block array), map `tools` to
`{type:"function",function:{name,description,parameters}}` and `tool_choice` `auto/any/tool/none` to
`auto/required/{…}/none`, and turn upstream `tool_calls` back into `tool_use` blocks with
`stop_reason: tool_use`. Tests: `TestAnthropicToolsAndToolResults`,
`TestV1MessagesForwardsToolsUpstream`.

**Reasoning is part of the message, not noise.** Upstream `reasoning_content` (and Anthropic `thinking`
blocks) belong in `core.Message.ReasoningContent`: reasoning providers want it echoed on the next
assistant turn, and when the budget is spent thinking the reply is `content:""` +
`finish_reason:length` — drop the reasoning and the client shows an empty answer (`max_tokens=60`
against deepseek returned `content:[]`). Return it as a `text` block when there is no visible text and
no tool call, and keep `stop_reason: max_tokens`; never fabricate `thinking` blocks, they need a
provider signature. Forward `reasoning_content` upstream only when non-empty.

**Both upstream kinds must forward tools, not just the OpenAI one.** `chatVia` picks
`ToolChatClient.ChatWithTools` when the client implements it, and `AnthropicChatClient` originally did
not — so the same tool worked against an OpenAI-compatible upstream and vanished against an Anthropic
one (`Chat(ctx, model, messages, …)` sends role+content only). When adding an upstream client,
implement `ChatWithTools` even if the plain `Chat` looks sufficient: remap tools to
`{name, description, input_schema}`, `tool_choice` back to `{type:auto|any|none|tool}`,
`tool_calls`↔`tool_use`, `role=tool`↔`tool_result` (merged into the neighbouring user turn, tool_result
first), and normalize `stop_reason` to `stop` / `length` / `tool_calls`.

**End-to-end checks must use the binary that is actually listening.** `~/.claude/settings.json` sets
`ANTHROPIC_BASE_URL`, and that setting beats the env var of the shell you launched `claude` from —
pointing `ANTHROPIC_BASE_URL` at a debug port silently kept talking to the old process on 10178 (an old
binary with the tools bug, so the fix "did not work"). Rebuild, restart the process on the configured
port, confirm that PID owns `:10178`, then run `claude -p "…" --allowedTools Bash`.

## Development workflow

Work goes through **Issue → branch → PR**, not straight onto `main`. The full procedure is
`docs/dev/workflow.md`; `AGENTS.md` has the short version for agents.

- An **Issue** records what is being solved and, just as importantly, what is explicitly *not*
  being solved. That "not doing" section is the most valuable part of an issue: it stops scope
  creep and tells later readers that something was left out on purpose.
- **One Issue, one branch**: `fix/short-desc`, `feat/short-desc`.
- A **PR** records why the change was made and how it was verified. "How it was verified" means
  the real output, not "tested".
- **Issue and PR bodies go through a file** (`gh issue create --body-file`, `gh pr create
  --body-file`), never inline: they contain code blocks and indentation that inline quoting
  mangles. Same reason as `git commit -F`.
- **Use the existing labels** — `feature` `bug` `refactor` `ci` `build` `docs` `chore` (same
  names as `.github/release.yml`, so the changelog categorisation works) plus `needs-design`.
  A made-up label lands in "其他变更".
- **Releasing is a separate step.** No tag, no version bump, no CHANGELOG rewrite in a
  feature PR.

## Push

The HTTPS remote cannot push changes to `.github/workflows/` — the OAuth token has no
`workflow` scope, and GitHub refuses the push. The machine now resolves GitHub URLs to SSH
globally:

```
url.git@github.com:.insteadof https://github.com/
```

So `git push`, `git pull` and `gh repo clone` all go over SSH (`ssh -T git@github.com` →
`Hi eomecon!`), and a plain `git push origin main` handles workflow changes. **Do not
remember a special push URL** — and do not try to widen the token's scopes; the SSH path
covers it.

If the rule is ever missing, `git config --global url.git@github.com:.insteadOf
https://github.com/` restores it.

## Verification

```bash
make check                            # must include "routes ok (N)"
curl -s localhost:10178/api/config    # provider order identical across 5 runs
```

### The three test layers

| layer | command | where it runs | what it covers |
|---|---|---|---|
| unit | `make check` | **CI**, every push | routes manifest, build, vet, test, gofmt |
| end-to-end | `make e2e` | **locally**, on demand | the gateway in containers against a mock upstream |
| agent | `E2E_AGENT=claude make e2e` | **locally**, after a feature lands | the whole chain: upstream → gateway → a real agent |
| dependencies | `make vuln` | **locally**, on demand | govulncheck |

**CI runs only the unit layer, and the other two must not be added back.** The e2e tests build
images and start containers — slow and heavyweight for every push — and podman needs
`aardvark-dns` for name resolution on its own networks, which no runner is guaranteed to have.
govulncheck pulls its toolchain from the network on every run, so it fails for reasons that have
nothing to do with the change under test. The point of keeping them out: a red CI has to mean
"my change broke something". A check that can fail for external reasons destroys that signal.

The e2e assertions, and why each one exists, are in `references/containerized-e2e.md`.

### The end-to-end tests run in containers, and the agent goes in too

`make e2e` starts the gateway, a mock upstream and the assertion client on a private container
network. An agent under test (`E2E_AGENT=claude`) runs in a container as well: an agent on the
host is the one thing a host-side test cannot isolate, because it writes its own settings and
session state. The point is that `~/.claude` on the host must not change during a test run, and
there is an assertion for exactly that.

The mock upstream (`tools/mock-upstream`) is deliberate: the tests assert on the gateway, not on
a third party, so they stay deterministic and cost no quota. A real upstream is a separate mode
(`E2E_MODE=real`) that requires the credentials to be passed in explicitly, so no quota is ever
spent by accident.

Two traps that cost an hour each:

- The runtime is picked by **capability, not by presence**. Podman without `aardvark-dns` starts
  containers that cannot resolve each other by name, and the failure looks like a broken gateway
  rather than a missing package. `runtime_usable` checks the helper; `CONTAINER_RUNTIME` forces
  one.
- `make vuln` must pin `GOTOOLCHAIN`. The default "auto" downloads the oldest toolchain that can
  build govulncheck (1.26.x) and then analyses the project with that older one, failing with
  "package requires newer Go version go1.27". The Makefile pins it to `go env GOVERSION`.

Then exercise the UI for real: open `http://127.0.0.1:10178/ui/?t=<timestamp>`, click the actual
control, and read the request URL it sends. A toast is not evidence — `provider deleted` when you
meant `model deleted` is exactly how the attribute bug looked.

Pick a port that is actually free before starting: `ss -ltn | grep :<port>`. On this machine
18123 is ClickHouse — curling it returns a ClickHouse auth error, which reads like a gateway bug.
Prefer ports you have just verified with `ss`, and smoke-test each config-path fix twice: once with
an empty `HOME`, once with a deliberately corrupt `~/.xylem/config.json` (the load-failure fallback
must not let the next save overwrite providers it could not parse — the broken file is copied to
`config.json.broken-<unix>` first).

## Release

Feature work and releases are separate commits: `feat(...)` never carries a CHANGELOG rewrite, a
version bump, a tag, or a push (AGENTS.md). When the user explicitly says commit+push+release:

**版本号是四段式 `MAJOR.MINOR.PATCH.BUILD`**（如 `v2.1.1.0`）：前三段按 SemVer，第四段是「构建段」，
留给不值得单独发版的改动（依赖升级、CI、文档、代码整理）。自上而下判断：MAJOR 只给不兼容改动，
MINOR 给新增的用户可见能力，PATCH 给改变结果的修复，前三段都不动才动 BUILD。**一次发布只进一段。**
完整规则见 `docs/dev/release.md`。

1. `feat(scope)!: …` for the work (CHANGELOG untouched), then promote `## [未发布]` /
   `## [Unreleased]` to `## [X.Y.Z.W] - <date>` plus a one-line theme and commit
   `chore(release): vX.Y.Z.W`. Removing a config field (e.g. `routing.preference`) is breaking →
   `!` in the feature commit and a MAJOR bump.
2. `git tag -a vX.Y.Z.W -m "vX.Y.Z.W: <theme>"`, push branch, push tag.
3. `.github/workflows/release.yml` builds the six tarballs + `checksums.txt` and creates the
   GitHub release itself; poll `gh run list --workflow release.yml`, then replace the body:
   `gh release edit vX.Y.Z.W --notes-file <file>` with the six-section template
   (`.github/RELEASE_NOTES_TEMPLATE.md`).
4. Verify the artifact, not just the release page: in a scratch dir outside the repo
   `gh release download vX.Y.Z.W -R eomecon/xylem-gateway --pattern 'checksums.txt' --pattern
   'xylem_linux_amd64.tar.gz'` (without `-R` it fails: not a git repo), `sha256sum -c`, then run
   `./xylem version`; `XYLEM_VERSION=vX.Y.Z.W XYLEM_INSTALL_DIR=<scratch>/inst bash scripts/install.sh`
   exercises the real install path.

## Shared primitives (use these, do not re-implement)

- **`internal/fsx.WriteFileAtomic(path, data, perm)`** is the only way config, agent settings and the
  self-updater write files: temp file + rename, parent dir 0700, temp removed on failure. Three copies
  of this used to exist (`core.writeConfigAtomic`, `cli.writeAtomic`, an inline block in
  `cli.saveConfigLanguage`) and the legacy `config.jsonl` migration wrote non-atomically.
- **`internal/sse.New(w)` / `Send` / `SendEvent` / `Done`** frames both streaming entries: headers,
  marshal+write+flush, `[DONE]`. A missing `Flush` is invisible to tests that read the whole body, so
  neither entry sets those headers itself any more.
- **`core.clientRules`** is the UA→client table behind `DetectClient`; add a client by adding a rule,
  not a `case`. Order is significant (product tokens before generic SDK tokens).

When tempted to copy one of these three, extend the shared package instead: the copies drifted in
mode/dir permissions and in which headers got flushed.

## Data safety

- Back up `~/.xylem/config.json` (`cp -a`) before any write you did not plan; when restoring an
  emptied config, refill `providers` only and keep the current `routing`.
- Never commit, print, or put into fixtures a real `api_key`; use `"***"` / `[REDACTED]`.
- Do not `git commit` on your own initiative — that instruction comes from the user.
- **Any test package that drives the HTTP handlers must set `XYLEM_STATS` in `TestMain`.** `core` had
  it; `protocol` and `httpapi` did not, so every `go test ./...` appended fixture requests (empty
  source/client, `openai-gpt`/`gpt-4o`) to the real `~/.xylem/stats.jsonl` — 49 junk rows accumulated
  in one day before anyone noticed. When adding handler-level tests in a new package, copy
  `testmain_test.go`; after a full run, `wc -l` the real ledger twice to prove it did not grow.
- **The database is authoritative for config, device tokens and toolkit bodies** (`config` /
  `auth_token` / `toolkit_skill`). Files are mirrors and import sources; `stats.jsonl` stays a file
  ledger (high-frequency append). Every DB path must degrade to files so the gateway still boots.
- **`toolkit/` is one `<name>.xskill` per skill** (`--- xylem-skill v1 ---`, JSON header,
  `--- body ---`, `:::section id= title= when= always` fences). `catalog.json` and
  `<name>/SKILL.md` are gone; `readToolkitDir` still accepts the old shape for un-migrated
  checkouts, but nothing writes it. `toolkit/router/` (a `{{catalog}}` template) and
  `toolkit/scripts/` are not skills — they stay outside the catalog on purpose.
- **Migrate with `xylem toolkit convert <dir> [--write] [--prune]`**, dry run by default. The
  toolkit subcommand sets `DisableFlagParsing`, otherwise cobra rejects `--write` before
  `RunToolkit` sees it. `Render(Parse(x)) == x` for converted files, so the on-disk hash and
  the catalog hash agree; hand-written fixtures that are not normalized will fail the
  single-skill hash check — hash the file, not the render.
- **`?section=` is deliberately not wired yet.** `Skill.Select(ids...)` exists and the format
  carries per-section hashes; the endpoint waits until something actually needs it. Do not
  build a console section tree before the endpoint.
- **Includes are `[source!]skill#section`, one level only.** `!` cannot appear in a skill name,
  section id or git URL, so a typo is unambiguous. Fetching is a `Resolver` passed by the
  caller — the format package has no network code. Expanded sections are `Derived` (Render
  refuses to write them back) and carry `Source`; a same-id collision with different content
  is an error, never a silent overwrite.
- **`POST /api/toolkit/sync` imports even when git fails.** A read-only mount is a normal
  deployment, so clone/pull failures become `warnings` and the import still runs — otherwise
  a container can never pick up a toolkit change made on the host.
- **`cmd | tail -n` swallows the exit code.** `docker compose build … 2>&1 | tail -3 && docker compose
  up -d` tests `tail` (always 0), so a failed build still recreates the container with the *old* image —
  symptom is "I changed the Dockerfile and nothing changed". Use `set -o pipefail`, or verify the new
  layers with `docker history <img> | head` (your new `COPY` line missing means it never landed).

## Never re-send a failing command unchanged

When the harness reports `repeated_exact_failure_warning` / `3rd consecutive identical call`, you
are looping — read the warning, do not send the same command again. Three recurring shapes:

- **Background start rejected**: `&` inside a foreground `terminal` call is refused; re-sending does
  not help. Use `terminal(command=..., background=true, notify_on_complete=false)`.
- **Re-confirming read-only commands**: `git status` / `ps aux | grep` / `cat <file>` — take the
  result and move on. Re-running to "double check" changes nothing.
- **Reading back a write**: `write_file` / `patch` already return `verified: true`; do not `cat` the
  file back. If a value must be asserted, do it once (`jq '.routing'`), not repeatedly.

Rule of thumb: if neither the arguments, the context, nor the expected result changed, do not send
it. A failed command gets new arguments, a different tool, a different path, or a question to the
user — "try once more" is not an option.
