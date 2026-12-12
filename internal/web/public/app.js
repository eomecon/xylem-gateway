let config = null;
let modelTargetProvider = null;
let providers = [];

const $ = id => document.getElementById(id);

/* ---------- i18n ---------- */
const EN = {
  // title / navigation
  "管理": "MANAGE",
  "厂商与模型": "Providers & Models",
  "请求统计": "Requests",
  "Agent 接入": "Agents",
  "连接中…": "connecting…",
  "运行正常": "running",
  "无法连接": "unreachable",

  // providers & models
  "已接入厂商": "Connected providers",
  "加载中…": "loading…",
  "暂无模型，点击下方「添加模型」": "No models yet. Use “+ Add model” below.",
  "启用/停用厂商": "Enable/disable provider",
  "启用/停用模型": "Enable/disable model",
  "删除厂商": "Delete provider",
  "模型": "Model",
  "显示名": "Display name",
  "质量": "Quality",
  "成本": "Cost",
  "延迟ms": "Latency ms",
  "上下文": "Context",
  "启用": "Enabled",

  // scheduling
  "按意图分布": "By intent",
  "意图": "Intent",
  "输入": "In",
  "输出": "Out",
  "缓存": "Cached",
  "错误": "Errors",
  "平均分": "Avg score",
  "请求": "Requests",
  "优先级已更新": "priority updated",
  "模型顺序已更新": "model order updated",
  "上移（提高优先级）": "move up (higher priority)",
  "下移（降低优先级）": "move down (lower priority)",
  "上移（同分时优先）": "move up (wins ties)",
  "下移": "move down",
  "拖动调整次序": "drag to reorder",
  "刷新": "Refresh",
  "概览": "Overview",
  "按客户端分布": "By client",
  "按模型分布": "By model",
  "模型健康度": "Model health",
  "健康": "healthy",
  "降级": "degraded",
  "暂无数据": "No data yet",
  "厂商 / 模型": "Provider / Model",
  "错误率": "Err rate",
  "延迟估计": "Latency est.",
  "最近请求": "Recent requests",
  "暂无请求": "No requests yet",
  "总请求": "Total",
  "到达网关的次数（含拒绝）": "Requests that reached the gateway (incl. rejected)",
  "成功": "OK",
  "上游正常返回": "Upstream returned normally",
  "失败 / 拒绝": "Failed / rejected",
  "平均延迟": "Avg latency",
  "最近 tokens": "Recent tokens",
  "缓存命中": "Cache hits",
  "时间": "Time",
  "客户端": "Client",
  "入口": "Entry",
  "请求模型": "Requested",
  "实际路由": "Routed to",
  "状态": "Status",
  "延迟": "Latency",
  "未路由": "not routed",
  "更新于 ": "updated at ",

  // agent onboarding
  "Anthropic 兼容端点 · ": "Anthropic-compatible endpoint · ",
  "Responses 协议 · ": "Responses protocol · ",
  "OpenAI 协议 · ": "OpenAI protocol · ",
  "（工具调用已支持）": " (tool calls supported)",
  "已支持": "supported",
  "Cursor / 其他 OpenAI 兼容客户端": "Cursor / other OpenAI-compatible clients",
  "或从本网关直接分发（内网 / 离线可用）：": "Or serve it from this gateway (intranet / offline):",
  "可选参数：": "Options: ",
  " 指定版本，": " to pin a version, ",
  " 指定目录；默认装到 ": " to change the directory; defaults to ",
  "。": ".",
  "安装完成后这样用：": "Then use it like this:",
  "# 确认版本与 PATH 生效": "# check the version and PATH",
  "# 交互式：选 Agent → 选模型 → 写入配置": "# interactive: pick agent → pick model → write config",
  "# 网关状态 / 可用模型 / 各 Agent 当前配置": "# gateway status / models / current agent config",
  "# 交互式：选 Agent → 选模型 → 写入": "# interactive: pick agent → pick model → write config",
  "# 网关状态 / 可用模型 / 各 Agent 当前配置": "# gateway status / models / current agent config",
  "输入新密钥…": "enter a new key…",
  "显示": "Show",
  "隐藏": "Hide",
  "保存密钥": "Save key",
  "生成随机密钥": "Generate key",
  "清除": "Clear",
  "Claude Code 接入": "Claude Code setup",
  "协议端点": "Endpoint",
  "鉴权透传": "Auth passthrough",
  "模型切换": "Model switch",
  "当前可用模型": "Available models",
  "已启用鉴权（客户端需携带平台密钥）": "auth enabled (clients must send the platform key)",
  "未设置（所有客户端可直接访问）": "not set (any client can connect)",
  "共 ": "total ",
  "暂无模型，请先在「厂商与模型」中添加。": "No models yet. Add one under “Providers & Models”.",

  // modal / drawer
  "添加模型": "Add model",
  "为厂商追加一个模型": "Append a model to a provider",
  "模型名称": "Model name",
  "高级选项（可选）": "Advanced (optional)",
  "窗口、输出与图像能力按模型名称自动补全，无需填写": "Window, output and image support are filled in from the model table by name — nothing to enter here",
  "留空则用模型表里的名字": "leave empty to use the name from the model table",
  "质量分（0–1）": "Quality (0–1)",
  "成本（$/1K tokens）": "Cost ($/1K tokens)",
  "延迟（毫秒）": "Latency (ms)",
  "取消": "Cancel",
  "添加": "Add",
  "新增厂商": "Add provider",
  "接入一个 OpenAI 或 Anthropic 兼容的 API 厂商": "Connect an OpenAI- or Anthropic-compatible API provider",
  "预设": "Preset",
  "自定义": "Custom",
  "厂商名称": "Provider name",
  "例如 openai-gpt": "e.g. openai-gpt",
  "API 类型": "API type",
  "openai · OpenAI 兼容": "openai · OpenAI-compatible",
  "anthropic · Anthropic 兼容": "anthropic · Anthropic-compatible",
  "请求超时（毫秒）": "Timeout (ms)",
  "（可选，单账号）": "(optional, single account)",
  "sk-… 留空则依赖客户端透传的 key": "sk-… leave empty to use the client's key",
  "账号（同一厂商多账号，轮询 + 故障转移）": "Accounts (round-robin + failover)",
  "账号名": "account name",
  "密钥": "key",
  "权重": "weight",
  "删除账号": "delete account",
  "语言": "Language",
  "手动输入…": "enter manually…",
  "该厂商未返回模型列表，请手动输入": "the provider returned no model list; enter the name manually",
  "无法获取厂商模型列表，请手动输入": "could not fetch the provider model list; enter the name manually",
  "切换界面语言 / switch language": "switch language / 切换界面语言",
  "鉴权失败、上游错误等": "auth failures, upstream errors, etc.",
  "基于最近成功的请求": "based on recent successful requests",
  "最近 ": "last ",
  " 条合计": " requests",
  "# 未知模型名由网关按智能选型处理": "# unknown model names are handled as smart selection by the gateway",
  "# 也可写具体模型名；窗口用 CLAUDE_CODE_MAX_CONTEXT_TOKENS 给，不用借原生模型名": "# a concrete model name works too; set the window with CLAUDE_CODE_MAX_CONTEXT_TOKENS instead of borrowing a native model name",
  "POST /v1/messages（Anthropic 格式）": "POST /v1/messages (Anthropic format)",
  "Authorization / x-api-key / anthropic-version 白名单透传上游": "Authorization / x-api-key / anthropic-version are passed through to the upstream",
  "claude 内 /model 选择下方可用模型": "use /model inside claude to pick a model below",
  "兼容端点 · ": "compatible endpoint · ",

  "删除": "Delete",
  "个模型": "models",
  "个厂商": "providers",

  // dynamic messages
  "复制": "Copy",
  "已复制": "Copied",
  "复制失败，请手动选择文本": "copy failed, select the text manually",
  "加载配置失败：": "failed to load config: ",
  "厂商名称和 Base URL 必填": "provider name and base URL are required",
  "厂商已添加": "provider added",
  "厂商已删除": "provider deleted",
  "模型已删除": "model deleted",
  "模型名称必填": "model name is required",
  "模型已添加": "model added",
  "保存失败：": "save failed: ",
  "已启用厂商 ": "enabled provider ",
  "已停用厂商 ": "disabled provider ",
  "已启用模型 ": "enabled model ",
  "已停用模型 ": "disabled model ",
  "请输入密钥，或点击「生成随机密钥」": "enter a key, or click “Generate key”",
  "平台密钥已保存": "platform key saved",
  "已生成，点击「保存密钥」生效": "generated; click “Save key” to apply",
  "清除平台密钥？清除后所有客户端无需鉴权即可访问。": "Clear the platform key? After that any client can connect without auth.",
  "已清除平台密钥": "platform key cleared",
  "清除失败：": "clear failed: ",
  "）": ")",
  "确认删除厂商 ": "Delete provider ",
  " 及其全部模型？": " and all its models?",
  "确认删除模型 ": "Delete model ",
  "？": "?",
  "为厂商 ": "Append a model to ",
  " 追加模型": "",
  "无法读取统计：": "failed to read stats: ",
  "失败": "failed",
  "拒绝": "rejected",
  // fallback (failure-aware rerouting)
  "改道请求": "rerouted",
  "首个上游失败后换了上游": "first upstream failed, another was tried",
  "改道后成功": "served after reroute",
  "最终由另一家答完": "another upstream finished the answer",
  "全部失败": "all failed",
  "返回最后一个上游的原始错误": "the last upstream's own error is returned",
  "改道上限": "reroute budget",
  "每次请求最多改道次数": "max reroutes per request",
  "网关未提供改道统计": "this gateway does not report reroutes",
  "还没有需要改道的请求": "no request has needed a reroute yet",
  "失败原因": "failure reason",
  "次数": "count",
  "请求模型": "requested model",
  "尝试过（原因）": "tried (reason)",
  "最终命中": "served by",
  "今日估算": "est. today",
  "本月估算": "est. month",
  "日上限": "daily cap",
  "月上限": "monthly cap",
  "已超（估算）": "exceeded (est.)",
  "有余量": "within allowance",

  // toolkit
  "工具包": "Toolkit",
  "已加载技能": "Loaded skills",
  "从 GitHub 同步": "Sync from GitHub",
  "离线导入": "Offline import",
  "选择文件": "Choose file",
  "工具包目录": "Toolkit directory",
  "未配置": "not configured",
  "暂无技能，请导入工具包": "No skills yet — import a toolkit",
  "加载失败: ": "load failed: ",
  "导入中...": "importing…",
  "✓ 导入成功: ": "✓ imported: ",
  "✗ 导入失败: ": "✗ import failed: ",
  "正在从 GitHub 同步...": "syncing from GitHub…",
  "✗ 同步失败: ": "✗ sync failed: ",

  // HTML paragraphs (data-i18n-html)
  "sched.note": "Order is priority: providers are tried top to bottom and a failure falls through to the next one. Models are scored per intent (quality band + cost/latency weights); the list order only breaks ties. Drag a card or use ↑ ↓ to reorder.",
  "claude.note": "The installer writes the <span class=\"mono\">~/.claude/settings.json</span> env block (ANTHROPIC_BASE_URL points at the gateway; the API key is forwarded upstream). Or set the variables manually:",
  "cli.note": "One command installs the CLI to <span class=\"mono\">~/.local/bin/xylem</span>; then pick an agent and model and write the config (Claude Code / Codex CLI) without editing JSON/TOML by hand.",
  "toolkit.formats": "<li><strong>catalog.json</strong> — a skill catalog (skill list plus metadata)</li><li><strong>SKILL.md</strong> — a single skill file (the directory layout is created for you)</li>",
  "toolkit.path_note": "Set a custom path with the <span class=\"mono\">XYLEM_TOOLKIT_DIR</span> environment variable.",

  // top bar / page head
  "Xylem Gateway 控制台": "Xylem Gateway console",
  "Xylem Gateway 控制台首页": "Xylem Gateway console home",
  "AI 路由网关": "AI routing gateway",
  "跳到主要内容": "Skip to content",
  "控制台视图": "Console views",
  "菜单": "Menu",
  "打开导航菜单": "Open view menu",
  "GitHub 仓库": "GitHub repository",
  "关闭": "Close",
  "哪些上游可以调用，按什么顺序尝试": "Which upstreams can be called, and in what order",
  "每个请求打到了谁，花了多少": "Where each request went and what it cost",
  "把 Claude Code、Codex 这些客户端指向网关": "Point Claude Code, Codex and other clients at the gateway",
  "Agent 能用的技能包。不联网也能导入。": "Skill packs agents can use. Import works offline.",

  // providers
  "路由顺序怎么定": "How order is decided",
  "厂商从上到下依次尝试，某家失败就换下一家；模型按意图实时评分（质量带 + 成本/延迟权重），列表里的先后只在评分相同时才起作用。拖动卡片或点上移、下移调整。": "Providers are tried top to bottom; a failure moves on to the next one. Models are scored per request (quality band + cost/latency weights), and list order only breaks ties. Drag a card or use the arrows.",
  "质量带": "Quality band",
  "成本 / 延迟权重": "Cost / latency weights",
  "判定信号": "Signals",
  "默认；短问答": "Default; short Q&A",
  "带 tools，或代码/报错类措辞": "Has tools, or code/error wording",
  "分析、权衡、为什么": "Analysis, trade-offs, why",
  "对话 ≥ 约 50k tokens，且窗口 ≥ 200k": "Context ≥ ~50k tokens, and window ≥ 200k",
  "暂无厂商，点击「新增厂商」添加第一个上游。": "No providers yet. Click “Add provider” to add the first upstream.",
  "添加账号": "Add account",

  // stats
  "改道与失败原因": "Reroutes and failure reasons",
  "暂无改道": "No reroutes yet",
  "按请求的 User-Agent 识别出的客户端。": "Clients detected from the request User-Agent.",
  "网关实际选用的厂商和模型，失败请求也计入。": "Provider/model the gateway actually used, failures included.",
  "上游拒绝服务时（限流 429、额度耗尽、容量打满 503/529、5xx、网络错误），网关在同一次请求内换到下一个可用上游。请求自身的问题（400/401/403/404/413/422）原样返回，不改道。额度按网关自己的请求账本估算，不查询厂商的真实余额，因为各家都没有这个接口。": "When an upstream refuses (429 rate limit, quota gone, 503/529 at capacity, other 5xx, network error) the gateway moves to the next usable upstream inside the same request. A problem with the request itself (400/401/403/404/413/422) is returned as is, with no reroute. Spend is estimated from the gateway's own request ledger; providers have no balance API to ask.",
  "进程内的实时统计：每个模型的请求数、错误率和延迟估计。错误率超过 15% 的模型在排序时排到同厂商的健康模型之后，不会被剔除。延迟只作排序参考，不参与健康判定。": "Live in-process metrics per model: requests, error rate and a latency estimate. A model above 15% errors sorts after the healthy models of the same provider; it is never removed. Latency is a ranking hint only and does not count as health.",
  "每行是一条到达网关的请求：客户端请求的模型、网关实际选用的厂商和模型、结果与耗时。每 3 秒自动刷新。": "One row per request that reached the gateway: the model asked for, the provider/model actually used, the outcome and how long it took. Refreshes every 3 seconds.",
  "每个意图的请求数、tokens、缓存命中、错误与平均分。比率的分子和分母在同一行，方便核对评分权重。": "Requests, tokens, cache hits, errors and the average score per intent. Numerator and denominator sit on one row, for checking the scoring weights.",
  // agents
  "能接哪些 Agent": "Which agents can connect",
  "网关同时讲 OpenAI 和 Anthropic 两种协议。把 Agent 的 base URL 指过来就行，上游用什么协议由网关处理。": "The gateway speaks both OpenAI and Anthropic protocols. Point the agent's base URL here; the gateway handles the upstream protocol.",
  "Anthropic 兼容端点 ·": "Anthropic-compatible endpoint ·",
  "Responses 协议 ·": "Responses protocol ·",
  "OpenAI 协议 ·": "OpenAI protocol ·",
  "安装 xylem CLI": "Install the xylem CLI",
  "从 GitHub Releases 安装（macOS / Linux，不需要网关在运行）：": "Install from GitHub Releases (macOS / Linux; the gateway does not need to run):",
  "一条命令把命令行工具装到": "One command installs the CLI to",
  "，之后用它选择 Agent 与模型并写入配置（Claude Code / Codex CLI），无需再手动改 JSON/TOML。": "; then pick an agent and a model and write the config (Claude Code / Codex CLI) without editing JSON/TOML by hand.",
  "指定版本，": " pins a version,",
  "指定目录；默认装到": " sets the directory; the default is",
  "平台密钥": "Platform key",
  "设置后，客户端请求网关时必须携带这个 key。网关再用各厂商已保存的 key 转发上游，客户端接触不到上游 key。留空表示不鉴权。": "Once set, clients must send this key to the gateway. The gateway then calls upstream with each provider's stored key, so clients never see it. Leave empty for no auth.",
  "输入新密钥": "Enter a new key",
  "获取密钥": "Get API key",
  "脚本会写入": "The installer writes the",
  "的 env（ANTHROPIC_BASE_URL 指向网关，API Key 由网关透传上游）。也可手动设置环境变量：": " env block (ANTHROPIC_BASE_URL points at the gateway; the API key is passed through to the upstream). Or set the environment variables yourself:",

  // drawer / modal
  "测试连接": "Test connection",
  "手动输入模型名称": "Enter the model name",
  "选择内置厂商会自动填充，也可以手填自定义地址。": "Choosing a built-in provider fills the form; a custom URL works too.",
  "请求上游时的默认鉴权。同一厂商有多个账号时在下方添加，失败会自动切换。": "Default credential for upstream calls. Add more accounts below for one provider; a failure switches to the next.",

  // toolkit
  "从本地文件导入工具包，支持两种格式：": "Import a toolkit from a local file. Two formats:",
  "— 技能目录文件（包含技能列表和元数据）": " — a skill catalog (skill list plus metadata)",
  "— 单个技能文件（会自动创建目录结构）": " — a single skill file (the directory layout is created for you)",
  "当前工具包的源目录：": "Toolkit source directory:",
  "指定自定义路径。": "sets a custom path.",
  "API 密钥": "API key",
  "export ANTHROPIC_AUTH_TOKEN=\"&lt;你的 API Key&gt;\"": "export ANTHROPIC_AUTH_TOKEN=\"&lt;your API key&gt;\"",
  "可用环境变量": "Set",
  "# 未知模型名由网关按智能选型处理": "# unknown model names are handled as smart selection by the gateway"

};

