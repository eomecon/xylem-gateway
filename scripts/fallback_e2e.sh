#!/usr/bin/env bash
# Failure-aware rerouting, end to end, on the host (no containers).
#
# What it proves that the unit tests cannot: the binary that ships
#   - reroutes a real request from a rate-limited upstream to a healthy one,
#   - writes the reason to stats.jsonl and serves it on GET /api/fallback,
#   - hands the client the upstream's own status when there is nowhere to go.
#
# Two mock upstreams (tools/mock-upstream) stand in for real providers: one
# always answers 429, one answers normally. Nothing touches ~/.xylem — the
# state directory, config and stats file all live in a temp dir.
#
# Usage:
#   scripts/fallback_e2e.sh            # build, run, assert, clean up
#   FALLBACK_E2E_KEEP=1 scripts/fallback_e2e.sh   # keep the temp dir for inspection
#
# Exit code 0 means every assertion passed.

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/xylem-fallback-e2e.XXXXXX")"
STATE="$WORK/state"
mkdir -p "$STATE"

PIDS=()
cleanup() {
  local pid
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null || true
  done
  if [ "${FALLBACK_E2E_KEEP:-0}" = "1" ]; then
    echo "kept: $WORK (state: $STATE)"
  else
    rm -rf "$WORK"
  fi
}
trap cleanup EXIT

