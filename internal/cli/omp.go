package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/eomecon/xylem-gateway/internal/i18n"
)

// omp (v19) keeps its state in ~/.omp/agent:
//   - models.yml declares providers and their models (OpenAI-compatible "api")
//   - config.yml holds modelRoles.default, the model used by default
// A model is addressed as "<provider>/<model id>", so xylem registers a provider
// named "xylem" and points the default role at "xylem/<alias>".
//
// Both files are tiny and machine-managed, so they are edited as text blocks
// instead of pulling a YAML dependency: the provider block and the default role
// line are replaced in place, everything else is left untouched.

func ompDir() string {
	if v := os.Getenv("OMP_HOME"); v != "" {
		return v
	}
	return filepath.Join(homeDir(), ".omp")
}

func ompModelsPath() string { return filepath.Join(ompDir(), "agent", "models.yml") }

func ompConfigPath() string { return filepath.Join(ompDir(), "agent", "config.yml") }

func ompDetect() (string, bool) {
	p, err := exec.LookPath("omp")
	if err != nil {
		return "", false
	}
	out, err := exec.Command(p, "--version").Output()
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(string(out)), true
}

// ompCurrent returns modelRoles.default and the xylem baseUrl if present.
func ompCurrent() (model, base string) {
	if data, err := os.ReadFile(ompConfigPath()); err == nil {
		inRoles := false
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(line, "modelRoles:") {
				inRoles = true
				continue
			}
			if !inRoles {
				continue
			}
			if line == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				if strings.HasPrefix(trimmed, "default:") {
					model = strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "default:")), `"'`)
				}
				continue
			}
			inRoles = false
		}
	}
	if data, err := os.ReadFile(ompModelsPath()); err == nil {
		inXylem := false
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "    xylem:") {
				inXylem = true
				continue
			}
			if !inXylem {
				continue
			}
			if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
				inXylem = false
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(line), "baseUrl:") {
				base = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "baseUrl:"))
				break
			}
		}
	}
	return model, base
}

// ompProviderBlock is the models.yml block for the xylem provider
// (4-space key indent, 8-space children).
func ompProviderBlock(alias, baseURL, apiKey string, ctx, out int, image bool) []string {
	block := []string{
		"    xylem:",
		"        api: openai-completions",
	}
	if apiKey != "" {
		block = append(block, "        apiKey: "+apiKey)
	}
	block = append(block,
		"        baseUrl: "+baseURL,
		"        models:",
		"            - id: "+alias,
		"              name: "+alias,
		"              reasoning: false",
	)
	if ctx > 0 && out > 0 {
		// Only a model that was actually picked carries numbers; auto leaves the
		// window to the gateway, so writing one here would be a stale guess.
		block = append(block,
			"              contextWindow: "+fmt.Sprint(ctx),
			"              maxTokens: "+fmt.Sprint(out),
		)
	}
	block = append(block,
		"              input:",
		"                - text",
	)
	if image {
		block = append(block, "                - image")
	}
	return block
}

// replaceProviderBlock swaps the "    xylem:" block (if any) with the new one.
func replaceProviderBlock(lines []string, block []string) ([]string, bool) {
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "    xylem:") {
			start = i
			break
		}
	}
	if start >= 0 {
		end := len(lines)
		for i := start + 1; i < len(lines); i++ {
			line := lines[i]
			if strings.TrimSpace(line) == "" {
				continue
			}
			if !strings.HasPrefix(line, "     ") {
				end = i
				break
			}
		}
		out := append([]string{}, lines[:start]...)
		out = append(out, block...)
		out = append(out, lines[end:]...)
		return out, true
	}

	insertAt := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "providers:") {
			insertAt = i + 1
			break
		}
	}
	if insertAt < 0 {
		out := append([]string{"providers:"}, block...)
		out = append(out, lines...)
		return out, false
	}
	out := append([]string{}, lines[:insertAt]...)
	out = append(out, block...)
	out = append(out, lines[insertAt:]...)
	return out, false
}