// Default to Chinese; only an explicit toggle or config.language changes it.
let LANG = localStorage.getItem("xylem.lang") || "zh";

const EN_T = {};
Object.keys(EN).forEach(k => { EN_T[k.trim()] = EN[k]; });

function tr(s) {
  if (LANG === "zh") return s;
  return EN[s] !== undefined ? EN[s] : s;
}

function localizeDom(root) {
  if (LANG === "zh") return;
  const base = root || document.body;
  const walker = document.createTreeWalker(base, NodeFilter.SHOW_TEXT);
  const nodes = [];
  while (walker.nextNode()) nodes.push(walker.currentNode);
  nodes.forEach(n => {
    const raw = n.nodeValue;
    const key = raw.trim();
    if (!key) return;
    const hit = EN_T[key];
    if (hit !== undefined) {
      const lead = raw.match(/^\s*/)[0], tail = raw.match(/\s*$/)[0];
      n.nodeValue = lead + hit + tail;
    }
  });
  base.querySelectorAll("[placeholder]").forEach(el => {
    const hit = EN[el.getAttribute("placeholder")];
    if (hit !== undefined) el.setAttribute("placeholder", hit);
  });
  base.querySelectorAll("[title]").forEach(el => {
    const hit = EN[el.getAttribute("title")];
    if (hit !== undefined) el.setAttribute("title", hit);
  });
  base.querySelectorAll("[data-i18n-html]").forEach(el => {
    const hit = EN[el.getAttribute("data-i18n-html")];
    if (hit !== undefined) el.innerHTML = hit;
  });
}

