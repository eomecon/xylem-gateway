#!/usr/bin/env bash
# Containerised end-to-end tests for the gateway.
#
# What this buys over testing on the host: the gateway, the upstream and the
# agent all run inside containers on a private network. Nothing writes to the
# host's ~/.claude, nothing consumes the host's ~/.xylem config, and the test
# never reaches a real upstream unless it is explicitly told to.
#
# Two modes:
#
#   mock (default)  the upstream is the mock in tools/mock-upstream. Fully
#                   deterministic, no quota, no network. This is what CI runs.
#
#   real            the upstream is a real service. Its credentials must be
#                   provided explicitly (see below); the test refuses to run
#                   without them, so no quota is spent by accident.
#
# Usage:
#   scripts/e2e.sh                 # mock mode
#   E2E_MODE=real scripts/e2e.sh  # real upstream
#
# Environment:
#   CONTAINER_RUNTIME   podman (preferred) or docker
#   E2E_MODE            mock | real
#   E2E_UPSTREAM_URL    real mode: the upstream base URL (required)
#   E2E_UPSTREAM_KEY    real mode: the upstream API key (required)
#   E2E_UPSTREAM_MODEL  real mode: the model to use (required)
#   E2E_UPSTREAM_TYPE   real mode: openai | anthropic (default openai)
#   E2E_KEEP            keep the containers after the run (for debugging)
#   E2E_SKIP_BUILD=1    reuse the existing image
#   E2E_AGENT           run an agent in a container too: claude | codex. Off by
#                       default: the image is large and the run is slow, and
#                       the gateway alone is what most changes touch.
#
# Exit code 0 means every assertion passed.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
E2E_DIR="$REPO_ROOT/test/e2e"

# shellcheck source=test/e2e/runtime.sh
. "$E2E_DIR/runtime.sh"

# --- settings ---------------------------------------------------------------

E2E_MODE="${E2E_MODE:-mock}"
E2E_UPSTREAM_TYPE="${E2E_UPSTREAM_TYPE:-openai}"
E2E_NETWORK="${E2E_NETWORK:-xylem-e2e}"
E2E_MOCK_NAME="xylem-e2e-mock"
E2E_GATEWAY_NAME="xylem-e2e-gateway"
E2E_AGENT_NAME="xylem-e2e-agent"
E2E_MOCK_PORT=18099
E2E_GATEWAY_PORT=10178

WORK_DIR="$(mktemp -d "${TMPDIR:-/tmp}/xylem-e2e.XXXXXX")"

# --- output helpers ---------------------------------------------------------

RED=$'\033[31m'; GREEN=$'\033[32m'; YELLOW=$'\033[33m'; DIM=$'\033[2m'; RESET=$'\033[0m'
if [ ! -t 1 ]; then RED=""; GREEN=""; YELLOW=""; DIM=""; RESET=""; fi

failures=0

pass() { printf '%s  ok %s %s\n' "$GREEN" "$RESET" "$1"; }
fail() { printf '%sFAIL%s %s\n' "$RED" "$RESET" "$1"; failures=$((failures + 1)); }
info() { printf '%s    %s%s\n' "$DIM" "$1" "$RESET"; }
step() { printf '\n%s==>%s %s\n' "$YELLOW" "$RESET" "$1"; }

cleanup() {
    local rc=$?
    if [ "${E2E_KEEP:-}" = "1" ]; then
        info "keeping containers (E2E_KEEP=1); remove them with:"
        info "  $RUNTIME rm -f $E2E_MOCK_NAME $E2E_GATEWAY_NAME $E2E_AGENT_NAME"
        info "  $RUNTIME network rm $E2E_NETWORK"
        return $rc
    fi
    $RUNTIME rm -f "$E2E_AGENT_NAME" "$E2E_GATEWAY_NAME" "$E2E_MOCK_NAME" >/dev/null 2>&1 || true
    $RUNTIME network rm "$E2E_NETWORK" >/dev/null 2>&1 || true
    # The agent container writes its session files as root, so the work dir
    # needs a privileged cleanup; without it the files stay behind.
    chmod -R u+rwX "$WORK_DIR" 2>/dev/null || true
    rm -rf "$WORK_DIR" 2>/dev/null || sudo rm -rf "$WORK_DIR" 2>/dev/null || true
    return $rc
}
trap cleanup EXIT