say() { printf '\n==> %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

# ---------------------------------------------------------------- build

say "building gateway and mock upstream"
unset GOROOT
(cd "$REPO_ROOT" && go build -o "$WORK/xylem" ./app)
(cd "$REPO_ROOT" && go build -o "$WORK/mock-upstream" ./tools/mock-upstream)

# free_port picks a port nothing is listening on, so a stray service on the
# default 10178 (or a ClickHouse on 18123) cannot be mistaken for our gateway.
free_port() {
  local port
  for port in $(seq "${1:-19100}" "${2:-19200}"); do
    if ! nc -z 127.0.0.1 "$port" 2>/dev/null; then
      echo "$port"
      return 0
    fi
  done
  return 1
}

LIMITED_PORT="$(free_port 19100 19199)" || fail "no free port for the limited upstream"
HEALTHY_PORT="$(free_port 19200 19299)" || fail "no free port for the healthy upstream"
GW_PORT="$(free_port 19300 19399)" || fail "no free port for the gateway"

# ---------------------------------------------------------------- mock upstreams

say "starting mock upstreams (limited :$LIMITED_PORT = 429, healthy :$HEALTHY_PORT = 200)"
MOCK_ADDR="127.0.0.1:$LIMITED_PORT" MOCK_STATUS=429 MOCK_TEXT="rate limited" \
  "$WORK/mock-upstream" >"$WORK/limited.log" 2>&1 &
PIDS+=("$!")
disown $! 2>/dev/null || true
MOCK_ADDR="127.0.0.1:$HEALTHY_PORT" MOCK_TEXT="served by the second upstream" \
  "$WORK/mock-upstream" >"$WORK/healthy.log" 2>&1 &
PIDS+=("$!")
disown $! 2>/dev/null || true

# ---------------------------------------------------------------- config

# Ranking puts the limited provider first (higher quality), which is exactly the
# situation this feature exists for: the best model is full.
cat >"$STATE/config.json" <<EOF
{
  "providers": [
    {
      "name": "limited",
      "api_type": "openai",
      "base_url": "http://127.0.0.1:$LIMITED_PORT",
      "timeout_ms": 3000,
      "models": [
        {"name": "gpt-4o", "display": "GPT-4o (limited)", "quality": 0.9, "cost": 0.1, "latency_ms": 700, "max_context": 100000}
      ]
    },
    {
      "name": "healthy",
      "api_type": "openai",
      "base_url": "http://127.0.0.1:$HEALTHY_PORT",
      "timeout_ms": 3000,
      "models": [
        {"name": "gpt-4o", "display": "GPT-4o (healthy)", "quality": 0.8, "cost": 0.1, "latency_ms": 700, "max_context": 100000}
      ]
    }
  ],
  "routing": {"fallback": {"max_reroutes": 2}}
}
EOF

# A fresh state dir has no model table, and `xylem serve` would then fetch
# models.dev before listening — a test that depends on the network is a test
# that fails for reasons unrelated to the change. Seed a minimal table instead.
cat >"$STATE/models.json" <<'EOF'
{
  "version": 2,
  "source": "fallback-e2e",
  "fetched_at": "2026-01-01T00:00:00Z",
  "models": [
    {"id": "gpt-4o", "display": "GPT-4o", "input": 128000, "output": 16384, "image": true}
  ]
}
EOF

wait_for() { # url, seconds
  local url="$1" deadline=$((SECONDS + ${2:-10}))
  while [ "$SECONDS" -lt "$deadline" ]; do
    if curl -fsS "$url" >/dev/null 2>&1; then return 0; fi
    sleep 0.2
  done
  return 1
}

say "starting the gateway on 127.0.0.1:$GW_PORT (state: $STATE)"
# XYLEM_CONFIG_DIR keeps every runtime file (config, stats, cooldown) in the temp
# dir; AI_GATEWAY_CONFIG pins the exact config file.
XYLEM_CONFIG_DIR="$STATE" AI_GATEWAY_CONFIG="$STATE/config.json" \
  "$WORK/xylem" serve --addr "127.0.0.1:$GW_PORT" >"$WORK/gateway.log" 2>&1 &
GW_PID="$!"
PIDS+=("$GW_PID")
disown "$GW_PID" 2>/dev/null || true
wait_for "http://127.0.0.1:$GW_PORT/health" 30 || {
  cat "$WORK/gateway.log" >&2
  kill -0 "$GW_PID" 2>/dev/null || echo "gateway process exited" >&2
  fail "gateway did not start on 127.0.0.1:$GW_PORT"
}
echo "gateway up (pid $GW_PID)"

# ---------------------------------------------------------------- assertions

say "1) auto request: first upstream 429s, the second one answers"
BODY="$WORK/body.json"
CODE="$(curl -sS -o "$BODY" -w '%{http_code}' \
  -H 'Content-Type: application/json' \
  -d '{"model":"auto","messages":[{"role":"user","content":"hello"}]}' \
  "http://127.0.0.1:$GW_PORT/v1/chat/completions")"
echo "HTTP $CODE"
cat "$BODY"; echo
[ "$CODE" = "200" ] || fail "want 200 after the reroute, got $CODE"
grep -q "served by the second upstream" "$BODY" || fail "the answer did not come from the healthy upstream"

say "2) stats.jsonl carries the reroute: attempt, reason, final target"
LEDGER="$STATE/stats.jsonl"
[ -s "$LEDGER" ] || fail "no stats ledger at $LEDGER"
LAST="$(grep '"fallback"' "$LEDGER" | tail -n 1)"
echo "$LAST"
grep -q '"rate_limited"' <<<"$LAST"     || fail "the ledger lost the failure reason"
grep -q '"served":"healthy/gpt-4o"' <<<"$LAST" || fail "the ledger lost which upstream served it"

say "3) GET /api/fallback reports it (this is what the console table renders)"
curl -sS "http://127.0.0.1:$GW_PORT/api/fallback" | tee "$WORK/fallback.json"; echo
grep -q '"rate_limited"' "$WORK/fallback.json" || fail "/api/fallback has no reason counter"
grep -q '"max_reroutes":2' "$WORK/fallback.json" || fail "/api/fallback lost the reroute budget"

say "4) a pinned provider has nowhere to go: the upstream's own 429 comes back"
CODE="$(curl -sS -o "$WORK/pinned.json" -w '%{http_code}' \
  -H 'Content-Type: application/json' \
  -d '{"model":"limited:gpt-4o","messages":[{"role":"user","content":"hello"}]}' \
  "http://127.0.0.1:$GW_PORT/v1/chat/completions")"
echo "HTTP $CODE"
cat "$WORK/pinned.json"; echo
[ "$CODE" = "429" ] || fail "want the upstream 429 verbatim, got $CODE"

printf '\nALL CHECKS PASSED\n'