function applyLang() {
  document.documentElement.lang = LANG === "zh" ? "zh-CN" : "en";
  const btn = document.getElementById("btnLang");
  if (btn) btn.textContent = LANG === "zh" ? "EN" : "中文";
  localizeDom();
}

async function toggleLang() {
  LANG = LANG === "zh" ? "en" : "zh";
  localStorage.setItem("xylem.lang", LANG);
  try {
    if (config) {
      config.language = LANG;
      await api("/api/config", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(config) });
    }
  } catch (e) { /* failing to persist the preference must not block switching */ }
  location.reload();
}


/* ---------- basics ---------- */
function toast(msg, isError) {
  const el = $("toast");
  el.textContent = msg;
  el.className = "toast" + (isError ? " error show" : " show");
  setTimeout(() => { el.className = "toast"; }, 1800);
}

async function api(url, options) {
  const res = await fetch(url, options);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    const msg = (data.error && data.error.message) ? data.error.message : ("HTTP " + res.status);
    throw new Error(msg);
  }
  return data;
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
}

/* ---------- copy ---------- */
function fallbackCopy(text) {
  // insecure context or clipboard API rejected: hidden textarea + execCommand
  return new Promise((resolve, reject) => {
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand("copy"); } catch (e) { /* fallthrough */ }
    document.body.removeChild(ta);
    ok ? resolve() : reject(new Error("copy failed"));
  });
}

function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    return navigator.clipboard.writeText(text).catch(() => fallbackCopy(text));
  }
  return fallbackCopy(text);
}

function codeBlockText(block) {
  // skip the copy button label; keep everything else verbatim (prompt prefix, dynamic address span)
  let txt = "";
  block.childNodes.forEach(n => {
    if (n.nodeType === Node.TEXT_NODE) txt += n.textContent;
    else if (n.nodeType === Node.ELEMENT_NODE && !n.classList.contains("copy-btn")) txt += n.textContent;
  });
  return txt;
}

function wireCopyButtons() {
  document.querySelectorAll(".code-block").forEach(block => {
    if (block.querySelector(".copy-btn")) return;
    const btn = document.createElement("button");
    btn.className = "btn small ghost copy-btn";
    btn.type = "button";
    btn.innerHTML = '<svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/></svg><span class="copy-label">' + tr("复制") + '</span>';
    btn.onclick = () => {
      copyText(codeBlockText(block)).then(() => {
        btn.querySelector(".copy-label").textContent = tr("已复制");
        btn.classList.add("copied");
        setTimeout(() => { btn.querySelector(".copy-label").textContent = tr("复制"); btn.classList.remove("copied"); }, 1600);
      }).catch(() => toast(tr("复制失败，请手动选择文本"), true));
    };
    block.appendChild(btn);
  });
}

function fmtCost(c) {
  const n = Number(c);
  if (!isFinite(n)) return "–";
  if (n >= 1) return "$" + n.toFixed(2);
  return "$" + n.toFixed(3);
}

function fmtQuality(q) {
  const n = Number(q);
  if (!isFinite(n)) return "–";
  return (n * 100).toFixed(0) + "%";
}

/* ---------- load and render ---------- */
async function loadConfig() {
  try {
    config = await api("/api/config");
    providers = config.providers || [];
    if (!localStorage.getItem("xylem.lang") && config && config.language) {
      LANG = config.language;
    }
    applyLang();
    renderProviders();
    renderAgentView();
  } catch (e) {
    $("providerList").innerHTML = '<div class="empty-state"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="10"/><path d="M12 8v4M12 16h.01"/></svg><div>' + tr("加载配置失败：") + escapeHtml(e.message) + '</div>';
    toast(tr("加载配置失败：") + e.message, true);
  }
}

function avatarClass(t) {
  if (t === "openai") return "openai";
  if (t === "anthropic") return "anthropic";
  return "other";
}
function avatarInitial(name) {
  return (name || "?").charAt(0).toUpperCase();
}

function renderProviders() {
  $("providerCount").textContent = providers.length;
  const list = $("providerList");
  if (!providers.length) {
    list.innerHTML = '<div class="empty-state"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 2 3 7v10l9 5 9-5V7l-9-5Z"/><path d="m3.3 7 8.7 5 8.7-5M12 22V12"/></svg><div>暂无厂商，点击「新增厂商」添加第一个上游。</div></div>';
    return;
  }
  list.innerHTML = "";
  providers.forEach(p => {
    const card = document.createElement("div");
    card.className = "provider" + (p.enabled === false ? " is-disabled" : "");
    card.setAttribute("data-provider", p.name);
    // 拖动卡片即可改优先级：providers 数组顺序就是网关的尝试顺序。
    card.draggable = true;
    const models = p.models || [];
    let rows = "";
    if (models.length) {
      rows = models.map(m => `
        <tr class="${m.enabled === false ? "row-disabled" : ""}" draggable="true"
            data-drag-model="${encodeURIComponent(m.name)}" data-drag-provider="${encodeURIComponent(p.name)}">
          <td><span class="drag-handle" title="拖动调整次序"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><circle cx="9" cy="5" r="1"/><circle cx="9" cy="12" r="1"/><circle cx="9" cy="19" r="1"/><circle cx="15" cy="5" r="1"/><circle cx="15" cy="12" r="1"/><circle cx="15" cy="19" r="1"/></svg></span><span class="m-name">${escapeHtml(m.name)}</span></td>
          <td>${escapeHtml(m.display || m.name)}</td>
          <td>
            <span class="quality-bar">
              <span class="quality-track"><span class="quality-fill" style="width:${Math.min(100, Math.max(0, Number(m.quality) * 100 || 0))}%"></span></span>
              <span class="muted" style="font-size:12px;">${fmtQuality(m.quality)}</span>
            </span>
          </td>
          <td class="num">${fmtCost(m.cost)}</td>
          <td class="num">${Number(m.latency_ms) || 0}</td>
          <td class="num muted">${Number(m.max_context) ? Number(m.max_context).toLocaleString() : "–"}</td>
          <td>
            <label class="switch" title="启用/停用模型" data-toggle-model="${encodeURIComponent(p.name)}/${encodeURIComponent(m.name)}">
              <input type="checkbox" aria-label="启用/停用模型 ${escapeHtml(m.name)}" ${m.enabled === false ? "" : "checked"}><span class="track"></span><span class="thumb"></span>
            </label>
          </td>
          <td class="order-cell">
            <button class="btn small ghost" type="button" title="上移（同分时优先）" data-move-model="up" data-model-provider="${encodeURIComponent(p.name)}" data-move-model-name="${encodeURIComponent(m.name)}"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg></button>
            <button class="btn small ghost" type="button" title="下移" data-move-model="down" data-model-provider="${encodeURIComponent(p.name)}" data-move-model-name="${encodeURIComponent(m.name)}"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M19 12l-7 7-7-7"/></svg></button>
            <button class="btn small danger" data-del-model="${encodeURIComponent(m.name)}" data-model-provider="${encodeURIComponent(p.name)}">删除</button>
          </td>
        </tr>`).join("");
    } else {
      rows = '<tr><td colspan="8" class="muted" style="text-align:center;padding:14px;">暂无模型，点击下方「添加模型」</td></tr>';
    }
    card.innerHTML = `
      <div class="provider-head">
        <div class="provider-id">
          <div class="provider-avatar ${avatarClass(p.api_type)}">${escapeHtml(avatarInitial(p.name))}</div>
          <div>
            <div class="provider-name">${escapeHtml(p.name)}</div>
            <div class="provider-meta mono">${escapeHtml(p.base_url || "")}</div>
          </div>
        </div>
        <div class="provider-actions">
          <label class="switch" title="启用/停用厂商" data-toggle-provider="${encodeURIComponent(p.name)}">
            <input type="checkbox" aria-label="启用/停用厂商 ${escapeHtml(p.name)}" ${p.enabled === false ? "" : "checked"}><span class="track"></span><span class="thumb"></span>
          </label>
          <span class="api-type ${p.api_type === "anthropic" ? "anthropic" : p.api_type === "openai" ? "openai" : ""}">${escapeHtml(p.api_type || "unknown")}</span>
          <span class="count-badge">${models.length} ${LANG === "zh" ? "模型" : (models.length === 1 ? "model" : "models")}</span>
          ${(p.accounts || []).length ? '<span class="count-badge">' + p.accounts.length + (LANG === "zh" ? " 账号" : " accounts") + '</span>' : ''}
          <span class="muted" style="font-size:11px;">${Number(p.timeout_ms) || 0}ms</span>
          <button class="btn small ghost" type="button" title="上移（提高优先级）" data-move-provider="up" data-move-name="${encodeURIComponent(p.name)}"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg></button>
          <button class="btn small ghost" type="button" title="下移（降低优先级）" data-move-provider="down" data-move-name="${encodeURIComponent(p.name)}"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 5v14M19 12l-7 7-7-7"/></svg></button>
          <button class="btn small ghost" data-edit-provider="${encodeURIComponent(p.name)}">编辑</button>
          <button class="btn small danger" data-del-provider="${encodeURIComponent(p.name)}">删除厂商</button>
        </div>
      </div>
      <div class="provider-body">
        <div class="table-scroll"><table class="stat-table">
          <thead>
            <tr><th style="width:22%;">模型</th><th style="width:16%;">显示名</th><th style="width:13%;">质量</th><th style="width:11%;">成本</th><th style="width:9%;">延迟ms</th><th style="width:12%;">上下文</th><th style="width:52px;">启用</th><th style="width:60px;"></th></tr>
          </thead>
          <tbody>${rows}</tbody>
        </table></div>
        <div style="margin-top:12px;">
          <button class="btn btn--secondary btn--sm" data-add-model="${encodeURIComponent(p.name)}"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12h14M12 5v14"/></svg>添加模型</button>
        </div>
      </div>`;
    list.appendChild(card);
  });
  localizeDom();
}

