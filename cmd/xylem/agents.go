package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// ApplyOptions 是写入 agent 配置的统一入参。
type ApplyOptions struct {
	GatewayURL string
	APIKey     string
	Model      string // 空或 "auto" 表示智能选型
	MaxContext int
	DryRun     bool
}

// ApplyResult 描述一次配置写入的结果，供 TUI/CLI 展示与 --dry-run 预览。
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
	Current  func() (model, base string)
	Apply    func(ApplyOptions) (*ApplyResult, error)
	ConfigAt func() string
}

func (a Agent) Alias(opts ApplyOptions) string {
	if opts.Model == "" || opts.Model == "auto" {
		return "xylem-v1" // 网关对未知模型名走智能选型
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
	dst := fmt.Sprintf("%s.bak-%s", path, time.Now().Format("20060102150405"))
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		return "", err
	}
	return dst, nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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
	if ov, ok := d["modelOverrides"].(map[string]string); ok {
		if alias, ok := ov[model]; ok {
			model = model + " → " + alias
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
	// 会话使用 Claude Code 认识的模型 ID，实际发给网关的是别名，避免 unrecognized_model 警告
	set("ANTHROPIC_MODEL", "claude-sonnet-4-6")
	if opts.MaxContext > 0 {
		set("CLAUDE_CODE_MAX_CONTEXT_TOKENS", fmt.Sprint(opts.MaxContext))
	}
	if old, ok := env["ANTHROPIC_API_KEY"].(string); ok && old == "" {
		delete(env, "ANTHROPIC_API_KEY") // 空 key 会让 claude 判定未登录
		changes = append(changes, "env.ANTHROPIC_API_KEY: 删除空值")
	}
	d["env"] = env

	ov, _ := d["modelOverrides"].(map[string]any)
	if ov == nil {
		ov = map[string]any{}
	}
	alias := Agent{}.Alias(opts)
	if old, _ := ov["claude-sonnet-4-6"].(string); old != alias {
		changes = append(changes, fmt.Sprintf("modelOverrides.claude-sonnet-4-6 = %s", alias))
	}
	ov["claude-sonnet-4-6"] = alias
	d["modelOverrides"] = ov

	out, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')

	res := &ApplyResult{Path: path, Changes: changes, Content: string(out), Verify: `claude -p "只回复两个字：收到"`}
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

// setTopLevel 在第一个 section 之前设置/替换顶层键。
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

// removeSection 删除某个 [section] 到下一个 section 之间的内容。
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
		changes = append(changes, "[model_providers.xylem] 已更新")
	} else {
		changes = append(changes, "[model_providers.xylem] 已新增")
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
	// 去掉文件末尾多余空行后追加
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	lines = append(lines, "")
	lines = append(lines, block...)
	changes = append(changes,
		fmt.Sprintf("model = %s", alias),
		fmt.Sprintf("base_url = %s", base))

	out := strings.Join(lines, "\n") + "\n"
	res := &ApplyResult{Path: path, Changes: changes, Content: out, Verify: `codex exec "只回复两个字：收到"`}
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

// stopStaleAppServer 在写入配置后停掉早于配置修改的 codex app-server：
// 常驻进程缓存旧 provider 列表，TUI 会报 "model provider is no longer configured"。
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
	p, err := os.FindProcess(v.PID)
	if err != nil {
		return ""
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return ""
	}
	return fmt.Sprintf("已停掉旧 codex app-server (pid %d) 以便加载新配置", v.PID)
}

func Agents() []Agent {
	return []Agent{
		{
			ID: "claude", Name: "Claude Code", Desc: "Anthropic 协议 · /v1/messages",
			Detect: claudeDetect, Current: claudeCurrent, Apply: claudeApply, ConfigAt: claudeSettingsPath,
		},
		{
			ID: "codex", Name: "Codex CLI", Desc: "OpenAI Responses 协议 · /v1/responses",
			Detect: codexDetect, Current: codexCurrent, Apply: codexApply, ConfigAt: codexConfigPath,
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
