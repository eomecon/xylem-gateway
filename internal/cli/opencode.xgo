package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/eomecon/xylem-gateway/internal/i18n"
)

// OpenCode (v2) reads opencode.json / opencode.jsonc from the global config dir
// (or the project). V2 uses "providers" + "package" + "settings.baseURL";
// the legacy "provider" + "npm" + "options" block is still normalized by V2,
// so we always write the current shape and drop any old xylem entry.

func opencodeConfigPath() string {
	if v := os.Getenv("OPENCODE_CONFIG"); v != "" {
		return v
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(homeDir(), ".config")
	}
	for _, name := range []string{"opencode.jsonc", "opencode.json"} {
		p := filepath.Join(dir, "opencode", name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(dir, "opencode", "opencode.json")
}

func opencodeDetect() (string, bool) {
	p, err := exec.LookPath("opencode")
	if err != nil {
		return "", false
	}
	out, err := exec.Command(p, "--version").Output()
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(string(out)), true
}

// readJSONC parses a JSON/JSONC file, tolerating // and /* */ comments.
func readJSONC(path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var d map[string]any
	if json.Unmarshal([]byte(stripJSONC(string(b))), &d) != nil || d == nil {
		return map[string]any{}
	}
	return d
}

// stripJSONC removes // and /* */ comments that appear outside string literals.
func stripJSONC(s string) string {
	var b strings.Builder
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				b.WriteByte(s[i+1])
				i++
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			b.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(s) {
			switch s[i+1] {
			case '/':
				for i < len(s) && s[i] != '\n' {
					i++
				}
				if i < len(s) {
					b.WriteByte('\n')
				}
				continue
			case '*':
				i += 2
				for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func opencodeCurrent() (model, base string) {
	d := readJSONC(opencodeConfigPath())
	if v, ok := d["model"].(string); ok {
		model = v
	}
	if providers, ok := d["providers"].(map[string]any); ok {
		if x, ok := providers["xylem"].(map[string]any); ok {
			if st, ok := x["settings"].(map[string]any); ok {
				base, _ = st["baseURL"].(string)
			}
		}
	}
	return model, base
}

func opencodeApply(opts ApplyOptions) (*ApplyResult, error) {
	path := opencodeConfigPath()
	d := readJSONC(path)
	raw, _ := os.ReadFile(path)
	hadComments := strings.TrimSpace(stripJSONC(string(raw))) != strings.TrimSpace(string(raw))
	alias := Agent{}.Alias(opts)
	prefixed := "xylem/" + alias

	var changes []string
	if old, _ := d["model"].(string); old != prefixed {
		if old == "" {
			changes = append(changes, "model = "+prefixed)
		} else {
			changes = append(changes, "model: "+old+" → "+prefixed)
		}
	}
	d["model"] = prefixed

	providers, _ := d["providers"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
	}
	settings := map[string]any{"baseURL": strings.TrimRight(opts.GatewayURL, "/") + "/v1"}
	if opts.APIKey != "" {
		settings["apiKey"] = opts.APIKey
	}
	models := map[string]any{AutoAlias: map[string]any{"name": AutoAlias}}
	if alias != AutoAlias {
		models[alias] = map[string]any{"name": alias}
	}
	providers["xylem"] = map[string]any{
		"name":     "Xylem",
		"package":  "@opencode/ai/providers/openai-compatible",
		"settings": settings,
		"models":   models,
	}
	d["providers"] = providers
	changes = append(changes, "providers.xylem.settings.baseURL = "+settings["baseURL"].(string))

	if hadComments {
		changes = append(changes, i18n.T("opencode.comments_dropped"))
	}

	// Drop the legacy v1 block for the same provider so V2 does not merge a stale endpoint.
	if legacy, ok := d["provider"].(map[string]any); ok {
		if _, had := legacy["xylem"]; had {
			delete(legacy, "xylem")
			changes = append(changes, i18n.T("opencode.legacy_removed"))
		}
	}

	out, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')

	res := &ApplyResult{Path: path, Changes: changes, Content: string(out), Verify: i18n.T("verify.opencode")}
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
