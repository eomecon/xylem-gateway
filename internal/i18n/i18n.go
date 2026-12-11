package i18n

import (
	"fmt"
	"os"
	"strings"
)

// supported languages
const (
	Zh = "zh"
	En = "en"
)

var current = ""

// Lang returns the current language (zh / en).
func Lang() string {
	if current == "" {
		current = Detect()
	}
	return current
}

// SetLang explicitly sets the language, ignoring unrecognized values.
func SetLang(lang string) bool {
	l := normalize(lang)
	if l == "" {
		return false
	}
	current = l
	return true
}

// Normalize maps input to zh / en, returning "" when unrecognized.
func Normalize(lang string) string { return normalize(lang) }

func normalize(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch {
	case l == "":
		return ""
	case strings.HasPrefix(l, "zh"), l == "cn", l == "chinese", l == "中文":
		return Zh
	case strings.HasPrefix(l, "en"), l == "english", l == "英文":
		return En
	}
	return ""
}

// Detect checks XYLEM_LANG, LC_ALL, LC_MESSAGES, LANG in order, defaulting to zh.
func Detect() string {
	for _, key := range []string{"XYLEM_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if l := normalize(os.Getenv(key)); l != "" {
			return l
		}
	}
	return Zh
}

// T returns the text for key; falls back to English, then to the key itself.
func T(key string) string {
	if s := lookup(Lang(), key); s != "" {
		return s
	}
	if s := lookup(En, key); s != "" {
		return s
	}
	if s := lookup(Zh, key); s != "" {
		return s
	}
	return key
}

// Tf is the formatted variant of T (formats arguments that need no translation).
func Tf(key string, args ...any) string {
	if len(args) == 0 {
		return T(key)
	}
	return fmt.Sprintf(T(key), args...)
}

func lookup(lang, key string) string {
	if m, ok := catalog[lang]; ok {
		return m[key]
	}
	return ""
}

func build(zh, en map[string]string) map[string]map[string]string {
	return map[string]map[string]string{Zh: zh, En: en}
}

var catalog = build(zhMessages, enMessages)

