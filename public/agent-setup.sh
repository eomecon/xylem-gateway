#!/usr/bin/env bash
# ============================================================================
# Xylem Gateway — AI Agent 快速检测与接入脚本
# 支持: Linux / macOS (bash 3.2+)
#
# 一键检测 (先确认网关已启动):
#   curl -s http://127.0.0.1:10178/ui/agent-setup.sh | bash -s claude
#
# 本地执行:
#   ./agent-setup.sh claude                 # 检测网关 + 输出接入指引
#   ./agent-setup.sh claude --verify        # 实测 /v1/messages 连通性
#   ./agent-setup.sh claude --add-provider  # 通过 curl 向网关添加 anthropic 厂商
#
# 环境变量: GATEWAY_URL (默认 http://127.0.0.1:10178)
# ============================================================================

set -u

# 网关地址解析: 1) 环境变量 GATEWAY_URL 2) 自动探测本机常用地址 3) 兜底默认
if [ -z "${GATEWAY_URL:-}" ]; then
  for c in http://127.0.0.1:10178 http://localhost:10178; do
    if curl -fsS --max-time 2 "$c/health" >/dev/null 2>&1; then
      GATEWAY_URL="$c"
      break
    fi
  done
fi
GATEWAY_URL="${GATEWAY_URL:-http://127.0.0.1:10178}"
AGENT="${1:-}"
ADD_PROVIDER=0
VERIFY=0
shift 2>/dev/null || true

