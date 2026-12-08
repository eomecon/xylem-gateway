# Containerised end-to-end tests

`scripts/e2e.sh` runs the gateway, an upstream and the assertions inside containers on a
private network. Nothing touches the host's `~/.claude` or `~/.xylem`, and no real upstream is
reached unless the run is told to.

## Layers

| command | what it adds |
|---|---|
| `make e2e` | gateway + mock upstream + assertions |
| `E2E_AGENT=claude make e2e` | plus a real Claude Code in a container |
| `E2E_MODE=real … make e2e` | a real upstream instead of the mock |

## What runs, in order

1. pick a runtime by **capability** (see the trap below), then check it can actually do the job
2. validate the mode: `E2E_MODE=real` requires `E2E_UPSTREAM_URL`, `E2E_UPSTREAM_KEY` and
   `E2E_UPSTREAM_MODEL`; missing any of them exits with code 2 so no quota is spent by accident
3. create the container network (removing leftovers first)
4. build the images: the gateway and the mock upstream are static binaries in a distroless base,
   the tester image adds curl
5. write the gateway config into the container's own volume
6. start the mock upstream (mock mode only)
7. start the gateway and wait for it to answer
8. run the assertions

## The assertions, and why each one exists

| assertion | what it protects |
|---|---|
| the answer reaches the client | the gateway actually forwards, and the body is not mangled |
| stream frames present, and a terminator | `stream: true` produces real SSE frames and closes properly |
| **first-token latency** | see below |
| the host's agent config is untouched | a host-side agent run would rewrite `~/.claude/settings.json`; the container must not |
| the host's ledger is untouched | the container writes its own volume, not the host's `~/.xylem/stats.jsonl` |
| the agent got the upstream's answer | the whole chain works: upstream → gateway → agent |

### The first-token latency assertion

This is the one that catches a regression nobody notices by reading the code. The mock upstream
sleeps two seconds before it emits its first chunk. The assertion then requires that the client
sees the first frame **with content** at around two seconds, and that it arrives before the
complete answer. A buffered implementation — one that waits for the whole upstream response and
then replays it as frames — passes every other assertion and fails this one.

Measured: first frame 2006ms, whole answer 2609ms.

**Measure by content, not by timing the headers.** `curl -w '%{time_starttransfer}'` on an SSE
response reports when the headers arrived, which is immediately — the header flush would hide the
upstream's delay entirely. `tools/streamprobe` reads frames and decides when real content
appeared.

## The agent runs in a container too

An agent on the host is the one thing a host-side test cannot isolate: it writes its own
`~/.claude/settings.json` and keeps session state. Inside a container its HOME is the
container's own directory.

Two details that matter:

- **It runs as the calling user** (`--user UID:GID`, and the image builds a user with the same
  uid/gid). The files it writes are then owned by the caller on the host, so the cleanup needs
  no `sudo`. Running it as root leaves root-owned files behind that `rm` cannot remove.
- **Its settings name the gateway's alias**, `xylem-auto-1.1`, not the upstream's model name.
  The agent sends whatever model it was given and the gateway routes it; handing the agent a
  model name it does not know makes it complain before it ever sends the request.

The assertion checks that the upstream's answer came back through the agent. In mock mode that
means the mock's marker text; against a real upstream the text is not predictable, so the
assertion only requires that the agent came back with something.

## Traps

### The runtime is picked by capability, not by presence

Podman delegates DNS on its own networks to `aardvark-dns`, a separate package. Without it the
containers start but cannot resolve each other by name, and the test fails with a misleading
"the gateway did not come up" while the real problem is a missing package. Some distributions
ship podman without it — Deepin does.

`runtime_usable` in `test/e2e/runtime.sh` therefore checks that podman has the helper and that
`podman info` answers, and that `docker info` answers for docker. If podman is not usable the
script falls back to docker. `CONTAINER_RUNTIME=podman|docker` forces one.

### `make vuln` must pin GOTOOLCHAIN

With the default "auto", `go` downloads the oldest toolchain that can build govulncheck
(1.26.x) and then analyses the project with that older one, failing with "package requires
newer Go version go1.27". The Makefile pins it to the toolchain the project is actually built
with:

```make
GOTOOLCHAIN="go$$(go env GOVERSION | sed 's/^go//')" \
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```

### Makefile continuation lines

`make help` greps `^## `, so a continuation line written as `##` shows up in the help output as
its own entry. Use `#` for continuation lines.

## Environment

| variable | meaning |
|---|---|
| `CONTAINER_RUNTIME` | force `podman` or `docker` |
| `E2E_MODE` | `mock` (default) or `real` |
| `E2E_UPSTREAM_URL` / `_KEY` / `_MODEL` / `_TYPE` | required for `real` mode |
| `E2E_AGENT` | `claude` or `codex` — also runs an agent in a container |
| `E2E_KEEP` | keep the containers after the run, for debugging |
| `E2E_SKIP_BUILD` | reuse the existing image |

The API key is only ever passed through the environment; it never lands in the repository, in a
fixture, or in a log.

## Not in CI

The e2e tests and `make vuln` are run on the development machine, not in CI. The reasoning is in
`SKILL.md` under "The three test layers".
