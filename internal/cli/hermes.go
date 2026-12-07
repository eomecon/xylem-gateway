package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/eomecon/xylem-gateway/internal/i18n"
)

// Hermes Agent keeps settings in $HERMES_HOME/config.yaml (default ~/.hermes)
// and secrets in $HERMES_HOME/.env. The gateway is registered as a named
// provider (providers.xylem) with extra_headers User-Agent=hermes-agent, so the
// console and stats can attribute requests; the credential is referenced as
// ${XYLEM_GATEWAY_KEY} and the key itself stays in .env.
//
// config.yaml is edited through `hermes config set` — never by rewriting the
// file — so the live gateway keeps a valid config.

func hermesDir() string {
	if v := os.Getenv("HERMES_HOME"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".hermes")
}

func hermesConfigPath() string { return filepath.Join(hermesDir(), "config.yaml") }

func hermesEnvPath() string { return filepath.Join(hermesDir(), ".env") }

func hermesDetect() (string, bool) {
	p, err := exec.LookPath("hermes")
	if err != nil {
		return "", false
	}
	out, err := exec.Command(p, "--version").Output()
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(string(out)), true
}

// hermesCurrent reads the model block from config.yaml (text scan, keeps the
// file untouched).
func hermesCurrent() (model, base string) {
	data, err := os.ReadFile(hermesConfigPath())
	if err != nil {
		return "", ""
	}
	inModel := false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "model:") {
			inModel = true
			continue
		}
		if !inModel {
			continue
		}
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			break
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "default:") {
			model = yamlValue(trimmed, "default:")
		}
		if strings.HasPrefix(trimmed, "base_url:") {
			base = yamlValue(trimmed, "base_url:")
		}
	}
	return model, base
}

func yamlValue(line, key string) string {
	v := strings.TrimSpace(strings.TrimPrefix(line, key))
	return strings.Trim(v, `"'`)
}

// upsertEnv sets KEY=value in a dotenv file, preserving everything else.
func upsertEnv(path, key, value string) error {
	line := key + "=" + value
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if strings.TrimSpace(string(data)) == "" {
		lines = nil
	}
	replaced := false
	for i, l := range lines {
		if strings.HasPrefix(l, key+"=") {
			lines[i] = line
			replaced = true
			break
		}
	}
	if !replaced {
		lines = append(lines, line)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func hermesApply(opts ApplyOptions) (*ApplyResult, error) {
	alias := Agent{}.Alias(opts)
	baseURL := strings.TrimRight(opts.GatewayURL, "/") + "/v1"
	configPath := hermesConfigPath()
	// config.yaml keeps the literal "${XYLEM_GATEWAY_KEY}"; Hermes expands it from .env,
	// so the key itself never lands in the file.
	keyRef := "${XYLEM_GATEWAY_KEY}"

	// A named provider (instead of the bare "custom" route) carries the
	// extra_headers override, so requests reach the gateway tagged as
	// hermes-agent and the console/stats can attribute them.
	sets := [][2]string{
		{"providers.xylem.api", baseURL},
		{"providers.xylem.key_env", "XYLEM_GATEWAY_KEY"},
		{"providers.xylem.extra_headers.User-Agent", "hermes-agent"},
		{"model.provider", "xylem"},
		{"model.base_url", baseURL},
		{"model.default", alias},
		{"model.api_mode", "chat_completions"},
	}
	if opts.APIKey != "" {
		sets = append(sets, [2]string{"model.api_key", keyRef})
	}

	var changes []string
	oldModel, oldBase := hermesCurrent()
	if oldBase != baseURL {
		changes = append(changes, "model.base_url: "+oldBase+" → "+baseURL)
	}
	if oldModel != alias {
		changes = append(changes, "model.default: "+oldModel+" → "+alias)
	}
	changes = append(changes,
		"model.provider = xylem",
		"providers.xylem.api = "+baseURL,
		"providers.xylem.extra_headers.User-Agent = hermes-agent",
		"model.api_mode = chat_completions")
	if opts.APIKey != "" {
		changes = append(changes, "providers.xylem.key_env = XYLEM_GATEWAY_KEY", i18n.Tf("agents.hermes_env", hermesEnvPath()))
	}

	var preview strings.Builder
	for _, kv := range sets {
		preview.WriteString("hermes config set " + kv[0] + " " + kv[1] + "\n")
	}
	if opts.APIKey != "" {
		preview.WriteString(hermesEnvPath() + ": XYLEM_GATEWAY_KEY=" + i18n.T("common.hidden") + "\n")
	}

	res := &ApplyResult{
		Path:    configPath,
		Changes: changes,
		Content: preview.String(),
		Verify:  i18n.T("verify.hermes"),
	}
	if opts.DryRun {
		return res, nil
	}

	if _, err := backupFile(configPath); err != nil {
		return nil, err
	}
	if opts.APIKey != "" {
		if err := upsertEnv(hermesEnvPath(), "XYLEM_GATEWAY_KEY", opts.APIKey); err != nil {
			return nil, err
		}
	}
	for _, kv := range sets {
		cmd := exec.Command("hermes", "config", "set", kv[0], kv[1])
		cmd.Env = append(os.Environ(), "HERMES_HOME="+hermesDir())
		out, err := cmd.CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("hermes config set %s: %s", kv[0], strings.TrimSpace(string(out)))
		}
	}
	return res, nil
}