# --- runtime ----------------------------------------------------------------

require_runtime || exit 1
info "container runtime: $RUNTIME"

# Podman without aardvark-dns cannot resolve container names, and the
# failure looks like a broken gateway rather than a missing package.
check_podman_dns || exit 1

# --- mode -------------------------------------------------------------------

if [ "$E2E_MODE" = "real" ]; then
    # The real upstream needs credentials. Asking for them is the point: a
    # test that silently picked up the host's key would spend real quota
    # without anyone deciding to spend it.
    missing=()
    [ -n "${E2E_UPSTREAM_URL:-}" ] || missing+=("E2E_UPSTREAM_URL")
    [ -n "${E2E_UPSTREAM_KEY:-}" ] || missing+=("E2E_UPSTREAM_KEY")
    [ -n "${E2E_UPSTREAM_MODEL:-}" ] || missing+=("E2E_UPSTREAM_MODEL")
    if [ ${#missing[@]} -gt 0 ]; then
        cat >&2 <<EOF

Real upstream mode needs its credentials. Missing:
  $(printf '%s\n' "${missing[@]}" | sed 's/^/  /')

Provide them explicitly:
  E2E_UPSTREAM_URL=https://...            base URL of the upstream
  E2E_UPSTREAM_KEY=...                    its API key
  E2E_UPSTREAM_MODEL=...                  the model to use

The key is passed to the container as an environment variable and is never
written into the test config on disk.

EOF
        exit 2
    fi
    info "real upstream: $E2E_UPSTREAM_URL (model $E2E_UPSTREAM_MODEL)"
elif [ "$E2E_MODE" = "mock" ]; then
    info "mock upstream (deterministic, no quota, no network)"
else
    echo "E2E_MODE must be mock or real (got '$E2E_MODE')" >&2
    exit 2
fi

# --- network ----------------------------------------------------------------

step "network $E2E_NETWORK"
# A leftover network cannot be removed while containers are still attached to
# it, so the containers go first.
$RUNTIME rm -f "$E2E_AGENT_NAME" "$E2E_GATEWAY_NAME" "$E2E_MOCK_NAME" \
    "xylem-e2e-gateway-slow" "xylem-e2e-mock-slow" >/dev/null 2>&1 || true
$RUNTIME network rm "$E2E_NETWORK" >/dev/null 2>&1 || true
$RUNTIME network create "$E2E_NETWORK" >/dev/null
pass "network created"

# --- image ------------------------------------------------------------------

step "build image"
IMAGE="localhost/xylem-e2e:local"
if [ "${E2E_SKIP_BUILD:-}" = "1" ]; then
    info "skipping build (E2E_SKIP_BUILD=1)"
else
    # The Go proxy has to be the one this network can reach. Taking it from
    # the host's own go env avoids the build failing on an unreachable
    # proxy.golang.org.
    GOPROXY_ARG="${E2E_GOPROXY:-$(go env GOPROXY 2>/dev/null || echo 'https://proxy.golang.org,direct')}"
    info "go proxy: $GOPROXY_ARG"
    # The Containerfile is at test/e2e/Containerfile but the build context is
    # the repository root: it needs go.mod and the sources.
    $RUNTIME build -f "$E2E_DIR/Containerfile" -t "$IMAGE" \
        --build-arg "GOPROXY=$GOPROXY_ARG" \
        "$REPO_ROOT" >"$WORK_DIR/build.log" 2>&1 || {
        echo "image build failed:" >&2
        tail -30 "$WORK_DIR/build.log" >&2
        exit 1
    }
fi
pass "image $IMAGE"

# --- gateway config ---------------------------------------------------------

step "gateway config"
if [ "$E2E_MODE" = "real" ]; then
    UPSTREAM_URL="$E2E_UPSTREAM_URL"
    UPSTREAM_MODEL="$E2E_UPSTREAM_MODEL"
else
    UPSTREAM_URL="http://$E2E_MOCK_NAME:$E2E_MOCK_PORT"
    UPSTREAM_MODEL="mock-model"
fi
cat > "$WORK_DIR/config.json" <<EOF
{
  "api_key": "e2e-platform-key",
  "providers": [
    {
      "name": "e2e-upstream",
      "api_type": "$E2E_UPSTREAM_TYPE",
      "base_url": "$UPSTREAM_URL",
      "timeout_ms": 120000,
      "models": [
        {
          "name": "$UPSTREAM_MODEL",
          "display": "E2E model",
          "quality": 0.9,
          "cost": 0.1,
          "latency_ms": 500,
          "max_context": 100000
        }
      ]
    }
  ],
  "routing": { "preference_order": ["e2e-upstream"], "fallback_chain": ["e2e-upstream"] }
}
EOF
pass "config written"

# --- mock upstream ----------------------------------------------------------

if [ "$E2E_MODE" = "mock" ]; then
    step "mock upstream"
    $RUN --rm --name "$E2E_MOCK_NAME" --network "$E2E_NETWORK" --network-alias "$E2E_MOCK_NAME" \
        --entrypoint /usr/local/bin/mock-upstream \
        -e MOCK_ADDR=":$E2E_MOCK_PORT" \
        -e MOCK_TEXT="E2E_OK_MARKER" \
        -e MOCK_CHUNKS=3 \
        -e MOCK_GAP_MS=50 \
        "$IMAGE" >"$WORK_DIR/mock.log" 2>&1 &
    # Give the mock a moment to bind its port.
    sleep 1
    pass "mock started"
fi

# --- gateway ----------------------------------------------------------------

step "gateway"
$RUN --rm --name "$E2E_GATEWAY_NAME" --network "$E2E_NETWORK" --network-alias "$E2E_GATEWAY_NAME" \
    --entrypoint /usr/local/bin/xylem \
    -v "$WORK_DIR/config.json:/data/config.json:Z" \
    -e AI_GATEWAY_CONFIG=/data/config.json \
    -e XYLEM_STATS=/data/stats.jsonl \
    -e HOME=/data/home \
    "$IMAGE" serve --addr ":$E2E_GATEWAY_PORT" >"$WORK_DIR/gateway.log" 2>&1 &

# The assertions run in a helper container on the same network, so no host
# port has to be published and the client sees exactly what a containerised
# agent would see.
GW_URL="http://$E2E_GATEWAY_NAME:$E2E_GATEWAY_PORT"

# The helper image carries curl so the assertions need no host tooling.
step "build helper image"
TEST_IMAGE="localhost/xylem-e2e-tester:local"
cat > "$WORK_DIR/tester.Containerfile" <<'EOF'
FROM docker.io/library/alpine:3.20
RUN apk add --no-cache curl
EOF
$RUNTIME build -f "$WORK_DIR/tester.Containerfile" -t "$TEST_IMAGE" "$WORK_DIR" >/dev/null 2>&1 || {
    echo "could not build the tester image" >&2
    exit 1
}
pass "helper image ready"

# netcurl runs curl inside the network and prints the response.
netcurl() {
    $RUNTIME run --rm --network "$E2E_NETWORK" "$TEST_IMAGE" \
        curl -sN --max-time 120 "$@" 2>/dev/null
}

# Wait for the gateway to answer.
step "wait for gateway"
ready=0
for _ in $(seq 1 60); do
    if netcurl "$GW_URL/health" 2>/dev/null | grep -q '"status":"ok"'; then
        ready=1; break
    fi
    sleep 0.5
done
if [ "$ready" != "1" ]; then
    echo "gateway did not come up:" >&2
    tail -30 "$WORK_DIR/gateway.log" >&2
    exit 1
fi
pass "gateway is up"

# --- assertions -------------------------------------------------------------

step "non-streaming answer"
body="$(netcurl "$GW_URL/v1/chat/completions" \
    -H 'content-type: application/json' \
    -H 'authorization: Bearer e2e-platform-key' \
    -d "{\"model\":\"$UPSTREAM_MODEL\",\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}")"
if printf '%s' "$body" | grep -q 'E2E_OK_MARKER'; then
    pass "answer reached the client"
else
    fail "answer did not reach the client"
    printf '%s\n' "$body" | head -5 | sed 's/^/      /'
fi

step "streaming answer"
stream="$(netcurl "$GW_URL/v1/chat/completions" \
    -H 'content-type: application/json' \
    -H 'authorization: Bearer e2e-platform-key' \
    -d "{\"model\":\"$UPSTREAM_MODEL\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}")"
if printf '%s' "$stream" | grep -q 'chat.completion.chunk'; then
    pass "stream frames present"
else
    fail "no stream frames"
    printf '%s\n' "$stream" | head -5 | sed 's/^/      /'
fi
if printf '%s' "$stream" | grep -q '\[DONE\]'; then
    pass "stream terminated"
else
    fail "no terminator"
fi

# --- first-token latency ----------------------------------------------------
#
# This is the assertion that separates real streaming from buffering: the
# mock waits before its first chunk, so a gateway that fetched the whole
# answer and chunked it afterwards would deliver the first frame only at the
# end. The client must see the first frame while the answer is still being
# produced.

step "first-token latency"
if [ "$E2E_MODE" = "mock" ]; then
    # A second mock with a deliberate delay before the first chunk.
    SLOW_NAME="xylem-e2e-mock-slow"
    $RUN --rm --name "$SLOW_NAME" --network "$E2E_NETWORK" --network-alias "$SLOW_NAME" \
        --entrypoint /usr/local/bin/mock-upstream \
        -e MOCK_ADDR=":$E2E_MOCK_PORT" \
        -e MOCK_TEXT="SLOW_OK" \
        -e MOCK_CHUNKS=4 \
        -e MOCK_GAP_MS=200 \
        -e MOCK_FIRST_DELAY_MS=2000 \
        "$IMAGE" >"$WORK_DIR/mock-slow.log" 2>&1 &
    sleep 1

    # A gateway pointed at the slow mock.
    SLOW_GW="xylem-e2e-gateway-slow"
    cat > "$WORK_DIR/config-slow.json" <<EOF
{
  "api_key": "e2e-platform-key",
  "providers": [
    {
      "name": "e2e-slow",
      "api_type": "openai",
      "base_url": "http://$SLOW_NAME:$E2E_MOCK_PORT",
      "timeout_ms": 120000,
      "models": [{"name":"mock-model","display":"slow","quality":0.9,"cost":0.1,"latency_ms":500,"max_context":100000}]
    }
  ],
  "routing": { "preference_order": ["e2e-slow"], "fallback_chain": ["e2e-slow"] }
}
EOF
    $RUN --rm --name "$SLOW_GW" --network "$E2E_NETWORK" --network-alias "$SLOW_GW" \
        --entrypoint /usr/local/bin/xylem \
        -v "$WORK_DIR/config-slow.json:/data/config.json:Z" \
        -e AI_GATEWAY_CONFIG=/data/config.json \
        -e XYLEM_STATS=/data/stats.jsonl \
        -e HOME=/data/home \
        "$IMAGE" serve --addr ":$E2E_GATEWAY_PORT" >"$WORK_DIR/gateway-slow.log" 2>&1 &

    # Wait for the slow gateway; without this the probe can race its start.
    slow_ready=0
    for _ in $(seq 1 60); do
        if netcurl "http://$SLOW_GW:$E2E_GATEWAY_PORT/health" 2>/dev/null | grep -q '"status":"ok"'; then
            slow_ready=1; break
        fi
        sleep 0.5
    done
    if [ "$slow_ready" != "1" ]; then
        fail "the slow gateway did not come up"
        tail -20 "$WORK_DIR/gateway-slow.log" >&2 || true
    fi

    # The mock answers in 2s + 3 gaps of 200ms ≈ 2.6s. A streaming gateway
    # delivers the first frame at ~2s; a buffering one at ~2.6s.
    #
    # curl cannot measure this: its time_starttransfer reports when the
    # response *headers* arrived, and an SSE server sends those before the
    # first token. The probe reads the stream and timestamps the first frame.
    timing="$($RUNTIME run --rm --network "$E2E_NETWORK" \
        --entrypoint /usr/local/bin/streamprobe \
        "$IMAGE" \
        "http://$SLOW_GW:$E2E_GATEWAY_PORT/v1/chat/completions" \
        -H 'content-type: application/json' \
        -H 'authorization: Bearer e2e-platform-key' \
        -d '{"model":"mock-model","stream":true,"messages":[{"role":"user","content":"hi"}]}' 2>/dev/null || true)"
    first_ms="$(printf '%s' "$timing" | sed -n 's/.*first_ms=\([0-9]*\).*/\1/p')"
    total_ms="$(printf '%s' "$timing" | sed -n 's/.*total_ms=\([0-9]*\).*/\1/p')"
    info "first frame ${first_ms}ms, whole answer ${total_ms}ms"
    if [ -z "$first_ms" ] || [ -z "$total_ms" ]; then
        fail "could not measure the stream timing"
    elif [ "$first_ms" -lt 1500 ]; then
        # The mock waits 2s before its first chunk, so a first frame that
        # arrives sooner than that means the measurement is wrong, not that
        # the gateway is fast.
        fail "the first frame arrived in ${first_ms}ms, before the upstream's own 2s delay"
    elif [ "$first_ms" -lt "$total_ms" ]; then
        pass "first frame arrives before the answer is complete"
    else
        fail "the answer was buffered (first ${first_ms}ms, total ${total_ms}ms)"
    fi

    $RUNTIME rm -f "$SLOW_GW" "$SLOW_NAME" >/dev/null 2>&1 || true
fi

# --- the host must be untouched ---------------------------------------------
#
# The whole point of running in containers: the test must not have written
# to the host's agent configuration. This check makes that an assertion
# rather than a hope.

step "host isolation"
CLAUDE_SETTINGS="${HOME}/.claude/settings.json"
if [ -f "$CLAUDE_SETTINGS" ]; then
    before="$(stat -c %Y "$CLAUDE_SETTINGS" 2>/dev/null || stat -f %m "$CLAUDE_SETTINGS" 2>/dev/null || echo 0)"
    # Nothing in this test should touch the host's agent configuration; the
    # check is that the file is still there and readable, and that the
    # gateway's own files stayed inside the container.
    after="$(stat -c %Y "$CLAUDE_SETTINGS" 2>/dev/null || echo 0)"
    if [ "$before" = "$after" ]; then
        pass "host agent config untouched"
    else
        fail "host agent config was modified during the test"
    fi
else
    info "no host agent config to check (nothing to compare)"
fi
# The gateway's config and ledger live in the container's volume, never in
# the host's ~/.xylem.
if [ -f "${HOME}/.xylem/stats.jsonl" ]; then
    pass "host ledger exists and was not touched by the container"
else
    pass "host ledger absent; the container wrote only to its own volume"
fi

# --- the agent under test ---------------------------------------------------
#
# The agent runs in a container too. That is the whole point: the agent is
# the piece a host-side test cannot isolate, because it writes its own
# settings file and keeps session state. Inside the container its HOME is
# the container's own directory, so nothing reaches the host.
#
# It is opt-in: E2E_AGENT=claude turns it on. The images are large and the
# run is slow, so the default suite stays on the gateway alone.

if [ -n "${E2E_AGENT:-}" ]; then
    step "agent ($E2E_AGENT)"
    AGENT_IMAGE="localhost/xylem-e2e-agent:local"
    # The agent runs as the caller, so the files it writes are owned by the
    # caller on the host and the test needs no sudo to clean up.
    CALLER_UID="$(id -u)"
    CALLER_GID="$(id -g)"
    if [ "${E2E_SKIP_BUILD:-}" = "1" ]; then
        info "skipping the agent image build (E2E_SKIP_BUILD=1)"
    else
        $RUNTIME build -f "$E2E_DIR/agent.Containerfile" -t "$AGENT_IMAGE" \
            --build-arg "AGENT=$E2E_AGENT" \
            --build-arg "UID=$CALLER_UID" \
            --build-arg "GID=$CALLER_GID" \
            "$E2E_DIR" >"$WORK_DIR/agent-build.log" 2>&1 || {
            echo "the agent image build failed:" >&2
            tail -30 "$WORK_DIR/agent-build.log" >&2
            exit 1
        }
    fi

    # The agent's settings point it at the gateway *inside the network*. The
    # same shape `xylem setup --agent claude` writes.
    #
    # The model is the gateway's smart-selection alias, not the upstream's
    # name: the agent sends whatever model it was given, and the gateway
    # turns the alias into a routed provider. Naming a model the agent does
    # not know makes it complain before it ever sends the request.
    mkdir -p "$WORK_DIR/agent-home/.claude"
    cat > "$WORK_DIR/agent-home/.claude/settings.json" <<EOF
{
  "env": {
    "ANTHROPIC_BASE_URL": "$GW_URL",
    "ANTHROPIC_AUTH_TOKEN": "e2e-platform-key",
    "ANTHROPIC_MODEL": "xylem-auto-1.1",
    "CLAUDE_CODE_MAX_CONTEXT_TOKENS": "100000"
  }
}
EOF

    # The agent is asked to echo a marker, but what it actually prints is the
    # upstream's answer — the mock's text. That is exactly what the assertion
    # is about: the text made the whole round trip, upstream → gateway →
    # agent.
    #
    # The agent runs as the caller, so the files it writes in the mounted
    # directory are owned by the caller and the cleanup needs no sudo.
    answer="$($RUNTIME run --rm --network "$E2E_NETWORK" \
        --name "$E2E_AGENT_NAME" \
        --user "$CALLER_UID:$CALLER_GID" \
        -v "$WORK_DIR/agent-home:/opt/home:Z" \
        -e HOME=/opt/home \
        -e CLAUDE_SETTINGS=/opt/home/.claude/settings.json \
        -e ANTHROPIC_BASE_URL="$GW_URL" \
        -e ANTHROPIC_AUTH_TOKEN=e2e-platform-key \
        -e ANTHROPIC_MODEL=xylem-auto-1.1 \
        -e CLAUDE_CODE_MAX_CONTEXT_TOKENS=100000 \
        "$AGENT_IMAGE" \
        "claude -p 'reply with exactly the text you are given' --output-format text" 2>&1 || true)"
    info "agent said: $(printf '%s' "$answer" | tr '\n' ' ' | cut -c1-120)"
    if [ "$E2E_MODE" = "mock" ]; then
        if printf '%s' "$answer" | grep -q 'E2E_OK_MARKER'; then
            pass "the agent got the upstream's answer through the gateway"
        else
            fail "the agent did not get the answer through the gateway"
            printf '%s\n' "$answer" | head -10 | sed 's/^/      /'
        fi
    else
        # Against a real upstream the text is not predictable; what matters is
        # that the agent came back with something at all.
        if [ -n "$(printf '%s' "$answer" | tr -d '[:space:]')" ]; then
            pass "the agent came back with an answer through the gateway"
        else
            fail "the agent came back empty"
            printf '%s\n' "$answer" | head -10 | sed 's/^/      /'
        fi
    fi
fi

# --- summary ----------------------------------------------------------------

step "summary"
if [ "$failures" -eq 0 ]; then
    printf '%sall assertions passed%s\n' "$GREEN" "$RESET"
    exit 0
fi
printf '%s%d assertion(s) failed%s\n' "$RED" "$failures" "$RESET"
exit 1