/* ---------- health check ---------- */
async function checkHealth() {
  const dot = $("healthDot"), txt = $("healthText");
  try {
    const res = await fetch("/health");
    if (res.ok) {
      dot.className = "pulse";
      txt.textContent = tr("运行正常");
    } else {
      dot.className = "pulse down";
      txt.textContent = (LANG === "zh" ? "异常 (" : "error (") + res.status + ")";
    }
  } catch (e) {
    dot.className = "pulse down";
    txt.textContent = tr("无法连接");
  }
}

/* ---------- actions ---------- */
/* ---------- account editor ---------- */
let accountSeq = 0;

function addAccountRow(name, key, weight) {
  const box = $("accountsList");
  const row = document.createElement("div");
  row.className = "account-row";
  row.style.cssText = "display:flex;gap:6px;margin-bottom:6px;align-items:center;";
  accountSeq++;
  row.innerHTML = `
    <input placeholder="账号名" value="${escapeHtml(name || "")}" style="width:100px;flex-shrink:0;">
    <input placeholder="密钥" type="password" value="${escapeHtml(key || "")}" style="flex:1;">
    <input placeholder="权重" type="number" min="1" value="${weight || 1}" style="width:64px;flex-shrink:0;">
    <button class="btn small danger" type="button" title="删除账号"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M18 6 6 18M6 6l12 12"/></svg></button>`;
  row.querySelector("button").onclick = () => row.remove();
  box.appendChild(row);
}

function readAccounts() {
  const out = [];
  document.querySelectorAll("#accountsList .account-row").forEach(r => {
    const inputs = r.querySelectorAll("input");
    const name = inputs[0].value.trim();
    const key = inputs[1].value.trim();
    const w = parseInt(inputs[2].value || "1", 10);
    if (key) out.push({ name, api_key: key, weight: w > 0 ? w : 1 });
  });
  return out;
}

function resetAccountsEditor() {
  $("accountsList").innerHTML = "";
  addAccountRow("", "", 1);
}
const PRESETS = {
  openai:    { name: "openai",    api_type: "openai",    base_url: "https://api.openai.com/v1",
               console: "https://platform.openai.com/api-keys" },
  anthropic: { name: "anthropic", api_type: "anthropic", base_url: "https://api.anthropic.com/v1",
               console: "https://console.anthropic.com/settings/keys" },
  opencode:  { name: "opencode",  api_type: "openai",    base_url: "https://opencode.ai/inference/go/v1",
               console: "https://opencode.ai/console/account?from=%2Fconsole%2Forg_01M6B250BA5Z585TP5RXWQ2QKV%2Fsettings" },
};

function applyPreset() {
  const p = PRESETS[$("pPreset").value];
  if (!p) {
    // custom: keep the current input, no get-key link to point at
    $("pKeyLink").hidden = true;
    $("pKeyLink").removeAttribute("href");
    return;
  }
  $("pName").value = p.name;
  $("pType").value = p.api_type;
  $("pBase").value = p.base_url;
  if (p.console) {
    $("pKeyLink").href = p.console;
    $("pKeyLink").hidden = false;
  } else {
    $("pKeyLink").hidden = true;
    $("pKeyLink").removeAttribute("href");
  }
}

let editingProvider = null; // null = add mode, string = editing provider name

function openDrawer() {
  editingProvider = null;
  $("drawerTitle").textContent = tr("新增厂商");
  $("btnSubmitProvider").textContent = tr("新增厂商");
  $("providerFormError").classList.remove("show");
  $("pPreset").value = "";
  $("pKeyLink").hidden = true;
  $("pKeyLink").removeAttribute("href");
  $("pName").value = "";
  $("pName").disabled = false;
  $("pType").value = "openai";
  $("pBase").value = "";
  $("pTimeout").value = "60000";
  $("pApiKey").value = "";
  resetAccountsEditor();
  $("testResult").textContent = "";
  $("testResult").className = "test-result";
  $("drawerBackdrop").classList.add("show");
  $("pName").focus();
}

function openEditDrawer(name) {
  const p = (config.providers || []).find(x => x.name === name);
  if (!p) return;
  editingProvider = name;
  $("drawerTitle").textContent = (LANG === "zh" ? "编辑厂商：" : "Edit provider: ") + name;
  $("btnSubmitProvider").textContent = tr("保存");
  $("providerFormError").classList.remove("show");
  $("pPreset").value = "";
  $("pKeyLink").hidden = true;
  $("pKeyLink").removeAttribute("href");
  $("pName").value = p.name;
  $("pName").disabled = false;
  $("pType").value = p.api_type || "openai";
  $("pBase").value = p.base_url || "";
  $("pTimeout").value = String(p.timeout_ms || 60000);
  $("pApiKey").value = "";
  resetAccountsEditor();
  // Pre-fill accounts if present.
  if (p.accounts && p.accounts.length) {
    $("accountsList").innerHTML = "";
    p.accounts.forEach(a => addAccountRow(a.name, "", a.weight));
  }
  $("testResult").textContent = "";
  $("testResult").className = "test-result";
  $("drawerBackdrop").classList.add("show");
}

function closeDrawer() {
  $("drawerBackdrop").classList.remove("show");
  $("providerFormError").classList.remove("show");
}

async function submitProvider() {
  const name = $("pName").value.trim();
  const base = $("pBase").value.trim();
  if (!name || !base) {
    $("providerFormError").textContent = tr("厂商名称和 Base URL 必填");
    $("providerFormError").classList.add("show");
    return;
  }
  const payload = {
    name,
    api_type: $("pType").value,
    base_url: base,
    timeout_ms: parseInt($("pTimeout").value || "60000", 10),
    models: [],
  };
  const accounts = readAccounts();
  if (accounts.length > 0) {
    payload.accounts = accounts;
  } else {
    const key = $("pApiKey").value.trim();
    if (key) payload.api_key = key;
  }
  try {
    if (editingProvider) {
      // Edit mode: PUT to update existing provider.
      await api("/api/providers/" + encodeURIComponent(editingProvider), {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      toast(LANG === "zh" ? "厂商已更新" : "provider updated");
    } else {
      // Add mode: POST to create new provider.
      await api("/api/providers", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload) });
      toast(tr("厂商已添加"));
    }
    closeDrawer();
    $("pApiKey").value = "";
    await loadConfig();
  } catch (e) {
    $("providerFormError").textContent = e.message;
    $("providerFormError").classList.add("show");
  }
}

async function testProvider() {
  if (!editingProvider) {
    $("testResult").textContent = LANG === "zh" ? "请先保存厂商后再测试" : "Save the provider first, then test";
    $("testResult").className = "test-result error";
    return;
  }
  $("testResult").textContent = LANG === "zh" ? "测试中…" : "testing…";
  $("testResult").className = "test-result";
  try {
    const res = await api("/api/providers/" + encodeURIComponent(editingProvider) + "/test", { method: "POST" });
    if (res.ok) {
      $("testResult").textContent = (LANG === "zh" ? "✓ 连接成功" : "✓ connection OK") + " (" + (res.model || "") + ")";
      $("testResult").className = "test-result success";
    } else {
      $("testResult").textContent = (LANG === "zh" ? "✗ 连接失败：" : "✗ failed: ") + (res.error || "unknown");
      $("testResult").className = "test-result error";
    }
  } catch (e) {
    $("testResult").textContent = (LANG === "zh" ? "✗ 测试失败：" : "✗ test failed: ") + e.message;
    $("testResult").className = "test-result error";
  }
}