usage() {
  cat <<EOF
用法: agent-setup.sh <agent> [选项]

agent:
  claude            接入 Claude Code (Anthropic 兼容协议)

选项:
  --gateway <url>   网关地址 (默认 \$GATEWAY_URL 或 http://127.0.0.1:10178)
  --add-provider    通过 curl 向网关添加一个 anthropic 厂商
  --verify          用 ANTHROPIC_AUTH_TOKEN 实测 /v1/messages 连通
  -h, --help        显示帮助
EOF
}

# ---------- 基础工具 ----------

c_green=""; c_yellow=""; c_red=""; c_dim=""; c_bold=""; c_reset=""
if [ -t 1 ]; then
  c_green="\033[32m"; c_yellow="\033[33m"; c_red="\033[31m"
  c_dim="\033[2m"; c_bold="\033[1m"; c_reset="\033[0m"
fi

say()  { printf "${c_bold}==>${c_reset} %s\n" "$*"; }
ok()   { printf "${c_green}[ok]${c_reset} %s\n" "$*"; }
warn() { printf "${c_yellow}[!!]${c_reset} %s\n" "$*"; }
fail() { printf "${c_red}[!!]${c_reset} %s\n" "$*" >&2; }

http_get() {
  curl -fsS --max-time 5 "$@" 2>/dev/null
}

http_post() {
  curl -fsS --max-time 15 -X POST "$@"
}

tty_read() {
  # 支持 stdin 管道执行时仍可交互 (从 /dev/tty 读)
  local prompt="$1" var="$2"
  printf "%s" "$prompt"
  if [ -r /dev/tty ]; then
    read -r -p "" "$var" < /dev/tty
  else
    read -r "$var"
  fi
}

# ---------- 检测 ----------

check_gateway() {
  say "检测网关 ${GATEWAY_URL}"
  if ! http_get "$GATEWAY_URL/health" | grep -q '"ok"' \
     && ! http_get "$GATEWAY_URL/health" | grep -qi 'status.*ok'; then
    fail "网关不可达。请先启动，或指定实际访问地址:"
    echo "    GATEWAY_URL=http://<前端访问地址>:10178 bash agent-setup.sh claude"
    echo "    # 或从控制台『Agent 接入』页复制一键命令（自动带正确地址）"
    return 1
  fi
  ok "网关运行正常"
}

list_models() {
  say "当前可用模型:"
  local out
  out=$(http_get "$GATEWAY_URL/v1/models") || { fail "无法读取模型列表"; return 1; }
  echo "$out" | sed 's/},/},\n/g' | grep -o '"name":"[^"]*"' | sed 's/"name":"//;s/"$//' \
    | sed "s/^/    ${c_dim}·${c_reset} /"
}

anthropic_provider_count() {
  local cfg
  cfg=$(http_get "$GATEWAY_URL/api/config") || return 1
  echo "$cfg" | grep -o '"api_type":"anthropic"' | wc -l | tr -d ' '
}

# ---------- claude ----------

setup_claude() {
  say "Claude Code 接入指引（网关地址: ${GATEWAY_URL}）"
  echo
  local n
  n=$(anthropic_provider_count 2>/dev/null || echo 0)
  if [ "$n" -gt 0 ]; then
    ok "网关已配置 ${n} 个 anthropic 厂商"
  else
    warn "网关还没有 anthropic 厂商，可运行: ./agent-setup.sh claude --add-provider"
  fi
  echo
  echo "在 shell 中设置环境变量后启动 claude:"
  echo
  echo "    export ANTHROPIC_BASE_URL=\"$GATEWAY_URL\""
  echo "    export ANTHROPIC_AUTH_TOKEN=\"<你的 API Key>\""   # 透传到上游厂商
  echo "    # 某些版本也用: export ANTHROPIC_API_KEY=\"<你的 API Key>\""
  echo
  echo "或写入 ~/.claude/settings.json (推荐):"
  echo "    {"
  echo "      \"env\": {"
  echo "        \"ANTHROPIC_BASE_URL\": \"$GATEWAY_URL\","
  echo "        \"ANTHROPIC_AUTH_TOKEN\": \"<你的 API Key>\""
  echo "      }"
  echo "    }"
  echo
  echo "模型名可通过上面『当前可用模型』获取; 在 claude 内用 /model 切换。"
  echo
  if [ "$VERIFY" -eq 1 ]; then
    verify_claude
  fi
}

verify_claude() {
  local key="${ANTHROPIC_AUTH_TOKEN:-${ANTHROPIC_API_KEY:-}}"
  if [ -z "$key" ]; then
    fail "--verify 需要环境变量 ANTHROPIC_AUTH_TOKEN 或 ANTHROPIC_API_KEY"
    return 1
  fi
  say "实测 /v1/messages 连通性"
  local model="${CLAUDE_MODEL:-claude-sonnet-4}"
  local body
  body=$(curl -sS --max-time 15 -X POST "$GATEWAY_URL/v1/messages" \
    -H "Content-Type: application/json" \
    -H "x-api-key: $key" \
    -H "anthropic-version: 2023-06-01" \
    -d "{\"model\":\"$model\",\"max_tokens\":32,\"messages\":[{\"role\":\"user\",\"content\":\"ping\"}]}")
  if echo "$body" | grep -q '"content"'; then
    ok "连通成功 (model=$model)"
    echo "$body" | sed 's/},/},\n/g' | grep -o '"text":"[^"]*"' | head -1 | sed 's/^/    reply: /'
  else
    fail "连通失败 (model=$model):"
    echo "    $body"
  fi
}

add_provider_interactive() {
  say "通过 curl 向网关添加 anthropic 厂商"
  local name baseurl models
  tty_read "厂商名称 [anthropic-direct]: " name
  name="${name:-anthropic-direct}"
  tty_read "Base URL [https://api.anthropic.com/v1]: " baseurl
  baseurl="${baseurl:-https://api.anthropic.com/v1}"
  tty_read "模型名(逗号分隔) [claude-sonnet-4,claude-haiku-4]: " models
  models="${models:-claude-sonnet-4,claude-haiku-4}"
  local payload models_json="[]" m
  IFS=',' read -ra list <<< "$models"
  models_json="["
  local first=1
  for m in "${list[@]}"; do
    m="$(echo "$m" | tr -d ' ')"
    [ -z "$m" ] && continue
    if [ $first -eq 1 ]; then models_json="$models_json{\"name\":\"$m\",\"display\":\"$m\",\"quality\":0.8,\"cost\":0.01,\"latency_ms\":800,\"max_context\":200000}"; first=0
    else models_json="$models_json,{\"name\":\"$m\",\"display\":\"$m\",\"quality\":0.8,\"cost\":0.01,\"latency_ms\":800,\"max_context\":200000}"; fi
  done
  models_json="$models_json]"
  payload="{\"name\":\"$name\",\"api_type\":\"anthropic\",\"base_url\":\"$baseurl\",\"timeout_ms\":60000,\"models\":$models_json}"
  if http_post "$GATEWAY_URL/api/providers" -H "Content-Type: application/json" -d "$payload" >/dev/null 2>&1; then
    ok "厂商 ${name} 已添加"
  else
    fail "添加失败 (可能已存在或网关不可写)"
  fi
}

# ---------- 主流程 ----------

case "$AGENT" in
  claude)
    while [ $# -gt 0 ]; do
      case "$1" in
        --gateway) GATEWAY_URL="$2"; shift 2 ;;
        --add-provider) ADD_PROVIDER=1; shift ;;
        --verify) VERIFY=1; shift ;;
        *) warn "未知选项: $1"; shift ;;
      esac
    done
    check_gateway || exit 1
    list_models
    if [ "$ADD_PROVIDER" -eq 1 ]; then
      add_provider_interactive
    fi
    setup_claude
    ;;
  "")
    usage
    exit 2
    ;;
  *)
    warn "agent \"$AGENT\" 尚未支持 (当前支持: claude)"
    exit 2
    ;;
esac
