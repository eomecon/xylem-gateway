package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/eomecon/xylem-gateway/internal/core"
	"github.com/eomecon/xylem-gateway/internal/fsx"
	"github.com/eomecon/xylem-gateway/internal/i18n"
)

// ApplyOptions is the shared input for writing agent config.
type ApplyOptions struct {
	GatewayURL string
	APIKey     string
	Model      string // empty or "auto" means smart selection
	MaxContext int    // 0 = unknown; leave the window out of the agent config
	MaxOutput  int    // 0 = keep the agent's own default
	DryRun     bool
}

// ApplyResult describes the result of one config write, for TUI/CLI display and --dry-run previews.
type ApplyResult struct {
	Path    string
	Changes []string
	Content string
	Verify  string
}

type Agent struct {
	ID       string
	Name     string
	Desc     string
	Detect   func() (version string, installed bool)
	Latest   func() string              // upstream latest version, "" when unknown
	Install  func() (*exec.Cmd, string) // command, or a hint when the platform has no CLI installer
	Current  func() (model, base string)
	Apply    func(ApplyOptions) (*ApplyResult, error)
	ConfigAt func() string
}

// AutoAlias is the model name agents carry when the user picks smart selection. The gateway
// treats names it does not know as auto, so it is a marker readable in agent configs, not a
// server-side registration. The value lives in core because /v1/models advertises the same
// names; renaming it is a cross-cutting edit (see AGENTS.md).
const AutoAlias = core.AutoModelAlias

// legacyAutoAlias is the pre-rename alias. Configs written by older versions still carry it;
// `xylem setup` rewrites them to AutoAlias (unknown names degrade to auto, so nothing breaks).
const legacyAutoAlias = core.LegacyAutoModelAlias

func (a Agent) Alias(opts ApplyOptions) string {
	if opts.Model == "" || opts.Model == "auto" {
		return AutoAlias
	}
	return opts.Model
}

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return h
}

func claudeSettingsPath() string {
	if v := os.Getenv("CLAUDE_SETTINGS"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".claude", "settings.json")
}

func codexConfigPath() string {
	if v := os.Getenv("CODEX_HOME"); v != "" {
		return filepath.Join(v, "config.toml")
	}
	return filepath.Join(homeDir(), ".codex", "config.toml")
}

func backupFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	ts := time.Now().Format("20060102150405")
	dst := fmt.Sprintf("%s.bak-%s", path, ts)
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	return fsx.WriteFileAtomic(path, data, mode)
}

// ---------- Claude Code ----------

func claudeDetect() (string, bool) {
	p, err := exec.LookPath("claude")
	if err != nil {
		return "", false
	}
	out, err := exec.Command(p, "--version").Output()
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(string(out)), true
}

func claudeReadSettings() map[string]any {
	b, err := os.ReadFile(claudeSettingsPath())
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if json.Unmarshal(b, &d) != nil || d == nil {
		return map[string]any{}
	}
	return d
}

func claudeCurrent() (model, base string) {
	d := claudeReadSettings()
	env, _ := d["env"].(map[string]any)
	if env != nil {
		if v, ok := env["ANTHROPIC_MODEL"].(string); ok {
			model = v
		}
		if v, ok := env["ANTHROPIC_BASE_URL"].(string); ok {
			base = v
		}
	}
	return model, base
}