async function removeProvider(name) {
  if (!confirm(tr("确认删除厂商 ") + name + tr(" 及其全部模型？"))) return;
  try {
    await api("/api/providers/" + encodeURIComponent(name), { method: "DELETE" });
    toast(tr("厂商已删除"));
    await loadConfig();
  } catch (e) { toast(e.message, true); }
}

async function removeModel(provider, model) {
  if (!confirm(tr("确认删除模型 ") + model + tr("？"))) return;
  try {
    await api("/api/models?provider=" + encodeURIComponent(provider) + "&name=" + encodeURIComponent(model), { method: "DELETE" });
    toast(tr("模型已删除"));
    await loadConfig();
  } catch (e) { toast(e.message, true); }
}

async function loadUpstreamModels(provider) {
  const sel = $("mNameSel");
  sel.innerHTML = '<option value="">' + tr("手动输入…") + "</option>";
  sel.title = "";
  $("mName").value = "";
  $("mName").style.display = "none";
  try {
    const res = await api("/api/providers/" + encodeURIComponent(provider) + "/models");
    const ids = (res && res.models) || [];
    ids.forEach(id => {
      const opt = document.createElement("option");
      opt.value = id;
      opt.textContent = id;
      sel.appendChild(opt);
    });
    if (!ids.length) sel.title = tr("该厂商未返回模型列表，请手动输入");
  } catch (e) {
    sel.title = tr("无法获取厂商模型列表，请手动输入");
  }
}

function openModelModal(provider) {
  modelTargetProvider = provider;
  $("modalSub").textContent = tr("为厂商 ") + provider + tr(" 追加模型");
  $("mNameSel").value = ""; $("mName").value = ""; $("mName").style.display = "none"; $("mDisplay").value = "";
  $("mQuality").value = "0.5"; $("mCost").value = "0.01"; $("mLatency").value = "500";
  const adv = document.querySelector("details.adv");
  if (adv) adv.open = false;
  loadUpstreamModels(provider);
  $("modalError").classList.remove("show");
  $("modalBackdrop").classList.add("show");
  $("mName").focus();
}

async function confirmAddModel() {
  const manual = $("mName");
  const name = (manual.style.display === "none" ? $("mNameSel").value : manual.value).trim();
  if (!name || !modelTargetProvider) {
    $("modalError").textContent = tr("模型名称必填");
    $("modalError").classList.add("show");
    return;
  }
  // Window / output / image support are not asked here: the gateway fills them
  // from the model table by name, so the name is all a user has to know.
  const model = {
    name,
    display: $("mDisplay").value.trim(),
    quality: parseFloat($("mQuality").value || "0.5"),
    cost: parseFloat($("mCost").value || "0.01"),
    latency_ms: parseInt($("mLatency").value || "500", 10),
  };
  try {
    await api("/api/models", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ provider: modelTargetProvider, model }),
    });
    toast(tr("模型已添加"));
    $("modalBackdrop").classList.remove("show");
    await loadConfig();
  } catch (e) {
    $("modalError").textContent = e.message;
    $("modalError").classList.add("show");
  }
}

async function persistConfig() {
  await api("/api/config", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(config) });
}

/* ---------- ordering: providers array order IS the priority ---------- */
async function commitOrder(msg) {
  try {
    await persistConfig();
    providers = config.providers || [];
    renderProviders();
    toast(msg);
  } catch (e) {
    toast(tr("保存失败：") + e.message, true);
    await loadConfig();
  }
}

function reorderByName(list, dragName, targetName) {
  const from = list.findIndex(x => x.name === dragName);
  const to = list.findIndex(x => x.name === targetName);
  if (from < 0 || to < 0 || from === to) return false;
  const [item] = list.splice(from, 1);
  list.splice(to, 0, item);
  return true;
}

async function moveProvider(name, delta) {
  const list = config.providers || [];
  const i = list.findIndex(p => p.name === name), j = i + delta;
  if (i < 0 || j < 0 || j >= list.length) return;
  const [p] = list.splice(i, 1);
  list.splice(j, 0, p);
  await commitOrder(tr("优先级已更新"));
}

async function moveModel(provider, name, delta) {
  const p = (config.providers || []).find(x => x.name === provider);
  if (!p) return;
  const list = p.models || [];
  const i = list.findIndex(m => m.name === name), j = i + delta;
  if (i < 0 || j < 0 || j >= list.length) return;
  const [m] = list.splice(i, 1);
  list.splice(j, 0, m);
  await commitOrder(tr("模型顺序已更新"));
}

let dragItem = null;

document.addEventListener("dragstart", e => {
  const row = e.target.closest("tr[data-drag-model]");
  if (row) {
    dragItem = { kind: "model", provider: decodeURIComponent(row.dataset.dragProvider), name: decodeURIComponent(row.dataset.dragModel) };
    e.dataTransfer.effectAllowed = "move";
    row.classList.add("dragging");
    return;
  }
  const card = e.target.closest(".provider");
  if (card) {
    dragItem = { kind: "provider", name: card.dataset.provider };
    e.dataTransfer.effectAllowed = "move";
    card.classList.add("dragging");
  }
});

document.addEventListener("dragend", () => {
  document.querySelectorAll(".dragging, .drop-target").forEach(el => el.classList.remove("dragging", "drop-target"));
  dragItem = null;
});

document.addEventListener("dragover", e => {
  if (!dragItem) return;
  const target = dragItem.kind === "provider" ? e.target.closest(".provider") : e.target.closest("tr[data-drag-model]");
  if (!target) return;
  if (dragItem.kind === "model" && decodeURIComponent(target.dataset.dragProvider) !== dragItem.provider) return;
  e.preventDefault();
  document.querySelectorAll(".drop-target").forEach(el => el.classList.remove("drop-target"));
  target.classList.add("drop-target");
});

document.addEventListener("drop", async e => {
  if (!dragItem) return;
  e.preventDefault();
  if (dragItem.kind === "provider") {
    const target = e.target.closest(".provider");
    if (target && reorderByName(config.providers || [], dragItem.name, target.dataset.provider)) {
      await commitOrder(tr("优先级已更新"));
    }
    return;
  }
  const row = e.target.closest("tr[data-drag-model]");
  if (!row || decodeURIComponent(row.dataset.dragProvider) !== dragItem.provider) return;
  const p = (config.providers || []).find(x => x.name === dragItem.provider);
  if (p && reorderByName(p.models || [], dragItem.name, decodeURIComponent(row.dataset.dragModel))) {
    await commitOrder(tr("模型顺序已更新"));
  }
});

/* ---------- enable/disable switches ---------- */
document.addEventListener("change", async e => {
  const t = e.target;
  const prov = t.closest("[data-toggle-provider]");
  if (prov) {
    const name = decodeURIComponent(prov.dataset.toggleProvider);
    const p = (config.providers || []).find(x => x.name === name);
    if (!p) return;
    p.enabled = t.checked;
    const card = prov.closest(".provider");
    if (card) card.classList.toggle("is-disabled", !t.checked);
    try {
      await persistConfig();
      toast(tr(t.checked ? "已启用厂商 " : "已停用厂商 ") + name);
    } catch (err) { toast(tr("保存失败：") + err.message, true); }
    return;
  }
  const model = t.closest("[data-toggle-model]");
  if (model) {
    const path = decodeURIComponent(model.dataset.toggleModel);
    const idx = path.indexOf("/");
    const pn = path.slice(0, idx), mn = path.slice(idx + 1);
    const p = (config.providers || []).find(x => x.name === pn);
    const m = p && (p.models || []).find(x => x.name === mn);
    if (!m) return;
    m.enabled = t.checked;
    const tr = model.closest("tr");
    if (tr) tr.classList.toggle("row-disabled", !t.checked);
    try {
      await persistConfig();
      toast(tr(t.checked ? "已启用模型 " : "已停用模型 ") + mn);
    } catch (err) { toast(tr("保存失败：") + err.message, true); }
    return;
  }
});

/* ---------- platform key ---------- */
async function setPlatformKey(key) {
  const cf = JSON.parse(JSON.stringify(config || {}));
  cf.api_key = key;
  await api("/api/config", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(cf) });
  await loadConfig();
}

$("btnSavePlatformKey").onclick = async () => {
  const k = $("platformKey").value.trim();
  if (!k) { toast(tr("请输入密钥，或点击「生成随机密钥」"), true); return; }
  try {
    await setPlatformKey(k);
    $("platformKey").value = "";
    toast(tr("平台密钥已保存"));
  } catch (e) { toast(tr("保存失败：") + e.message, true); }
};

$("btnGenPlatformKey").onclick = () => {
  const bytes = new Uint8Array(18);
  crypto.getRandomValues(bytes);
  const hex = Array.from(bytes).map(b => b.toString(16).padStart(2, "0")).join("");
  $("platformKey").value = "sk-xylem-" + hex;
  $("platformKey").type = "text";
  $("btnTogglePlatformKey").textContent = "隐藏";
  toast(tr("已生成，点击「保存密钥」生效"));
};

$("btnClearPlatformKey").onclick = async () => {
  if (!confirm(tr("清除平台密钥？清除后所有客户端无需鉴权即可访问。"))) return;
  try { await setPlatformKey(""); toast(tr("已清除平台密钥")); }
  catch (e) { toast(tr("清除失败：") + e.message, true);; }
};