// setDefaultRole points modelRoles.default at the given model and returns the
// previous value (empty when there was none).
func setDefaultRole(lines []string, model string) ([]string, string) {
	roleIdx := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "modelRoles:") {
			roleIdx = i
			break
		}
	}
	entry := "    default: " + model

	if roleIdx >= 0 {
		end := len(lines)
		for i := roleIdx + 1; i < len(lines); i++ {
			line := lines[i]
			if strings.TrimSpace(line) == "" {
				continue
			}
			if !strings.HasPrefix(line, " ") {
				end = i
				break
			}
		}
		for i := roleIdx + 1; i < end; i++ {
			trimmed := strings.TrimSpace(lines[i])
			if strings.HasPrefix(trimmed, "default:") {
				old := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "default:")), `"'`)
				out := append([]string{}, lines...)
				out[i] = entry
				return out, old
			}
		}
		out := append([]string{}, lines[:roleIdx+1]...)
		out = append(out, entry)
		out = append(out, lines[roleIdx+1:]...)
		return out, ""
	}

	out := append([]string{}, lines...)
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	out = append(out, "modelRoles:", entry)
	return out, ""
}

func ompApply(opts ApplyOptions) (*ApplyResult, error) {
	modelsPath := ompModelsPath()
	configPath := ompConfigPath()
	alias := Agent{}.Alias(opts)
	baseURL := strings.TrimRight(opts.GatewayURL, "/") + "/v1"

	if err := os.MkdirAll(filepath.Dir(modelsPath), 0o755); err != nil {
		return nil, err
	}

	modelsRaw, _ := os.ReadFile(modelsPath)
	modelLines := replaceWithBlock(string(modelsRaw), alias, baseURL, opts.APIKey, opts.MaxContext, opts.MaxOutput, modelSupportsImage(opts.Model))

	cfgRaw, _ := os.ReadFile(configPath)
	cfgLines, oldRole := setDefaultRoleText(string(cfgRaw), "xylem/"+alias)

	prefixed := "xylem/" + alias
	var changes []string
	if strings.Contains(string(modelsRaw), "    xylem:") {
		changes = append(changes, "models.yml providers.xylem: 已更新")
	} else {
		changes = append(changes, "models.yml providers.xylem: 已新增")
	}
	if oldRole == "" {
		changes = append(changes, "modelRoles.default = "+prefixed)
	} else if oldRole != prefixed {
		changes = append(changes, "modelRoles.default: "+oldRole+" → "+prefixed)
	}

	content := "--- models.yml ---\n" + modelLines + "--- config.yml ---\n" + cfgLines
	res := &ApplyResult{
		Path:    modelsPath,
		Changes: changes,
		Content: content,
		Verify:  i18n.T("verify.omp"),
	}
	if opts.DryRun {
		return res, nil
	}
	if _, err := backupFile(modelsPath); err != nil {
		return nil, err
	}
	if _, err := backupFile(configPath); err != nil {
		return nil, err
	}
	if err := writeAtomic(modelsPath, []byte(modelLines), 0o600); err != nil {
		return nil, err
	}
	if err := writeAtomic(configPath, []byte(cfgLines), 0o600); err != nil {
		return nil, err
	}
	return res, nil
}

// replaceWithBlock returns models.yml content with the xylem provider block set.
func replaceWithBlock(raw, alias, baseURL, apiKey string, ctx, outTokens int, image bool) string {
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	if strings.TrimSpace(raw) == "" {
		lines = nil
	}
	merged, _ := replaceProviderBlock(lines, ompProviderBlock(alias, baseURL, apiKey, ctx, outTokens, image))
	return strings.Join(merged, "\n") + "\n"
}

// setDefaultRoleText returns config.yml content with modelRoles.default set.
func setDefaultRoleText(raw, model string) (string, string) {
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	if strings.TrimSpace(raw) == "" {
		lines = nil
	}
	out, old := setDefaultRole(lines, model)
	return strings.Join(out, "\n") + "\n", old
}