var zhMessages = map[string]string{
	// common
	"common.configured":    "已配置",
	"common.hidden":        "（已隐藏）",
	"common.not_set":       "未配置",
	"common.installed":     "已安装",
	"common.not_installed": "未安装",
	"common.manual":        "手动输入",

	// setup
	"setup.err":            "错误: %v",
	"setup.models_failed":  "读取网关模型失败: %v",
	"setup.models_hint":    "提示: 网关是否已启动？key 是否正确（--key 或 XYLEM_API_KEY）？",
	"setup.model_warn":     "警告: 模型 %q 不在网关可用模型里（仍会写入，网关会按智能选型处理）",
	"setup.window_catalog": "    窗口: %d / 输出 %d（来自网关目录中该模型的值）\n",
	"setup.window_table":   "    窗口: %d / 输出 %d（来自本地模型表，models.dev 同步）\n",
	"setup.window_auto":    "    窗口: %d（auto 取可用模型里最小的窗口，任何选型都不会超）",
	"setup.window_unknown": "    未找到该模型的窗口信息：不写窗口参数，交给网关按请求决定",
	"setup.table_warn":     "模型表同步失败（联网后 `xylem models sync` 可修复）: %v",
	"setup.unknown_agent":  "未知 agent: %s（支持 claude / codex）",
	"setup.apply_failed":   "[%s] 生成配置失败: %v",
	"setup.header":         "==> %s\n    配置文件: %s\n",
	"setup.preview_start":  "--- 预览开始 ---",
	"setup.preview_end":    "--- 预览结束 ---",
	"setup.confirm_write":  "    写入 %s？[y/N]: ",
	"setup.skipped":        "    已跳过",
	"setup.write_failed":   "    写入失败: %v",
	"setup.written":        "    已写入。凭据来源: %s\n    验证: %s\n",
	"setup.key_no_auth":    "未配置（网关未开启鉴权）",
	"setup.flag_model":     "auto 或具体模型名",
	"setup.flag_gateway":   "网关地址",
	"setup.flag_token":     "设备 token（--key 为兼容别名）",
	"setup.flag_dry":       "只预览",
	"setup.flag_yes":       "跳过确认",

	// models
	"models.usage":       "用法: xylem models [list] | xylem models sync [--from URL|路径]（默认从 models.dev 拉取）",
	"models.header":      "模型表（%d 项）\n  模型                      显示名                              窗口     输出  图像\n",
	"models.empty":       "模型表为空",
	"models.local":       "本地表: %s\n",
	"models.meta":        "来源: %s · 同步于 %s · 本地表: %s\n",
	"models.sync_auto":   "正在从 models.dev 同步模型表…\n",
	"models.sync_ok":     "已同步 %d 项 → %s\n",
	"models.sync_source": "来源: %s\n",
	"models.sync_failed": "同步失败: %v\n",
	"models.unknown_arg": "未知参数: %s\n",
	"models.image_yes":   "支持",
	"models.image_no":    "不支持",
	"cmd.models.short":   "查看或同步模型表（窗口 / 输出 / 图像，来自 models.dev）",

	// status
	"status.gateway":       "网关: %s",
	"status.unavailable":   "  状态: 不可用（%v）",
	"status.key_from":      "  平台 key: 来自 %s",
	"status.key_none":      "  平台 key: 未配置",
	"status.models_failed": "  模型: 读取失败（%v）",
	"status.models_count":  "  可用模型: %d",
	"status.model_row":     "    · %-34s quality %.2f cost %.4f ctx %d",
	"status.config":        "  config: %s",
	"status.model":         "  model : %s",
	"status.base":          "  base  : %s",

	// agents
	"agents.mark_installed":      "✓ %s",
	"agents.mark_installed_bare": "✓ 已安装",
	"agents.mark_missing":        "✗ 未安装",
	"agents.window_removed":      "%s: %s → 移除（未选具体模型，窗口交给网关）",
	"agents.row":                 "%-6s %-12s %-22s %s",
	"agents.config":              "       config: %s",
	"agents.claude.desc":         "Anthropic 协议 · /v1/messages",
	"agents.codex.desc":          "OpenAI Responses 协议 · /v1/responses",
	"agents.opencode.desc":       "OpenAI 兼容 · opencode.json 自定义 provider",
	"agents.hermes.desc":         "OpenAI 兼容 · ~/.hermes/config.yaml 自定义 provider",
	"agents.hermes_env":          ".env 写入 XYLEM_GATEWAY_KEY（%s）",
	"agents.omp.desc":            "OpenAI 兼容 · models.yml 自定义 provider",

	// codex stale process hints
	"codex.stale_appserver":     "⚠ app-server 可能持有旧配置（早于 config.toml 修改）；如 TUI 报 provider 未配置，执行: pkill -f 'codex app-server'",
	"codex.stopped_appserver":   "已停掉旧 codex app-server (pid %d) 以便加载新配置",
	"codex.section_updated":     "[model_providers.xylem] 已更新",
	"codex.section_added":       "[model_providers.xylem] 已新增",
	"codex.env_removed":         "env.ANTHROPIC_API_KEY: 删除空值",
	"opencode.legacy_removed":   "provider.xylem: 旧版配置已移除",
	"opencode.comments_dropped": "原文件的注释会在写入时移除（已备份 .bak）",

	// TUI
	"tui.connecting":           "连接中…",
	"tui.unavailable":          "不可用",
	"tui.online":               "● 在线",
	"tui.key":                  "平台 key: ",
	"tui.loading":              "正在读取网关状态与模型…",
	"tui.need_key":             "网关需要平台 key",
	"tui.key_hint":             "输入后回车确认 · Ctrl+C 退出",
	"tui.gateway_prompt":       "本地网关未启动，请输入远程网关地址",
	"tui.gateway_hint":         "输入地址后回车 · Esc 退出 · 例: http://192.168.1.10:10178",
	"tui.step_agent":           "① 选择 Agent",
	"tui.step_model":           "② 选择模型",
	"tui.step_confirm":         "③ 确认写入",
	"tui.current":              "  当前: ",
	"agents.mark_outdated":     "↑ 可更新 → %s",
	"agents.install_hint":      "未安装或可更新的条目：xylem agents --install <id>（加 --dry-run 只看命令）；TUI 内按 Enter 执行",
	"install.opencode_windows": "Windows 请安装 OpenCode 桌面版：https://opencode.ai/docs/#desktop",
	"install.unknown_agent":    "未知 agent：%s",
	"install.no_command":       "%s 没有可用的安装命令",
	"install.failed":           "%s 安装失败：%v",
	"install.done":             "%s 安装完成",

	"tui.nav_agent":        "↑/↓ 选择 · Enter 下一步 · q 退出",
	"tui.not_installed":    "未安装",
	"tui.press_install":    "Enter 安装",
	"tui.update_available": "↑ %s 可更新",
	"tui.update_hint":      "Enter 更新",
	"tui.installing":       "正在安装 %s …",
	"tui.installing_hint":  "安装脚本在本终端运行，完成后自动继续",
	"tui.install_failed":   "安装失败：%v",

	"tui.nav_model":     "↑/↓ 选择 · Enter 下一步 · Esc 返回",
	"tui.auto_label":    "auto · 智能选型（质量/成本/延迟）",
	"tui.confirm_auto":  "auto（网关智能选型，别名 xylem-auto-1.1）",
	"tui.confirm_ctx":   "%d tokens · 输出 %d（所选模型的真实值）",
	"tui.confirm_warn":  "将修改上述文件（自动备份 .bak-时间戳）",
	"tui.confirm_hint":  "Enter 写入 · Esc 返回",
	"tui.writing":       "正在写入配置…",
	"tui.done":          "✓ 已写入",
	"tui.file":          "文件: ",
	"tui.field_model":   "模型  : ",
	"tui.field_gateway": "网关  : ",
	"tui.field_file":    "文件  : ",
	"tui.field_context": "上下文: ",
	"tui.verify":        "验证: ",
	"tui.enter_exit":    "Enter 退出",
	"tui.failed":        "✗ 操作失败",
	"tui.failed_hint":   "Enter 退出 · 也可用 xylem status 排查",

	// gateway logs
	"log.migrated": "已将旧配置转换为 %s（旧文件保留，可自行删除）",

	// lang subcommand
	"lang.usage":          "用法: xylem lang [zh|en]",
	"lang.current":        "当前语言: %s（来源: %s）",
	"lang.saved":          "已写入 %s: language = %s",
	"lang.failed":         "写入语言失败: %v",
	"lang.source_flag":    "--lang",
	"lang.source_env":     "XYLEM_LANG",
	"lang.source_config":  "config.language",
	"lang.source_system":  "系统语言",
	"lang.source_default": "默认",

	// update
	"update.up_to_date":      "已是最新版本",
	"update.available":       "有新版本 %s（当前 %s）",
	"update.run_upgrade":     "运行 xylem upgrade 更新",
	"update.prompt":          "按 Enter 更新，输入其它内容则跳过：",
	"update.skipped":         "已跳过更新",
	"update.check_failed":    "检查更新失败：%v",
	"update.upgrading":       "正在更新到 %s…",
	"update.asset_missing":   "该版本没有本平台的包：%s",
	"update.download_failed": "下载失败：%v",
	"update.checksum_failed": "校验和不匹配：%v",
	"update.extract_failed":  "解包失败：%v",
	"update.install_failed":  "安装失败：%v",
	"update.done":            "已更新到 %s（%s，旧二进制保留为 .bak-<时间戳>）",

	// superagent (xylem agent init)
	"cmd.agent.short":            "superagent：只持网关令牌的零密钥 agent",
	"cmd.agent.init.short":       "设备码登录网关，生成 ~/.xylem/agent.yaml（不含任何厂商密钥）",
	"cmd.agent.init.long":        "申请设备码 → 浏览器确认 → 轮询取 token → 写 ~/.xylem/agent.yaml（0600）。\nagent.yaml 只放网关地址与网关签发的设备 token；加载时若出现厂商密钥字段会直接报错。\n文件已存在时不覆盖，需显式加 --force。",
	"agent.init.flag_gateway":    "网关地址，默认 http://127.0.0.1:10178",
	"agent.init.flag_model":      "默认模型；留空则交给网关智能选型",
	"agent.init.flag_force":      "覆盖已存在的 agent.yaml",
	"agent.init.flag_timeout":    "等待授权的最长时间，如 5m（不超过设备码有效期）",
	"agent.init.flag_no_browser": "不自动打开浏览器",
	"agent.init.exists":          "%s 已存在，未做任何改动；确认要覆盖请加 --force",
	"agent.init.start_failed":    "申请设备码失败: %v",
	"agent.init.gateway_hint":    "请确认网关已启动，地址正确（--gateway 或 XYLEM_GATEWAY_URL）",
	"agent.init.approve":         "请在浏览器中确认这台设备：",
	"agent.init.user_code":       "  设备码: %s",
	"agent.init.waiting":         "等待授权…（最多 %s）",
	"agent.init.token_failed":    "获取 token 失败: %v",
	"agent.init.timeout":         "等待授权超时，未写入任何文件；请重新运行 xylem agent init",
	"agent.init.save_failed":     "写入失败: %v",
	"agent.init.verify_failed":   "写出的配置未通过自检: %v",
	"agent.init.model_auto":      "（未设置，交给网关智能选型）",
	"agent.init.written":         "✅ 已写入 %s（权限 0600）\n    gateway: %s\n    model  : %s\n    token  : 已写入（%d 字符，不回显）",
	"agent.vendor_key":           "拒绝加载 %s：字段 %s %s。agent 不应持有厂商密钥，只持 gateway token；请删除该字段后重新运行 xylem agent init。",
	"agent.vendor_field":         "是厂商密钥字段（%s）",
	"agent.vendor_value":         "的值形如厂商密钥（sk- 前缀）",
	"agent.parse_failed":         "解析 %s 失败: %v",
	"agent.incomplete":           "%s 缺少 gateway 或 token",

	// command help
	"cmd.short":         "Xylem Gateway：AI 路由网关 + Agent 接入工具",
	"cmd.long":          "Xylem Gateway 单二进制工具。\n\n  网关:  xylem serve [--addr :10178]\n  接入:  xylem setup --agent claude|codex|opencode|omp [--model auto] [--dry-run] [--yes]\n  查看:  xylem status / xylem agents\n  交互:  xylem tui（选择 Agent 与模型）\n  语言:  xylem lang [zh|en]",
	"cmd.serve.short":   "启动网关（默认监听 :10178）",
	"cmd.serve.addr":    "监听地址，如 :10178 或 127.0.0.1:8080",
	"cmd.tui.short":     "交互式界面：选择 Agent 与模型并写入配置",
	"cmd.setup.short":   "写入 Agent 配置（Claude Code / Codex CLI）",
	"cmd.status.short":  "查看网关状态、可用模型与各 Agent 当前配置",
	"cmd.agents.short":  "列出支持的 Agent 与安装检测结果",
	"cmd.version.short": "打印版本号（有更新时提示）",
	"cmd.upgrade.short": "更新到最新版本",
	"cmd.lang.short":    "查看或设置界面语言（zh / en）",
	"cmd.lang.use":      "zh 或 en；省略则显示当前设置",
	"cmd.flag_lang":     "输出语言：zh 或 en（默认跟随系统）",

	// gateway client / verify commands
	"gw.connect_failed": "无法连接网关 %s：%v",
	"gw.health_failed":  "网关健康检查失败 %d：%s",
	"gw.models_failed":  "读取模型失败 %d：%s",
	"verify.claude":     `claude -p "只回复两个字：收到"`,
	"verify.hermes":     `hermes chat -q "只回复两个字：收到"`,
	"verify.codex":      `codex exec "只回复两个字：收到"`,
	"verify.opencode":   `opencode run "只回复两个字：收到"`,
	"verify.omp":        `omp -p "只回复两个字：收到"`,

	// fallback (failure-aware rerouting)
	"fallback.reason.rate_limited":    "限流（429）",
	"fallback.reason.quota_exceeded":  "额度耗尽",
	"fallback.reason.capacity":        "容量打满（503/529）",
	"fallback.reason.upstream_5xx":    "上游 5xx",
	"fallback.reason.network":         "网络错误 / 超时",
	"fallback.reason.client_error":    "请求自身错误（不改道）",
	"fallback.reason.budget_exceeded": "预估额度已超（仅影响排序）",
	"fallback.note":                   "统计来自网关自己的请求账本。额度是按账本里的 token 数估算的，不查询厂商真实余额——各家都没有这个接口，数字只能当参考。",
}