$("btnTogglePlatformKey").onclick = () => {
  const inp = $("platformKey");
  const show = inp.type === "password";
  inp.type = show ? "text" : "password";
  $("btnTogglePlatformKey").textContent = tr(show ? "隐藏" : "显示");
};

/* ---------- event bindings ---------- */
$("btnAddProvider").onclick = openDrawer;
$("btnCloseDrawer").onclick = closeDrawer;
$("btnCancelProvider").onclick = closeDrawer;
$("btnSubmitProvider").onclick = submitProvider;
$("btnTestProvider").onclick = testProvider;
$("btnToggleKey").onclick = () => {
  const inp = $("pApiKey");
  const show = inp.type === "password";
  inp.type = show ? "text" : "password";
  $("btnToggleKey").textContent = tr(show ? "隐藏" : "显示");
};
$("drawerBackdrop").onclick = e => { if (e.target === $("drawerBackdrop")) closeDrawer(); };
$("btnAddAccount").onclick = () => addAccountRow("", "", 1);
$("pPreset").onchange = applyPreset;
$("mNameSel").onchange = () => {
  const v = $("mNameSel").value;
  const manual = $("mName");
  if (!v) {
    manual.style.display = "";
    manual.value = "";
    manual.focus();
    return;
  }
  manual.style.display = "none";
  manual.value = v;
  if (!$("mDisplay").value.trim()) $("mDisplay").value = v;
};

$("btnCancelModel").onclick = () => $("modalBackdrop").classList.remove("show");
$("btnConfirmModel").onclick = confirmAddModel;
$("modalBackdrop").onclick = e => { if (e.target === $("modalBackdrop")) $("modalBackdrop").classList.remove("show"); };
document.addEventListener("keydown", e => {
  if (e.key === "Escape") {
    $("modalBackdrop").classList.remove("show");
    closeDrawer();
  }
});

function renderAgentView() {
  const origin = window.location.origin;
  $("installCmd").textContent = "curl -fsSL " + origin + "/install | bash";
  $("envBase").textContent = origin;
  // platform key status
  const hasPlatformKey = !!(config && config.api_key);
  $("platformKeyHint").textContent = tr(hasPlatformKey ? "已启用鉴权（客户端需携带平台密钥）" : "未设置（所有客户端可直接访问）");
  $("platformKey").value = "";
  const models = [];
  (providers || []).forEach(p => (p.models || []).forEach(m => models.push({ provider: p.name, m })));
  $("agentModelCount").textContent = LANG === "zh" ? ("共 " + models.length + " 个模型 · " + providers.length + " 个厂商") : (models.length + " models · " + providers.length + " providers");
  const box = $("agentModels");
  if (!models.length) {
    box.innerHTML = '<div class="empty-state"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 2 3 7v10l9 5 9-5V7l-9-5Z"/><path d="m3.3 7 8.7 5 8.7-5M12 22V12"/></svg><div>暂无模型，请先在「厂商与模型」中添加。</div></div>';
    return;
  }
  box.innerHTML = models.map(x => `
    <div class="model-row" style="grid-template-columns:1.3fr 1.1fr 0.8fr 0.8fr;">
      <span class="m-name">${escapeHtml(x.m.name)}</span>
      <span class="muted">${escapeHtml(x.provider)}</span>
      <span class="quality-bar"><span class="quality-track"><span class="quality-fill" style="width:${Math.min(100, Math.max(0, Number(x.m.quality) * 100 || 0))}%"></span></span></span>
      <span class="muted">${fmtCost(x.m.cost)}</span>
    </div>`).join("");
  wireCopyButtons();
  localizeDom();
}

/* ---------- request stats ---------- */
const STAT_BADGE = { ok: ["ok", "成功"], error: ["err", "失败"], rejected: ["rej", "拒绝"] };

// Health rows come from the gateway's in-process counters (not the ledger), so they cover only the
// current process lifetime. Degraded rows sort first so a problem is visible without scrolling.
function renderHealth(h) {
  const keys = Object.keys(h || {});
  if (!keys.length) {
    $("statHealth").innerHTML = '<span class="muted">暂无数据</span>';
    return;
  }
  keys.sort((a, b) => {
    const ha = h[a].healthy ? 1 : 0, hb = h[b].healthy ? 1 : 0;
    if (ha !== hb) return ha - hb;
    return (h[b].requests || 0) - (h[a].requests || 0);
  });
  $("statHealth").innerHTML = `
    <table class="stat-table">
      <thead><tr>
        <th>厂商 / 模型</th><th class="num" style="width:80px;">请求</th>
        <th class="num" style="width:90px;">错误率</th><th class="num" style="width:100px;">延迟估计</th>
        <th style="width:90px;">状态</th><th style="width:120px;">冷却</th>
      </tr></thead>
      <tbody>${keys.map(k => {
        const v = h[k] || {};
        const rate = Math.round((v.error_rate || 0) * 100);
        const badge = v.healthy
          ? '<span class="badge ok">健康</span>'
          : '<span class="badge err">降级</span>';
        let cooldown = '–';
        if (v.cooldown_until) {
          const until = new Date(v.cooldown_until);
          const now = new Date();
          const diff = Math.ceil((until - now) / 1000);
          if (diff > 0) {
            const mins = Math.floor(diff / 60);
            const secs = diff % 60;
            const timeStr = mins > 0 ? `${mins}m${secs}s` : `${secs}s`;
            const level = v.cooldown_level || 1;
            const reason = v.hard_reason ? ` (${v.hard_reason})` : '';
            cooldown = `<span class="badge err">L${level} ${timeStr}${reason}</span>`;
          }
        }
        return `<tr>
          <td class="mono" style="white-space:nowrap;">${escapeHtml(k)}</td>
          <td class="num">${v.requests || 0}</td>
          <td class="num">${rate}%</td>
          <td class="num">${v.latency_ms ? v.latency_ms + " ms" : "–"}</td>
          <td>${badge}</td>
          <td>${cooldown}</td>
        </tr>`;
      }).join("")}</tbody>
    </table>`;
}

async function loadStats() {
  try {
    // One page refresh, two endpoints: /api/stats carries the traffic, /api/fallback the reroute
    // story. A gateway older than the fallback feature answers 404 there, which must not blank
    // the stats page.
    const [s, fb] = await Promise.all([
      api("/api/stats"),
      api("/api/fallback").catch(() => null),
    ]);
    renderStats(s);
    renderFallback(fb);
    $("statsUpdated").textContent = tr("更新于 ") + new Date().toLocaleTimeString();
  } catch (e) {
    $("statRecent").innerHTML = '<div class="empty-state"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 2 3 7v10l9 5 9-5V7l-9-5Z"/><path d="m3.3 7 8.7 5 8.7-5M12 22V12"/></svg><div>' + tr("无法读取统计：") + escapeHtml(e.message) + "</div>";
  }
}

function fmtNum(n) {
  return Number(n || 0).toLocaleString("en-US");
}

function pct(part, total) {
  if (!total) return "–";
  return Math.round((part / total) * 100) + "%";
}

// scoreDetail 把「为什么选这个模型」摊开：带内/带外 + 各加权项，直接对应 docs/design/routing.md 的公式。
function scoreDetail(b) {
  if (!b) return "";
  const n = (v) => Number(v || 0).toFixed(3);
  return `评分 ${n(b.score)} · ${b.in_band ? "带内" : "带外"} · 质量 ${b.quality} · 成本项 +${n(b.cost_term)} · 延迟项 +${n(b.latency_term)} · 健康惩罚 -${n(b.health_penalty)}`;
}

