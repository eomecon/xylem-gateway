#!/usr/bin/env bash
# ============================================================================
# Xylem Gateway — AI Agent 快速接入脚本
# 支持: Linux / macOS (bash 3.2+)
#
# 一键接入 (先确认网关已启动):
#   curl -s http://127.0.0.1:10178/ui/agent-setup.sh | GATEWAY_URL=http://127.0.0.1:10178 bash -s claude
#
# 行为: 检测网关 → 检测 claude CLI → 修改 ~/.claude/settings.json 的
#       env.ANTHROPIC_BASE_URL 指向网关 (已有不同配置时提示 y/N 确认替换)
#
# 选项:
#   --gateway <url>   网关地址 (默认 $GATEWAY_URL 或自动探测)
#   --yes, -y         已有配置时直接替换，不再询问
#   --verify          用 settings/env 中的 key 实测 /v1/messages 连通
#   --add-provider    通过 curl 向网关添加一个 anthropic 厂商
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
YES=0
shift 2>/dev/null || true

usage() {
  cat <<EOF
用法: agent-setup.sh <agent> [选项]

agent:
  claude            接入 Claude Code (Anthropic 兼容协议)

选项:
  --gateway <url>   网关地址 (默认 \$GATEWAY_URL 或 http://127.0.0.1:10178)
  --yes, -y         已有配置时直接替换，不询问
  --verify          用 settings/env 中的 key 实测 /v1/messages 连通
  --add-provider    通过 curl 向网关添加一个 anthropic 厂商
  -h, --help        显示帮助
EOF
}

# ---------- 基础工具 ----------

c_green=""; c_yellow=""; c_red=""; c_dim=""; c_bold=""; c_reset=""
if [ -t 1 ]; then
  c_green=$'\033[32m'; c_yellow=$'\033[33m'; c_red=$'\033[31m'
  c_dim=$'\033[2m'; c_bold=$'\033[1m'; c_reset=$'\033[0m'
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

tty_read_secret() {
  # 隐藏输入; 无 /dev/tty 时返回空串
  local prompt="$1" var="$2"
  if [ -r /dev/tty ]; then
    printf "%s" "$prompt"
    stty -echo < /dev/tty
    IFS= read -r "$var" < /dev/tty
    stty echo < /dev/tty
    printf "\n"
  else
    eval "$var=''"
  fi
}

tty_read() {
  # 交互读取; 无 /dev/tty (CI/管道) 时返回空串
  local prompt="$1" var="$2"
  printf "%s" "$prompt"
  if [ -r /dev/tty ]; then
    read -r "$var" < /dev/tty
  else
    printf "\n"
    eval "$var=''"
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
    | while IFS= read -r m; do printf "    %s·%s %s\n" "$c_dim" "$c_reset" "$m"; done
}

anthropic_provider_count() {
  local cfg
  cfg=$(http_get "$GATEWAY_URL/api/config") || return 1
  echo "$cfg" | grep -o '"api_type":"anthropic"' | wc -l | tr -d ' '
}

# ---------- claude settings 读写 ----------

claude_settings_path() {
  echo "${CLAUDE_SETTINGS:-$HOME/.claude/settings.json}"
}

have_python() { command -v python3 >/dev/null 2>&1; }

read_setting() {  # $1 = env 键名
  python3 - "$(claude_settings_path)" "$1" <<'PY'
import json, sys
p, k = sys.argv[1], sys.argv[2]
try:
    with open(p) as f:
        d = json.load(f)
    print(d.get("env", {}).get(k, ""))
except Exception:
    print("")
PY
}

write_setting() {  # $1 = base_url, $2 = token (空=保留现有), $3 = 上下文窗口 tokens
  python3 - "$(claude_settings_path)" "$1" "${2:-}" "${3:-}" <<'PY'
import json, os, sys
p, base = sys.argv[1], sys.argv[2]
tok = sys.argv[3] if len(sys.argv) > 3 else ""
ctx = sys.argv[4] if len(sys.argv) > 4 else ""
data = {}
if os.path.exists(p):
    try:
        with open(p) as f:
            data = json.load(f)
    except Exception:
        data = {}
if not isinstance(data, dict):
    data = {}
env = data.get("env", {})
if not isinstance(env, dict):
    env = {}
data["env"] = env
env["ANTHROPIC_BASE_URL"] = base
# 用 Claude Code 认识的模型 ID 会话，实际发给网关的是自定义别名 xylem-v1，
# 这样既没有 "doesn't recognize the model" 警告，也保留网关智能选型。
env["ANTHROPIC_MODEL"] = "claude-sonnet-4-6"
if ctx.isdigit() and int(ctx) > 0:
    env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"] = ctx
ov = data.get("modelOverrides", {})
if not isinstance(ov, dict):
    ov = {}
ov["claude-sonnet-4-6"] = "xylem-v1"
data["modelOverrides"] = ov
if env.get("ANTHROPIC_API_KEY") == "":
    del env["ANTHROPIC_API_KEY"]  # 空的 API_KEY 会让 claude 误判为未登录
if tok:
    env["ANTHROPIC_AUTH_TOKEN"] = tok
d = os.path.dirname(p)
if d:
    os.makedirs(d, exist_ok=True)
with open(p, "w") as f:
    json.dump(data, f, indent=2, ensure_ascii=False)
    f.write("\n")
PY
}

gateway_max_context() {  # 取网关启用模型的最大上下文，失败时退回 128000
  local out ctx
  out=$(http_get "$GATEWAY_URL/v1/models") || { echo 128000; return 0; }
  ctx=$(printf '%s' "$out" | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
except Exception:
    d = []
vals = [int(m.get("max_context") or 0) for m in d if isinstance(m, dict)] if isinstance(d, list) else []
print(max(vals) if vals else 0)' 2>/dev/null)
  if [ -n "$ctx" ] && [ "$ctx" -gt 0 ] 2>/dev/null; then echo "$ctx"; else echo 128000; fi
}

confirm_replace() {  # $1 = 提示语
  local ans=""
  tty_read "$1 [y/N]: " ans
  case "$ans" in
    y|Y|yes|YES) return 0 ;;
    *) return 1 ;;
  esac
}