var enMessages = map[string]string{
	"common.configured":    "configured",
	"common.hidden":        "(hidden)",
	"common.not_set":       "not set",
	"common.installed":     "installed",
	"common.not_installed": "not installed",
	"common.manual":        "entered manually",

	"setup.err":            "error: %v",
	"setup.models_failed":  "failed to read gateway models: %v",
	"setup.models_hint":    "hint: is the gateway running? is the key correct (--key or XYLEM_API_KEY)?",
	"setup.model_warn":     "warning: model %q is not in the gateway model list (writing anyway; the gateway falls back to auto)",
	"setup.window_catalog": "    window: %d / output %d (from the gateway catalog for this model)\n",
	"setup.window_table":   "    window: %d / output %d (from the local table synced from models.dev)\n",
	"setup.window_auto":    "    window: %d (auto uses the smallest window among available models, so no routing can overflow)",
	"setup.window_unknown": "    no window known for this model: leaving it unset so the gateway decides per request",
	"setup.table_warn":     "model table sync failed (run `xylem models sync` once online): %v",
	"setup.unknown_agent":  "unknown agent: %s (supported: claude / codex)",
	"setup.apply_failed":   "[%s] failed to build config: %v",
	"setup.header":         "==> %s\n    config file: %s\n",
	"setup.preview_start":  "--- preview start ---",
	"setup.preview_end":    "--- preview end ---",
	"setup.confirm_write":  "    write %s? [y/N]: ",
	"setup.skipped":        "    skipped",
	"setup.write_failed":   "    write failed: %v",
	"setup.written":        "    written. credential source: %s\n    verify: %s\n",
	"setup.key_no_auth":    "not set (gateway auth disabled)",
	"setup.flag_model":     "auto or a concrete model name",
	"setup.flag_gateway":   "gateway URL",
	"setup.flag_token":     "device token (--key is a deprecated alias)",
	"setup.flag_dry":       "preview only",
	"setup.flag_yes":       "skip confirmation",

	// models
	"models.usage":       "usage: xylem models [list] | xylem models sync [--from URL|path]  (models.dev by default)",
	"models.header":      "model table (%d)\n  model                     display                           window   output  image\n",
	"models.empty":       "the model table is empty",
	"models.local":       "local table: %s\n",
	"models.meta":        "source: %s · synced %s · local table: %s\n",
	"models.sync_auto":   "syncing the model table from models.dev...\n",
	"models.sync_ok":     "synced %d entries -> %s\n",
	"models.sync_source": "source: %s\n",
	"models.sync_failed": "sync failed: %v\n",
	"models.unknown_arg": "unknown argument: %s\n",
	"models.image_yes":   "yes",
	"models.image_no":    "no",
	"cmd.models.short":   "show or sync the model table (window / output / image, from models.dev)",

	"status.gateway":       "gateway: %s",
	"status.unavailable":   "  status: unavailable (%v)",
	"status.key_from":      "  platform key: from %s",
	"status.key_none":      "  platform key: not set",
	"status.models_failed": "  models: read failed (%v)",
	"status.models_count":  "  models available: %d",
	"status.model_row":     "    · %-34s quality %.2f cost %.4f ctx %d",
	"status.config":        "  config: %s",
	"status.model":         "  model : %s",
	"status.base":          "  base  : %s",

	"agents.mark_installed":      "✓ %s",
	"agents.mark_installed_bare": "✓ installed",
	"agents.mark_missing":        "✗ not installed",
	"agents.window_removed":      "%s: %s -> removed (no concrete model picked; the gateway owns the window)",
	"agents.row":                 "%-6s %-12s %-22s %s",
	"agents.config":              "       config: %s",
	"agents.claude.desc":         "Anthropic protocol · /v1/messages",
	"agents.codex.desc":          "OpenAI Responses protocol · /v1/responses",
	"agents.opencode.desc":       "OpenAI-compatible · custom provider in opencode.json",
	"agents.omp.desc":            "OpenAI-compatible · custom provider in models.yml",
	"agents.hermes.desc":         "OpenAI-compatible · custom provider in ~/.hermes/config.yaml",
	"agents.hermes_env":          "written to .env as XYLEM_GATEWAY_KEY (%s)",

	"codex.stale_appserver":     "⚠ app-server may hold stale config (older than config.toml); if the TUI reports the provider is not configured, run: pkill -f 'codex app-server'",
	"codex.stopped_appserver":   "stopped stale codex app-server (pid %d) so it reloads the new config",
	"codex.section_updated":     "[model_providers.xylem] updated",
	"codex.section_added":       "[model_providers.xylem] added",
	"codex.env_removed":         "env.ANTHROPIC_API_KEY: removed empty value",
	"opencode.legacy_removed":   "provider.xylem: removed the legacy block",
	"opencode.comments_dropped": "comments in the original file are dropped on write (a .bak backup is kept)",

	"tui.connecting":           "connecting…",
	"tui.unavailable":          "unavailable",
	"tui.online":               "● online",
	"tui.key":                  "platform key: ",
	"tui.loading":              "loading gateway status and models…",
	"tui.need_key":             "the gateway requires a platform key",
	"tui.key_hint":             "type then Enter · Ctrl+C to quit",
	"tui.gateway_prompt":       "local gateway not reachable — enter a remote gateway address",
	"tui.gateway_hint":         "type address then Enter · Esc to quit · e.g. http://192.168.1.10:10178",
	"tui.step_agent":           "① choose an agent",
	"tui.step_model":           "② choose a model",
	"tui.step_confirm":         "③ confirm write",
	"tui.current":              "  current: ",
	"agents.mark_outdated":     "↑ update → %s",
	"agents.install_hint":      "for missing/outdated entries: xylem agents --install <id> (add --dry-run to print the command); press Enter in the TUI",
	"install.opencode_windows": "install the OpenCode desktop app on Windows: https://opencode.ai/docs/#desktop",
	"install.unknown_agent":    "unknown agent: %s",
	"install.no_command":       "%s has no install command for this platform",
	"install.failed":           "%s install failed: %v",
	"install.done":             "%s installed",

	"tui.nav_agent":        "↑/↓ select · Enter next · q quit",
	"tui.not_installed":    "not installed",
	"tui.press_install":    "Enter to install",
	"tui.update_available": "↑ %s available",
	"tui.update_hint":      "Enter to update",
	"tui.installing":       "installing %s …",
	"tui.installing_hint":  "the installer runs in this terminal and continues automatically",
	"tui.install_failed":   "install failed: %v",

	"tui.nav_model":     "↑/↓ select · Enter next · Esc back",
	"tui.auto_label":    "auto · smart selection (quality/cost/latency)",
	"tui.confirm_auto":  "auto (gateway smart selection, alias xylem-auto-1.1)",
	"tui.confirm_ctx":   "%d tokens · output %d (real values for the selected model)",
	"tui.confirm_warn":  "the files above will be modified (auto backup .bak-<timestamp>)",
	"tui.confirm_hint":  "Enter write · Esc back",
	"tui.writing":       "writing config…",
	"tui.done":          "✓ written",
	"tui.file":          "file: ",
	"tui.field_model":   "model   : ",
	"tui.field_gateway": "gateway : ",
	"tui.field_file":    "file    : ",
	"tui.field_context": "context : ",
	"tui.verify":        "verify: ",
	"tui.enter_exit":    "Enter to exit",
	"tui.failed":        "✗ operation failed",
	"tui.failed_hint":   "Enter to exit · or run xylem status to diagnose",

	"log.migrated": "converted the old config into %s (old file kept, you may delete it)",

	"lang.usage":          "usage: xylem lang [zh|en]",
	"lang.current":        "current language: %s (source: %s)",
	"lang.saved":          "saved %s: language = %s",
	"lang.failed":         "failed to save language: %v",
	"lang.source_flag":    "--lang",
	"lang.source_env":     "XYLEM_LANG",
	"lang.source_config":  "config.language",
	"lang.source_system":  "system locale",
	"lang.source_default": "default",

	"update.up_to_date":      "already up to date",
	"update.available":       "new version %s available (current %s)",
	"update.run_upgrade":     "run xylem upgrade to update",
	"update.prompt":          "press Enter to update, anything else to skip: ",
	"update.skipped":         "update skipped",
	"update.check_failed":    "update check failed: %v",
	"update.upgrading":       "updating to %s…",
	"update.asset_missing":   "no package for this platform in that release: %s",
	"update.download_failed": "download failed: %v",
	"update.checksum_failed": "checksum verification failed: %v",
	"update.extract_failed":  "extract failed: %v",
	"update.install_failed":  "install failed: %v",
	"update.done":            "updated to %s (%s, previous binary kept as .bak-<timestamp>)",

	// superagent (xylem agent init)
	"cmd.agent.short":            "superagent: a zero-key agent that holds only a gateway token",
	"cmd.agent.init.short":       "device-code login, then write ~/.xylem/agent.yaml (no vendor keys)",
	"cmd.agent.init.long":        "request a device code → approve in the browser → poll for the token → write ~/.xylem/agent.yaml (0600).\nagent.yaml holds only the gateway address and the gateway-issued device token; loading a file that carries a vendor key field is an error.\nAn existing file is never overwritten without --force.",
	"agent.init.flag_gateway":    "gateway base URL, default http://127.0.0.1:10178",
	"agent.init.flag_model":      "default model; empty leaves the choice to the gateway",
	"agent.init.flag_force":      "overwrite an existing agent.yaml",
	"agent.init.flag_timeout":    "how long to wait for the approval, e.g. 5m (never beyond the device code lifetime)",
	"agent.init.flag_no_browser": "do not open a browser",
	"agent.init.exists":          "%s already exists and was left untouched; pass --force to overwrite",
	"agent.init.start_failed":    "failed to request a device code: %v",
	"agent.init.gateway_hint":    "check that the gateway is running and the address is right (--gateway or XYLEM_GATEWAY_URL)",
	"agent.init.approve":         "approve this device in the browser:",
	"agent.init.user_code":       "  device code: %s",
	"agent.init.waiting":         "waiting for the approval… (at most %s)",
	"agent.init.token_failed":    "failed to obtain the token: %v",
	"agent.init.timeout":         "timed out waiting for the approval; nothing was written — rerun xylem agent init",
	"agent.init.save_failed":     "write failed: %v",
	"agent.init.verify_failed":   "the written config failed its own read-back check: %v",
	"agent.init.model_auto":      "(unset — the gateway picks per request)",
	"agent.init.written":         "✅ wrote %s (mode 0600)\n    gateway: %s\n    model  : %s\n    token  : written (%d chars, not echoed)",
	"agent.vendor_key":           "refusing to load %s: field %s %s. An agent must not hold vendor credentials — it holds only a gateway token; remove the field and rerun xylem agent init.",
	"agent.vendor_field":         "is a vendor credential field (%s)",
	"agent.vendor_value":         "holds a value shaped like a vendor key (sk- prefix)",
	"agent.parse_failed":         "failed to parse %s: %v",
	"agent.incomplete":           "%s is missing gateway or token",

	"cmd.short":         "Xylem Gateway: AI routing gateway + agent onboarding",
	"cmd.long":          "Xylem Gateway single binary.\n\n  gateway:  xylem serve [--addr :10178]\n  onboard:  xylem setup --agent claude|codex|opencode|omp [--model auto] [--dry-run] [--yes]\n  inspect:  xylem status / xylem agents\n  interact: xylem tui (pick an agent and model)\n  language: xylem lang [zh|en]",
	"cmd.serve.short":   "start the gateway (listens on :10178 by default)",
	"cmd.serve.addr":    "listen address, e.g. :10178 or 127.0.0.1:8080",
	"cmd.tui.short":     "interactive UI: pick an agent and model, then write config",
	"cmd.setup.short":   "write agent config (Claude Code / Codex CLI)",
	"cmd.status.short":  "show gateway status, models and current agent config",
	"cmd.agents.short":  "list supported agents and detection results",
	"cmd.version.short": "print the version (offers an update when available)",
	"cmd.upgrade.short": "update to the latest version",
	"cmd.lang.short":    "show or set the UI language (zh / en)",
	"cmd.lang.use":      "zh or en; omit to show the current setting",
	"cmd.flag_lang":     "output language: zh or en (follows the system by default)",

	"gw.connect_failed": "cannot reach gateway %s: %v",
	"gw.health_failed":  "gateway health check failed %d: %s",
	"gw.models_failed":  "failed to read models %d: %s",
	"verify.claude":     `claude -p "reply with exactly: ok"`,
	"verify.hermes":     `hermes chat -q "reply with exactly: ok"`,
	"verify.codex":      `codex exec "reply with exactly: ok"`,
	"verify.opencode":   `opencode run "reply with exactly: ok"`,
	"verify.omp":        `omp -p "reply with exactly: ok"`,

	// fallback (failure-aware rerouting)
	"fallback.reason.rate_limited":    "rate limited (429)",
	"fallback.reason.quota_exceeded":  "quota exhausted",
	"fallback.reason.capacity":        "model at capacity (503/529)",
	"fallback.reason.upstream_5xx":    "upstream 5xx",
	"fallback.reason.network":         "network error / timeout",
	"fallback.reason.client_error":    "request error (not rerouted)",
	"fallback.reason.budget_exceeded": "estimated allowance exceeded (ordering only)",
	"fallback.note":                   "Counted from this gateway's own request ledger. Allowances are estimated from the tokens the ledger has seen — no vendor exposes a real balance API, so treat the numbers as a reference.",
}