function renderStats(s) {
  const recent = s.recent || [];
  const okLat = recent.filter(r => r.status === "ok" && r.latency_ms > 0).map(r => r.latency_ms);
  const avg = okLat.length ? Math.round(okLat.reduce((a, b) => a + b, 0) / okLat.length) : 0;
  const tokens = recent.reduce((a, r) => a + (r.tokens_in || 0) + (r.tokens_out || 0), 0);
  // 缓存命中率只统计最近这批请求里有输入 token 的记录；上游不报缓存时显示 “–”。
  const inTokens = recent.reduce((a, r) => a + (r.tokens_in || 0), 0);
  const cachedIn = recent.reduce((a, r) => a + (r.cached_in || 0), 0);
  const cacheRate = inTokens ? Math.round(cachedIn / inTokens * 100) : 0;
  $("statGrid").innerHTML = `
    <div class="stat-card"><div class="stat-label">总请求</div><div class="stat-value">${s.total}</div><div class="stat-sub">到达网关的次数（含拒绝）</div></div>
    <div class="stat-card"><div class="stat-label">成功</div><div class="stat-value" style="color:#4ade80;">${s.ok}</div><div class="stat-sub">上游正常返回</div></div>
    <div class="stat-card"><div class="stat-label">失败 / 拒绝</div><div class="stat-value" style="color:${s.err ? "#ff8b8e" : "var(--text-1)"};">${s.err}</div><div class="stat-sub">鉴权失败、上游错误等</div></div>
    <div class="stat-card"><div class="stat-label">平均延迟</div><div class="stat-value">${avg ? avg.toLocaleString() + " ms" : "–"}</div><div class="stat-sub">基于最近成功的请求</div></div>
    <div class="stat-card"><div class="stat-label">最近 tokens</div><div class="stat-value">${tokens.toLocaleString()}</div><div class="stat-sub">${LANG === "zh" ? "最近 " + recent.length + " 条合计" : "last " + recent.length + " requests"}</div></div>
    <div class="stat-card"><div class="stat-label">缓存命中</div><div class="stat-value" style="color:${inTokens && cacheRate >= 50 ? "#4ade80" : "var(--text-1)"};">${inTokens ? cacheRate + "%" : "–"}</div><div class="stat-sub">${LANG === "zh" ? "输入缓存 " + cachedIn.toLocaleString() + " / " + inTokens.toLocaleString() : "cached " + cachedIn.toLocaleString() + " / " + inTokens.toLocaleString()}</div></div>`;

  const byClient = s.by_client || {};
  const clientKeys = Object.keys(byClient).sort((a, b) => byClient[b] - byClient[a]);
  $("statClients").innerHTML = clientKeys.length
    ? clientKeys.map(k => `<span class="chip">${escapeHtml(k)} <b>${byClient[k]}</b></span>`).join("")
    : '<span class="muted">暂无请求</span>';

  const intentStats = s.intent_stats || {};
  const intentKeys = Object.keys(intentStats).sort((a, b) => (intentStats[b].requests || 0) - (intentStats[a].requests || 0));
  $("statIntents").innerHTML = intentKeys.length
    ? `<table class="stat-table intent-table">
         <thead><tr><th style="width:90px;">意图</th><th class="num">请求</th><th class="num">输入</th><th class="num">输出</th>
           <th class="num">缓存</th><th class="num">错误</th><th class="num" title="命中模型的平均评分">平均分</th></tr></thead>
         <tbody>${intentKeys.map(k => {
           const v = intentStats[k];
           return `<tr>
             <td class="mono">${escapeHtml(k)}</td>
             <td class="num">${v.requests}</td>
             <td class="num">${fmtNum(v.tokens_in)}</td>
             <td class="num">${fmtNum(v.tokens_out)}</td>
             <td class="num">${v.cached_in ? fmtNum(v.cached_in) + ' <span class="muted">' + pct(v.cached_in, v.tokens_in) + '</span>' : '–'}</td>
             <td class="num">${v.errors || 0}</td>
             <td class="num">${v.score_samples ? v.avg_score.toFixed(2) : '–'}</td>
           </tr>`;
         }).join("")}</tbody>
       </table>`
    : '<span class="muted">暂无请求</span>';

  const byModel = s.by_model || {};
  const modelKeys = Object.keys(byModel).sort((a, b) => byModel[b] - byModel[a]);
  $("statModels").innerHTML = modelKeys.length
    ? modelKeys.map(k => `<span class="chip mono">${escapeHtml(k)} <b>${byModel[k]}</b></span>`).join("")
    : '<span class="muted">暂无请求</span>';

  renderHealth(s.health || {});

  if (!recent.length) {
    $("statRecent").innerHTML = '<div class="empty-state"><svg class="ico" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 2 3 7v10l9 5 9-5V7l-9-5Z"/><path d="m3.3 7 8.7 5 8.7-5M12 22V12"/></svg><div>还没有请求。把 Agent 指向网关，发一条消息，这里就会出现记录。</div>';
    localizeDom();
    return;
  }
  $("statRecent").innerHTML = `
    <table class="stat-table">
      <thead><tr>
        <th style="width:140px;">时间</th><th style="width:110px;">客户端</th><th style="width:80px;">入口</th><th style="width:80px;">意图</th><th style="width:16%;">请求模型</th>
        <th style="width:24%;">实际路由</th><th style="width:70px;">状态</th>
        <th class="num" style="width:80px;">延迟</th><th class="num" style="width:90px;">tokens</th>
      </tr></thead>
      <tbody>${recent.map(r => {
        const [cls, label] = STAT_BADGE[r.status] || ["err", r.status];
        const route = r.provider ? `${escapeHtml(r.provider)}<span class="muted"> / </span>${escapeHtml(r.model)}` : '<span class="muted">未路由</span>';
        const err = r.error ? `<div class="err-cell" title="${escapeHtml(r.error)}">${escapeHtml(r.error)}</div>` : "";
        return `<tr>
          <td class="muted mono">${escapeHtml(r.time)}</td>
          <td class="muted ua-cell" title="${escapeHtml(r.client || "")}">${escapeHtml(r.client || "unknown")}</td>
          <td class="muted">${escapeHtml(r.source || "-")}</td>
          <td class="muted mono">${escapeHtml(r.intent || "–")}</td>
          <td class="mono">${escapeHtml(r.requested || "-")}</td>
          <td class="mono" title="${escapeHtml(scoreDetail(r.score))}">${route}${err}${r.score ? `<span class="muted"> · ${Number(r.score.score).toFixed(2)}</span>` : ""}</td>
          <td><span class="badge ${cls}">${label}</span></td>
          <td class="num">${r.latency_ms ? r.latency_ms + " ms" : "–"}</td>
          <td class="num muted">${(r.tokens_in || 0) + (r.tokens_out || 0) || "–"}</td>
        </tr>`;
      }).join("")}</tbody>
    </table>`;
  localizeDom();
}

/* ---------- fallback (failure-aware rerouting) ---------- */
// The gateway returns reason codes; the labels live here so the console's own language toggle
// decides what the reader sees (the API also ships a localized label, used by CLI/scripts).
const FALLBACK_REASONS = {
  rate_limited: ["限流", "rate limited"],
  quota_exceeded: ["额度耗尽", "quota exhausted"],
  capacity: ["容量打满", "at capacity"],
  upstream_5xx: ["上游 5xx", "upstream 5xx"],
  network: ["网络 / 超时", "network / timeout"],
  client_error: ["请求错误 · 不改道", "request error · not rerouted"],
  budget_exceeded: ["预估额度已超", "over estimate"],
};

function reasonLabel(code) {
  const e = FALLBACK_REASONS[code];
  if (!e) return code || "–";
  return LANG === "zh" ? e[0] : e[1];
}

function renderFallback(fb) {
  const grid = $("fallbackGrid"), box = $("statFallback");
  if (!grid || !box) return;
  if (!fb) {
    grid.innerHTML = "";
    box.innerHTML = '<span class="muted">' + escapeHtml(tr("网关未提供改道统计")) + "</span>";
    return;
  }
  const requests = fb.requests || 0;
  const maxReroutes = fb.max_reroutes === undefined ? "–" : fb.max_reroutes;
  grid.innerHTML = `
    <div class="stat-card"><div class="stat-label">${tr("改道请求")}</div><div class="stat-value">${requests}</div><div class="stat-sub">${tr("首个上游失败后换了上游")}</div></div>
    <div class="stat-card"><div class="stat-label">${tr("改道后成功")}</div><div class="stat-value" style="color:#4ade80;">${fb.served || 0}</div><div class="stat-sub">${tr("最终由另一家答完")}</div></div>
    <div class="stat-card"><div class="stat-label">${tr("全部失败")}</div><div class="stat-value" style="color:${fb.failed ? "#ff8b8e" : "var(--text-1)"};">${fb.failed || 0}</div><div class="stat-sub">${tr("返回最后一个上游的原始错误")}</div></div>
    <div class="stat-card"><div class="stat-label">${tr("改道上限")}</div><div class="stat-value">${maxReroutes}</div><div class="stat-sub">${tr("每次请求最多改道次数")}</div></div>`;

  const reasons = fb.reasons && fb.reasons.length ? fb.reasons : [];
  const recent = fb.recent || [];
  const budget = fb.budget || [];
  if (!requests && !budget.length) {
    box.innerHTML = '<span class="muted">' + escapeHtml(tr("还没有需要改道的请求")) + "</span>";
    return;
  }

  let html = "";
  if (reasons.length) {
    html += `<table class="stat-table">
      <thead><tr><th>${tr("失败原因")}</th><th class="num" style="width:90px;">${tr("次数")}</th></tr></thead>
      <tbody>${reasons.map(r => `<tr>
        <td>${escapeHtml(reasonLabel(r.code))} <span class="muted mono">${escapeHtml(r.code)}</span></td>
        <td class="num">${r.count}</td></tr>`).join("")}</tbody></table>`;
  }
  if (recent.length) {
    html += `<table class="stat-table" style="margin-top:10px;">
      <thead><tr><th style="width:140px;">${tr("时间")}</th><th style="width:14%;">${tr("请求模型")}</th>
        <th>${tr("尝试过（原因）")}</th><th style="width:20%;">${tr("最终命中")}</th></tr></thead>
      <tbody>${recent.map(r => {
        const trace = r.fallback || {};
        const attempts = (trace.attempts || []).map(a =>
          `<span class="mono">${escapeHtml(a.provider)}/${escapeHtml(a.model)}</span> <span class="muted">${escapeHtml(reasonLabel(a.reason))}${a.status ? " " + a.status : ""}</span>`).join("<br>");
        const served = trace.served
          ? `<span class="mono">${escapeHtml(trace.served)}</span>`
          : `<span class="badge err">${tr("全部失败")}</span>`;
        return `<tr>
          <td class="muted mono">${escapeHtml(r.time)}</td>
          <td class="mono">${escapeHtml(r.requested || "-")}</td>
          <td>${attempts || '<span class="muted">–</span>'}</td>
          <td>${served}</td></tr>`;
      }).join("")}</tbody></table>`;
  }
  if (budget.length) {
    html += `<table class="stat-table" style="margin-top:10px;">
      <thead><tr><th>${tr("厂商 / 模型")}</th><th class="num">${tr("今日估算")}</th><th class="num">${tr("本月估算")}</th>
        <th class="num">${tr("日上限")}</th><th class="num">${tr("月上限")}</th><th style="width:110px;">${tr("状态")}</th></tr></thead>
      <tbody>${budget.map(b => `<tr>
        <td class="mono">${escapeHtml(b.provider)}/${escapeHtml(b.model)}</td>
        <td class="num">${fmtNum(b.used_day)}</td>
        <td class="num">${fmtNum(b.used_month)}</td>
        <td class="num muted">${b.day_limit ? fmtNum(b.day_limit) : "–"}</td>
        <td class="num muted">${b.month_limit ? fmtNum(b.month_limit) : "–"}</td>
        <td>${b.over_budget
          ? `<span class="badge err">${tr("已超（估算）")}</span>`
          : `<span class="badge ok">${tr("有余量")}</span>`}</td></tr>`).join("")}</tbody></table>`;
  }
  box.innerHTML = html;
}