print_manual_guide() {
  echo
  echo "手动在 ~/.claude/settings.json 添加:"
  echo "    {"
  echo "      \"env\": {"
  echo "        \"ANTHROPIC_BASE_URL\": \"$GATEWAY_URL\","
  echo "        \"ANTHROPIC_AUTH_TOKEN\": \"<你的 API Key>\","
  echo "        \"ANTHROPIC_MODEL\": \"claude-sonnet-4-6\","
  echo "        \"CLAUDE_CODE_MAX_CONTEXT_TOKENS\": \"128000\""
  echo "      },"
  echo "      \"modelOverrides\": { \"claude-sonnet-4-6\": \"xylem-v1\" }"
  echo "    }"
  echo "    # ANTHROPIC_MODEL 必须是 claude 认识的 ID（避免 unrecognized_model 警告），"
  echo "    # modelOverrides 把它改写成 xylem-v1 发给网关；网关对未知模型名走智能选型。"
  echo
  echo "或设置环境变量:"
  echo "    export ANTHROPIC_BASE_URL=\"$GATEWAY_URL\""
  echo "    export ANTHROPIC_AUTH_TOKEN=\"<你的 API Key>\""
}

# ---------- claude ----------

setup_claude() {
  say "Claude Code 接入（网关地址: ${GATEWAY_URL}）"

  # 1. claude CLI 是否已安装
  if command -v claude >/dev/null 2>&1; then
    ok "已检测到 claude CLI: $(claude --version 2>/dev/null | head -1 || echo '版本未知')"
  else
    warn "未检测到 claude CLI（配置仍会写入，安装后即可使用）"
    echo "    安装: npm install -g @anthropic-ai/claude-code"
  fi

  # 2. 网关上是否有 anthropic 厂商（信息性提示）
  local n
  n=$(anthropic_provider_count 2>/dev/null || echo 0)
  if [ "$n" -gt 0 ]; then
    ok "网关已配置 ${n} 个 anthropic 厂商"
  else
    warn "网关还没有 anthropic 厂商（可运行 --add-provider 或到控制台添加）"
  fi

  # 3. 无 python3 时只能输出手动指引
  if ! have_python; then
    warn "未找到 python3，无法自动写入配置文件，请手动添加:"
    print_manual_guide
    return 0
  fi

  local settings cur_base
  settings=$(claude_settings_path)
  cur_base=$(read_setting ANTHROPIC_BASE_URL)

  # 4. 已指向当前网关: 地址不变更，但检查凭据
  if [ "$cur_base" = "$GATEWAY_URL" ]; then
    ok "${settings} 已指向当前网关"
    local cur_token cur_apikey
    cur_token=$(read_setting ANTHROPIC_AUTH_TOKEN)
    cur_apikey=$(read_setting ANTHROPIC_API_KEY)
    if [ -z "$cur_token" ] && [ -z "$cur_apikey" ]; then
      warn "但未配置 API Key（claude 会提示 Not logged in）"
      if [ "$YES" -eq 0 ]; then
        echo "    请输入 Xylem 平台 Key（客户端→网关鉴权；上游 key 已保存在网关），留空跳过:"
        tty_read_secret "    平台 Key: " cur_token
      fi
      if [ -n "$cur_token" ]; then
        if write_setting "$GATEWAY_URL" "$cur_token" "$(gateway_max_context)"; then
          ok "已写入 ANTHROPIC_AUTH_TOKEN"
        else
          fail "写入 API Key 失败"
        fi
      fi
    else
      ok "已配置凭据"
    fi
    if [ "$VERIFY" -eq 1 ]; then verify_claude; fi
    return 0
  fi

  # 5. 已有其它配置: 提示并要求 y 确认替换
  if [ -n "$cur_base" ] && [ "$YES" -eq 0 ]; then
    warn "检测到现有配置: ANTHROPIC_BASE_URL=${cur_base}"
    echo "    目标配置: ANTHROPIC_BASE_URL=${GATEWAY_URL}"
    if ! confirm_replace "是否替换原有配置？"; then
      warn "已保留原有配置，未做任何修改"
      return 0
    fi
  fi

  # 6. 凭据检查: 环境变量 > settings 已有值 > 交互输入
  local tok="${ANTHROPIC_AUTH_TOKEN:-}"
  if [ -z "$tok" ]; then
    tok=$(read_setting ANTHROPIC_AUTH_TOKEN)
  fi
  local has_apikey
  has_apikey=$(read_setting ANTHROPIC_API_KEY)
  if [ -z "$tok" ] && [ -z "$has_apikey" ] && [ "$YES" -eq 0 ]; then
    warn "未检测到 API Key（claude 没有凭据会提示 Not logged in）"
    echo "    请输入 Xylem 平台 Key（客户端→网关鉴权；上游 key 已保存在网关），留空跳过:"
    tty_read_secret "    平台 Key: " tok
  fi

  # 7. 写入
  if ! write_setting "$GATEWAY_URL" "$tok" "$(gateway_max_context)"; then
    fail "写入 ${settings} 失败"
    return 1
  fi
  ok "已写入 ${settings}"
  echo "    ANTHROPIC_BASE_URL = ${GATEWAY_URL}"

  if [ -z "$tok" ] && [ -z "$has_apikey" ]; then
    warn "未配置凭据: claude 会提示 Not logged in"
    echo "    修复: 重新运行本脚本输入 API Key，或在 settings.json 的 env 中添加 ANTHROPIC_AUTH_TOKEN"
  fi
  echo "    模型: 见上方『当前可用模型』，claude 内用 /model 切换；新开终端后生效"
  echo

  if [ "$VERIFY" -eq 1 ]; then
    verify_claude
  fi
}

verify_claude() {
  local key="${ANTHROPIC_AUTH_TOKEN:-${ANTHROPIC_API_KEY:-}}"
  if [ -z "$key" ] && have_python; then
    key=$(read_setting ANTHROPIC_AUTH_TOKEN)
  fi
  if [ -z "$key" ]; then
    fail "--verify 需要 ANTHROPIC_AUTH_TOKEN/ANTHROPIC_API_KEY 环境变量，或 settings.json 中的配置"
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
        --gateway) GATEWAY_URL="${2:-}"; shift 2 ;;
        --add-provider) ADD_PROVIDER=1; shift ;;
        --verify) VERIFY=1; shift ;;
        --yes|-y) YES=1; shift ;;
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
