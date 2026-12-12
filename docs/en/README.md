# Xylem Gateway

<p align="right">
  <a href="../../README.md"><img alt="简体中文" src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-%E2%86%92-6e7781?style=flat-square"></a>
  <img alt="English" src="https://img.shields.io/badge/English-%E2%9C%93-2f81f7?style=flat-square">
</p>

[![ci](https://github.com/eomecon/xylem/actions/workflows/ci.yml/badge.svg)](https://github.com/eomecon/xylem/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/eomecon/xylem)](https://github.com/eomecon/xylem/releases/latest)
[![agents](https://img.shields.io/badge/agents-5-2f81f7)](../guide/cli.md)
[![go](https://img.shields.io/badge/go-1.27%2B-blue)](../../go.mod)
[![license](https://img.shields.io/github/license/eomecon/xylem)](../../LICENSE)

One local endpoint for every model vendor. Claude Code, Codex CLI, OpenCode, omp, Hermes Agent and other agents connect directly (press Enter in the TUI to install or update);
the gateway handles protocol translation, model selection and upstream credentials, so clients only
know one address and vendor keys never leave your machine.

## Features

- **Three protocol entrypoints**: OpenAI Chat Completions, Anthropic Messages, OpenAI Responses (used by Codex CLI)
- **Agent status and one-key install**: `xylem agents` compares local versions with upstream (npm registry / GitHub Releases) and flags missing or outdated installs; press Enter in the TUI to run the official installer, then continue setup
- **Three ways to address a model**: `auto` selection, a concrete model name, or `provider:model` to pin a vendor
- **Observable**: records whether each request arrived, which model it hit, which client sent it, and how long it took
- **Operable**: a web console for vendors, models and routing; both vendors and models can be disabled individually
- **Single binary**: `xylem` is both gateway and CLI; static assets are embedded, no runtime dependencies
- **Bilingual**: CLI, console and logs support Chinese / English, following the system locale by default

Listens on `:10178` by default, console at `http://127.0.0.1:10178/ui/`. Adding a model asks for the
model name only — window, output, image support and the display name are filled in from the model table
(quality/cost/latency routing weights sit under “Advanced”, and can be left alone).

## Quick start

**1. Install**

```bash
# macOS / Linux (script from the official site)
curl -fsSL https://eomecon.com/xylem/install.sh | sh

# Pick a download source: github (default), gitee, gitcode; auto-selected by region
curl -fsSL https://eomecon.com/xylem/install.sh | sh -s -- --repo gitee
```

```powershell
# Windows (PowerShell; unpacks with the tar.exe shipped since Windows 10 1803)
irm https://eomecon.com/xylem/install.ps1 | iex
```

Installs to `/usr/local/bin` (or `~/.local/bin` when not writable). Use `XYLEM_VERSION=vX.Y.Z` to pin a version and `XYLEM_INSTALL_DIR` to change the target.

**2. Prepare config and start**

```bash
mkdir -p ~/.xylem && cp config/example.json ~/.xylem/config.json
chmod 600 ~/.xylem/config.json        # fill in vendor base_url and key
xylem serve                           # or xylem serve --addr :8080
```

**3. Connect an agent**

```bash
xylem tui                              # interactive: pick agent → pick model → write config
xylem setup --agent codex --model auto # non-interactive (--dry-run to preview)
xylem status                           # gateway status / models / current agent config
```

Write targets: Claude Code → `~/.claude/settings.json`; Codex CLI → `~/.codex/config.toml`.
Both are backed up to `*.bak-<timestamp>` first. Building from source: [docs/dev/development.md](../dev/development.md) (Chinese).

**(Optional) Docker one-command startup**

Clone the repo and run `make stable-docker` to build and start the production stack (gateway + SurrealDB):

```bash
git clone https://github.com/eomecon/xylem.git   # or the same path on gitcode.com / gitee.com
cd xylem
make stable-docker
```

`make stable-docker` auto-creates `.env`, builds the `xylem-gateway:stable` image and starts containers.
Gateway listens on `:10178`, SurrealDB on `:20202`. For local coding without touching production data, use
`make dev` (local binary, `:10179`, data in `~/.xylem-verify`). See [SurrealDB startup guide](../guide/surrealdb.md) (Chinese).

## Documentation

Docs are currently written in Chinese.

| Document | Contents |
|---|---|
| [Architecture](../design/architecture.md) | Data flow, layering, layout, generated files |
| [Protocols](../design/protocols.md) | Three entrypoints, request translation, SSE, auth status |
| [Routing](../design/routing.md) | Addressing modes, priority, fallback, disable switches |
| [Configuration](../guide/configuration.md) | `~/.xylem/config.json` fields, permissions, migration |
| [CLI](../guide/cli.md) | Subcommands, argument precedence, write locations |
| [Development](../dev/development.md) | Toolchain, build, adding routes, code conventions |
| [Release](../dev/release.md) | Versioning, tag flow, release notes |
| [Troubleshooting](../guide/troubleshooting.md) | Common issues and known pitfalls |
| [SurrealDB](../guide/surrealdb.md) | Docker Compose / local startup, config fields, auth, troubleshooting |

## Security boundary

- Only the three inference entrypoints verify a key (`Authorization: Bearer` or `X-Api-Key`)
- `/api/*`, `/ui/`, `/v1/models`, `/install`, `/download/xylem` are currently unauthenticated — **do not expose the gateway to the public internet**
- Stats live in memory (last 200 entries) and reset on restart

## Contributing

The repo ships agent conventions in [`AGENTS.md`](../../AGENTS.md) (imported by Claude Code via `CLAUDE.md`):
build commands, layering rules, verification checklist and known pitfalls. Implementation code is
standard Go; routes use the standard library `net/http` `ServeMux` and there is no code-generation
toolchain (`app/routes_gen.go` is produced by `go run ./tools/genroutes` from `routes/routes.json`).

## Release

Pushing a `v*` tag triggers Actions, cross-compiling darwin/linux/windows × amd64/arm64 into
`xylem_<os>_<arch>.tar.gz` plus `checksums.txt`. Full flow: [docs/release.md](../dev/release.md);
changes: [CHANGELOG.en.md](CHANGELOG.md).

## License

[MIT](../../LICENSE)