func claudeApply(opts ApplyOptions) (*ApplyResult, error) {
	path := claudeSettingsPath()
	d := claudeReadSettings()

	env, _ := d["env"].(map[string]any)
	if env == nil {
		env = map[string]any{}
	}
	var changes []string
	set := func(k, v string) {
		old, _ := env[k].(string)
		if old == v {
			return
		}
		if old == "" {
			changes = append(changes, fmt.Sprintf("env.%s = %s", k, v))
		} else {
			changes = append(changes, fmt.Sprintf("env.%s: %s → %s", k, old, v))
		}
		env[k] = v
	}
	set("ANTHROPIC_BASE_URL", opts.GatewayURL)
	if opts.APIKey != "" {
		set("ANTHROPIC_AUTH_TOKEN", opts.APIKey)
	}
	alias := Agent{}.Alias(opts)
	// The alias is the model name Claude Code sends; the gateway turns an unknown name into smart
	// selection. Claude Code does not know the alias, so the window comes from
	// CLAUDE_CODE_MAX_CONTEXT_TOKENS (written below) rather than from a native-ID stand-in.
	set("ANTHROPIC_MODEL", alias)
	if opts.MaxContext > 0 {
		set("CLAUDE_CODE_MAX_CONTEXT_TOKENS", fmt.Sprint(opts.MaxContext))
	} else if old, ok := env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"]; ok {
		delete(env, "CLAUDE_CODE_MAX_CONTEXT_TOKENS") // auto: the gateway decides, a pinned window would be stale
		changes = append(changes, i18n.Tf("agents.window_removed", "env.CLAUDE_CODE_MAX_CONTEXT_TOKENS", fmt.Sprint(old)))
	}
	if old, ok := env["ANTHROPIC_API_KEY"].(string); ok && old == "" {
		delete(env, "ANTHROPIC_API_KEY") // an empty key makes claude treat the session as logged out
		changes = append(changes, i18n.T("codex.env_removed"))
	}
	d["env"] = env

	// Older setups mapped a native ID onto the alias so Claude Code would not complain, which also
	// gave the alias a default window and hid the real name in `xylem status`. Drop those entries.
	if ov, ok := d["modelOverrides"].(map[string]any); ok {
		for k, v := range ov {
			s, _ := v.(string)
			if s == alias || s == AutoAlias || s == legacyAutoAlias {
				delete(ov, k)
				changes = append(changes, fmt.Sprintf("modelOverrides.%s 移除（不再借用原生模型名）", k))
			}
		}
		if len(ov) == 0 {
			delete(d, "modelOverrides")
		} else {
			d["modelOverrides"] = ov
		}
	}

	out, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')

	res := &ApplyResult{Path: path, Changes: changes, Content: string(out), Verify: i18n.T("verify.claude")}
	if opts.DryRun {
		return res, nil
	}
	if _, err := backupFile(path); err != nil {
		return nil, err
	}
	if err := writeAtomic(path, out, 0o600); err != nil {
		return nil, err
	}
	return res, nil
}

// ---------- Codex ----------

func codexDetect() (string, bool) {
	p, err := exec.LookPath("codex")
	if err != nil {
		return "", false
	}
	out, err := exec.Command(p, "--version").Output()
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(string(out)), true
}

var (
	topLevelRe = func(key string) *regexp.Regexp {
		return regexp.MustCompile(`^\s*` + regexp.QuoteMeta(key) + `\s*=`)
	}
)

func codexCurrent() (model, base string) {
	b, err := os.ReadFile(codexConfigPath())
	if err != nil {
		return "", ""
	}
	lines := strings.Split(string(b), "\n")
	section := ""
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			section = strings.Trim(t, "[]")
			continue
		}
		if strings.HasPrefix(t, "model ") || strings.HasPrefix(t, "model=") {
		}
		switch {
		case section == "" && topLevelRe("model").MatchString(l):
			model = tomlValue(l)
		case section == "" && topLevelRe("model_provider").MatchString(l):
			model = model + " @ " + tomlValue(l)
		case section == "model_providers.xylem" && topLevelRe("base_url").MatchString(l):
			base = tomlValue(l)
		}
	}
	return model, base
}

func tomlValue(line string) string {
	i := strings.Index(line, "=")
	if i < 0 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(line[i+1:]), `'"`)
}

// setTopLevel sets/replaces a top-level key before the first section.
func setTopLevel(lines []string, key, value string) []string {
	re := topLevelRe(key)
	out := []string{}
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			out = append(out, fmt.Sprintf("%s = '%s'", key, value))
			return append(out, lines[i:]...)
		}
		if re.MatchString(l) {
			out = append(out, fmt.Sprintf("%s = '%s'", key, value))
			return append(out, lines[i+1:]...)
		}
		out = append(out, l)
	}
	return append(out, fmt.Sprintf("%s = '%s'", key, value))
}

// removeSection deletes the content between a [section] and the next section.
func removeSection(lines []string, section string) ([]string, bool) {
	out := []string{}
	skip := false
	found := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			skip = t == "["+section+"]"
			if skip {
				found = true
			}
		}
		if skip {
			continue
		}
		out = append(out, l)
	}
	return out, found
}