const VIEWS = {
  providers: ["厂商与模型", "哪些上游可以调用，按什么顺序尝试"],
  stats: ["请求统计", "每个请求打到了谁，花了多少"],
  agents: ["Agent 接入", "把 Claude Code、Codex 这些客户端指向网关"],
  toolkit: ["工具包", "Agent 能用的技能包。不联网也能导入。"],
};

function showView(v) {
  const item = document.querySelector('.nav-item[data-view="' + v + '"]');
  if (!item) return;
  document.querySelectorAll(".nav-item").forEach(n => {
    n.classList.toggle("active", n === item);
    if (n === item) n.setAttribute("aria-current", "page"); else n.removeAttribute("aria-current");
  });
  $("view" + v.charAt(0).toUpperCase() + v.slice(1)).classList.add("active");
  Object.keys(VIEWS).forEach(k => {
    if (k !== v) $("view" + k.charAt(0).toUpperCase() + k.slice(1)).classList.remove("active");
  });
  $("pageTitle").textContent = tr(VIEWS[v][0]);
  $("pageCrumb").textContent = tr(VIEWS[v][1]);
  closeNavMenu();
  if (v === "stats") loadStats();
  if (v === "toolkit") loadToolkit();
}

// On a phone the tabs sit behind #btnNavMenu; aria-expanded says whether they are out.
function closeNavMenu() {
  const nav = $("viewTabs"), btn = $("btnNavMenu");
  if (!nav) return;
  nav.classList.remove("open");
  if (btn) btn.setAttribute("aria-expanded", "false");
}

const menuBtn = $("btnNavMenu");
if (menuBtn) menuBtn.onclick = () => {
  const open = !$("viewTabs").classList.contains("open");
  $("viewTabs").classList.toggle("open", open);
  menuBtn.setAttribute("aria-expanded", String(open));
};

document.querySelectorAll(".nav-item").forEach(item => {
  item.onclick = e => {
    e.preventDefault();
    showView(item.dataset.view);
    history.replaceState(null, "", "#" + item.getAttribute("href").slice(1));
  };
});

// Direct entry: #viewStats opens the stats view; an unknown hash falls back to the first tab.
const hashView = location.hash.slice(1).replace(/^view/, "").replace(/^./, c => c.toLowerCase());
const initialView = VIEWS[hashView] ? hashView : "providers";
if (initialView !== "providers") showView(initialView);

document.addEventListener("click", e => {
  const t = e.target;
  const mvP = t.closest("[data-move-provider]");
  if (mvP) { moveProvider(decodeURIComponent(mvP.dataset.moveName), mvP.dataset.moveProvider === "up" ? -1 : 1); return; }
  const mvM = t.closest("[data-move-model]");
  if (mvM) {
    moveModel(decodeURIComponent(mvM.dataset.modelProvider), decodeURIComponent(mvM.dataset.moveModelName),
      mvM.dataset.moveModel === "up" ? -1 : 1);
    return;
  }
  const delP = t.closest("[data-del-provider]");
  if (delP) { removeProvider(decodeURIComponent(delP.dataset.delProvider)); return; }
  const editP = t.closest("[data-edit-provider]");
  if (editP) { openEditDrawer(decodeURIComponent(editP.dataset.editProvider)); return; }
  const delM = t.closest("[data-del-model]");
  if (delM) {
    // Provider and name are separate attributes: upstream model ids contain "/"
    // ("coding-zhipu/glm-5.3"), so a "provider/name" string cannot be split.
    // A distinct attribute name keeps the click from matching the provider row.
    removeModel(decodeURIComponent(delM.dataset.modelProvider), decodeURIComponent(delM.dataset.delModel));
    return;
  }
  const addM = t.closest("[data-add-model]");
  if (addM) { openModelModal(decodeURIComponent(addM.dataset.addModel)); return; }
});

wireCopyButtons();
document.getElementById("btnLang").onclick = toggleLang;
loadConfig().catch(() => {});
checkHealth();
setInterval(checkHealth, 15000);
$("btnRefreshStats").onclick = loadStats;
setInterval(() => {
  const v = document.getElementById("viewStats");
  if (v && v.classList.contains("active")) loadStats();
}, 3000);

// ============ Toolkit View ============
async function loadToolkit() {
  try {
    const res = await fetch('/api/toolkit');
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data = await res.json();
    
    const skillList = document.getElementById('skillList');
    const skillCount = document.getElementById('skillCount');
    const toolkitPath = document.getElementById('toolkitPath');
    
    skillCount.textContent = data.skills.length;
    toolkitPath.textContent = data.path || tr('未配置');
    
    if (data.skills.length === 0) {
      skillList.innerHTML = '<div class="empty-state">' + escapeHtml(tr('暂无技能，请导入工具包')) + '</div>';
      return;
    }
    
    skillList.innerHTML = data.skills.map(skill => `
      <div class="skill-card">
        <div class="skill-header">
          <div class="skill-name">${escapeHtml(skill.name)}</div>
          <div class="skill-tier">${escapeHtml(skill.tier)}</div>
        </div>
        <div class="skill-desc">${escapeHtml(skill.description)}</div>
        <div class="skill-meta">
          <span class="skill-domain">${escapeHtml(skill.domain)}</span>
          <span class="skill-scope">${escapeHtml(skill.scope)}</span>
        </div>
        <div class="skill-triggers">
          ${skill.triggers.slice(0, 5).map(t => `<span class="trigger-tag">${escapeHtml(t)}</span>`).join('')}
          ${skill.triggers.length > 5 ? `<span class="trigger-more">+${skill.triggers.length - 5}</span>` : ''}
        </div>
      </div>
    `).join('');
  } catch (err) {
    document.getElementById('skillList').innerHTML = 
      `<div class="empty-state">${escapeHtml(tr('加载失败: ') + err.message)}</div>`;
  }
}

function initToolkitView() {
  const btnSync = document.getElementById('btnSyncToolkit');
  const btnChooseFile = document.getElementById('btnChooseFile');
  const fileImport = document.getElementById('fileImport');
  const importStatus = document.getElementById('importStatus');
  
  // 从 GitHub 同步
  btnSync.onclick = syncToolkitFromGitHub;
  
  // 离线导入
  btnChooseFile.onclick = () => fileImport.click();
  
  fileImport.onchange = async (e) => {
    const file = e.target.files[0];
    if (!file) return;
    
    importStatus.textContent = tr('导入中...');
    importStatus.style.color = 'var(--text-2)';
    
    try {
      const formData = new FormData();
      formData.append('file', file);
      
      const res = await fetch('/api/toolkit/upload', {
        method: 'POST',
        body: formData
      });
      
      if (!res.ok) {
        const err = await res.json();
        throw new Error(err.error || `HTTP ${res.status}`);
      }
      
      const result = await res.json();
      importStatus.textContent = tr('✓ 导入成功: ') + result.message;
      importStatus.style.color = 'var(--green)';
      
      // 刷新技能列表
      loadToolkit();
    } catch (err) {
      importStatus.textContent = tr('✗ 导入失败: ') + err.message;
      importStatus.style.color = 'var(--danger)';
    }
    
    // 清空文件选择
    fileImport.value = '';
  };
}

// 初始化工具包视图
if (document.getElementById('viewToolkit')) {
  initToolkitView();
}

// ============ Router Model Selection ============
// Deliberately absent: /api/route ranks the catalog deterministically (toolkit_rank.go)
// and never calls a model, so there is nothing to configure. A selector here would be a
// control with no effect. Reintroduce this only together with a model-based router.

// 从 GitHub 同步工具包
async function syncToolkitFromGitHub() {
  const statusEl = document.getElementById('importStatus');
  statusEl.textContent = tr('正在从 GitHub 同步...');
  statusEl.style.color = 'var(--text-2)';
  
  try {
    const res = await fetch('/api/toolkit/sync', { method: 'POST' });
    const data = await res.json();
    
    if (!res.ok) throw new Error(data.error || 'Sync failed');
    
    statusEl.textContent = '✓ ' + data.message;
    statusEl.style.color = 'var(--green)';
    
    // 刷新技能列表
    setTimeout(() => loadToolkit(), 1000);
  } catch (err) {
    statusEl.textContent = tr('✗ 同步失败: ') + err.message;
    statusEl.style.color = 'var(--danger)';
  }
}