func codexApply(opts ApplyOptions) (*ApplyResult, error) {
	path := codexConfigPath()
	var lines []string
	if b, err := os.ReadFile(path); err == nil {
		lines = strings.Split(string(b), "\n")
	}
	var changes []string
	alias := Agent{}.Alias(opts)

	lines = setTopLevel(lines, "model_provider", "xylem")
	lines = setTopLevel(lines, "model", alias)

	base := strings.TrimRight(opts.GatewayURL, "/") + "/v1"
	lines, had := removeSection(lines, "model_providers.xylem")
	if had {
		changes = append(changes, i18n.T("codex.section_updated"))
	} else {
		changes = append(changes, i18n.T("codex.section_added"))
	}
	block := []string{
		"[model_providers.xylem]",
		"name = 'xylem'",
		fmt.Sprintf("base_url = '%s'", base),
		"wire_api = 'responses'",
		"requires_openai_auth = false",
	}
	if opts.APIKey != "" {
		block = append(block, fmt.Sprintf("experimental_bearer_token = '%s'", opts.APIKey))
	}
	// trim trailing blank lines, then append
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	lines = append(lines, "")
	lines = append(lines, block...)
	changes = append(changes,
		fmt.Sprintf("model = %s", alias),
		fmt.Sprintf("base_url = %s", base))

	out := strings.Join(lines, "\n") + "\n"
	res := &ApplyResult{Path: path, Changes: changes, Content: out, Verify: i18n.T("verify.codex")}
	if opts.DryRun {
		return res, nil
	}
	if _, err := backupFile(path); err != nil {
		return nil, err
	}
	if err := writeAtomic(path, []byte(out), 0o600); err != nil {
		return nil, err
	}
	if note := stopStaleAppServer(path); note != "" {
		res.Changes = append(res.Changes, note)
	}
	return res, nil
}

// stopStaleAppServer stops a codex app-server older than the config write after writing config:
// the long-running process caches the old provider list, so the TUI reports "model provider is no longer configured".
func stopStaleAppServer(cfgPath string) string {
	pidPath := filepath.Join(filepath.Dir(cfgPath), "app-server-daemon", "daemon.pid")
	st, err := os.Stat(pidPath)
	if err != nil {
		return ""
	}
	cfg, err := os.Stat(cfgPath)
	if err != nil || !cfg.ModTime().After(st.ModTime()) {
		return ""
	}
	b, err := os.ReadFile(pidPath)
	if err != nil {
		return ""
	}
	var v struct {
		PID int `json:"pid"`
	}
	if json.Unmarshal(b, &v) != nil || v.PID <= 0 {
		return ""
	}
	if runtime.GOOS == "windows" {
		// Windows cannot signal arbitrary PIDs; taskkill is the supported path.
		if err := exec.Command("taskkill", "/PID", fmt.Sprint(v.PID), "/F").Run(); err != nil {
			return ""
		}
		return i18n.Tf("codex.stopped_appserver", v.PID)
	}
	p, err := os.FindProcess(v.PID)
	if err != nil {
		return ""
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return ""
	}
	return i18n.Tf("codex.stopped_appserver", v.PID)
}

func Agents() []Agent {
	return []Agent{
		{
			ID: "claude", Name: "Claude Code", Desc: i18n.T("agents.claude.desc"),
			Detect: claudeDetect, Latest: latestFromNPM("@anthropic-ai/claude-code"),
			Install: shellInstall("https://claude.ai/install.sh", "bash"),
			Current: claudeCurrent, Apply: claudeApply, ConfigAt: claudeSettingsPath,
		},
		{
			ID: "codex", Name: "Codex CLI", Desc: i18n.T("agents.codex.desc"),
			Detect: codexDetect, Latest: latestFromNPM("@openai/codex"), Install: codexInstall,
			Current: codexCurrent, Apply: codexApply, ConfigAt: codexConfigPath,
		},
		{
			ID: "opencode", Name: "OpenCode", Desc: i18n.T("agents.opencode.desc"),
			Detect: opencodeDetect, Latest: latestFromGitHub("anomalyco/opencode"), Install: opencodeInstall,
			Current: opencodeCurrent, Apply: opencodeApply, ConfigAt: opencodeConfigPath,
		},
		{
			ID: "hermes", Name: "Hermes Agent", Desc: i18n.T("agents.hermes.desc"),
			Detect: hermesDetect, Latest: latestFromGitHub("NousResearch/hermes-agent"),
			Install: hermesInstall,
			Current: hermesCurrent, Apply: hermesApply, ConfigAt: hermesConfigPath,
		},
		{
			ID: "omp", Name: "omp", Desc: i18n.T("agents.omp.desc"),
			Detect: ompDetect, Latest: latestFromGitHub("can1357/oh-my-pi"),
			Install: shellInstall("https://omp.sh/install", "sh"),
			Current: ompCurrent, Apply: ompApply, ConfigAt: ompModelsPath,
		},
	}
}

func FindAgent(id string) (Agent, bool) {
	for _, a := range Agents() {
		if a.ID == id || strings.EqualFold(a.Name, id) {
			return a, true
		}
	}
	return Agent{}, false
}
