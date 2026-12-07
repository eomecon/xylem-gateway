package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCodexApplyWritesProviderBlock proves the Codex config gets the top-level
// model keys and the xylem provider section with the /v1 base URL.
func TestCodexApplyWritesProviderBlock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)

	res, err := codexApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	out := res.Content

	if !strings.Contains(out, "model_provider = 'xylem'") {
		t.Fatalf("model_provider not set:\n%s", out)
	}
	if !strings.Contains(out, "model = '"+AutoAlias+"'") {
		t.Fatalf("model not set to the alias:\n%s", out)
	}
	if !strings.Contains(out, "[model_providers.xylem]") {
		t.Fatalf("provider section missing:\n%s", out)
	}
	// The Responses wire API needs the /v1 suffix.
	if !strings.Contains(out, "base_url = 'http://127.0.0.1:10178/v1'") {
		t.Fatalf("base_url wrong:\n%s", out)
	}
	if !strings.Contains(out, "wire_api = 'responses'") {
		t.Fatalf("wire_api missing:\n%s", out)
	}
	if !strings.Contains(out, "requires_openai_auth = false") {
		t.Fatalf("requires_openai_auth missing:\n%s", out)
	}
	// No key means no bearer token line.
	if strings.Contains(out, "experimental_bearer_token") {
		t.Fatalf("bearer token written without a key:\n%s", out)
	}
}

// TestCodexApplyIncludesKey proves the key lands in the provider block.
func TestCodexApplyIncludesKey(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)

	res, err := codexApply(ApplyOptions{
		GatewayURL: "http://127.0.0.1:10178",
		APIKey:     "sk-test-key",
		DryRun:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "experimental_bearer_token = 'sk-test-key'") {
		t.Fatalf("key missing:\n%s", res.Content)
	}
}

// TestCodexApplyReplacesExistingSection proves an old provider section is
// replaced, not duplicated: two sections would make Codex read the stale one.
func TestCodexApplyReplacesExistingSection(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	old := `model = 'gpt-5'
model_provider = 'openai'

[model_providers.openai]
name = 'openai'
base_url = 'https://api.openai.com/v1'

[model_providers.xylem]
name = 'xylem'
base_url = 'http://old:10178/v1'
wire_api = 'responses'

[other]
keep = 'me'
`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)

	res, err := codexApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	out := res.Content
	if n := strings.Count(out, "[model_providers.xylem]"); n != 1 {
		t.Fatalf("provider section appears %d times:\n%s", n, out)
	}
	if strings.Contains(out, "http://old:10178/v1") {
		t.Fatalf("stale base_url survived:\n%s", out)
	}
	if !strings.Contains(out, "http://127.0.0.1:10178/v1") {
		t.Fatalf("new base_url missing:\n%s", out)
	}
	// Another provider's section and unrelated sections must survive.
	if !strings.Contains(out, "[model_providers.openai]") {
		t.Fatalf("unrelated provider section dropped:\n%s", out)
	}
	if !strings.Contains(out, "[other]") || !strings.Contains(out, "keep = 'me'") {
		t.Fatalf("unrelated section dropped:\n%s", out)
	}
}

// TestCodexApplyWritesToDisk proves the config lands on disk and a backup is
// kept.
func TestCodexApplyWritesToDisk(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	old := "model = 'old'\n"
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)

	if _, err := codexApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "[model_providers.xylem]") {
		t.Fatalf("not written:\n%s", b)
	}
	// The previous content is kept as a .bak-<timestamp>.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.toml.bak-") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no backup written: %v", entries)
	}
}

// TestCodexCurrentReadsConfig proves the reader finds the model and base URL
// the writer produced.
func TestCodexCurrentReadsConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	content := `model = 'xylem-auto-1.1'
model_provider = 'xylem'

[model_providers.xylem]
name = 'xylem'
base_url = 'http://127.0.0.1:10178/v1'
`
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", dir)

	model, base := codexCurrent()
	if model == "" || !strings.Contains(model, AutoAlias) {
		t.Fatalf("model = %q, want the alias", model)
	}
	if base != "http://127.0.0.1:10178/v1" {
		t.Fatalf("base = %q", base)
	}
}

// TestCodexCurrentMissingFile proves a missing config is not an error.
func TestCodexCurrentMissingFile(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	model, base := codexCurrent()
	if model != "" || base != "" {
		t.Fatalf("model=%q base=%q, want empty", model, base)
	}
}

// TestSetTopLevel proves the top-level key is set before the first section
// and replaced in place when it already exists.
func TestSetTopLevel(t *testing.T) {
	lines := []string{"model = 'old'", "other = 'x'", "", "[section]", "key = 'v'"}

	out := setTopLevel(lines, "model", "new")
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "model = 'new'") {
		t.Fatalf("not replaced:\n%s", joined)
	}
	if strings.Contains(joined, "model = 'old'") {
		t.Fatalf("old value survived:\n%s", joined)
	}
	// The rest of the file is untouched.
	if !strings.Contains(joined, "other = 'x'") || !strings.Contains(joined, "[section]") {
		t.Fatalf("file damaged:\n%s", joined)
	}
	// The key must sit before the first section.
	idxModel := strings.Index(joined, "model = 'new'")
	idxSection := strings.Index(joined, "[section]")
	if idxModel > idxSection {
		t.Fatalf("key placed after a section:\n%s", joined)
	}

	// A key that does not exist yet is inserted before the first section.
	out = setTopLevel([]string{"[section]", "key = 'v'"}, "model", "new")
	joined = strings.Join(out, "\n")
	if !strings.Contains(joined, "model = 'new'") {
		t.Fatalf("not inserted:\n%s", joined)
	}
	if strings.Index(joined, "model = 'new'") > strings.Index(joined, "[section]") {
		t.Fatalf("inserted after a section:\n%s", joined)
	}
}

// TestRemoveSection proves a section's content is dropped and the others stay.
func TestRemoveSection(t *testing.T) {
	lines := []string{"top = '1'", "[model_providers.xylem]", "name = 'xylem'", "[other]", "keep = 'y'"}

	out, found := removeSection(lines, "model_providers.xylem")
	if !found {
		t.Fatalf("section not found")
	}
	joined := strings.Join(out, "\n")
	if strings.Contains(joined, "name = 'xylem'") {
		t.Fatalf("section content survived:\n%s", joined)
	}
	if !strings.Contains(joined, "top = '1'") || !strings.Contains(joined, "[other]") {
		t.Fatalf("other content damaged:\n%s", joined)
	}

	// A section that is not there is reported as absent.
	if _, found := removeSection(lines, "nope"); found {
		t.Fatalf("missing section reported as found")
	}
}

// TestTomlValue proves the value is read without the quotes.
func TestTomlValue(t *testing.T) {
	cases := []struct {
		line string
		want string
	}{
		{"model = 'xylem-auto-1.1'", "xylem-auto-1.1"},
		{`model = "xylem-auto-1.1"`, "xylem-auto-1.1"},
		{"  base_url = 'http://x/v1' ", "http://x/v1"},
		{"no equals here", ""},
	}
	for _, c := range cases {
		if got := tomlValue(c.line); got != c.want {
			t.Fatalf("tomlValue(%q) = %q, want %q", c.line, got, c.want)
		}
	}
}

// TestConfigPathsHonorEnv proves the config paths follow the env overrides, so
// a test (or a user with a relocated home) never touches the real files.
func TestConfigPathsHonorEnv(t *testing.T) {
	t.Setenv("CLAUDE_SETTINGS", "/tmp/x/settings.json")
	if got := claudeSettingsPath(); got != "/tmp/x/settings.json" {
		t.Fatalf("claude path = %q", got)
	}

	t.Setenv("CODEX_HOME", "/tmp/x/codex")
	if got := codexConfigPath(); got != "/tmp/x/codex/config.toml" {
		t.Fatalf("codex path = %q", got)
	}

	t.Setenv("HERMES_HOME", "/tmp/x/hermes")
	if got := hermesConfigPath(); got != "/tmp/x/hermes/config.yaml" {
		t.Fatalf("hermes config path = %q", got)
	}
	if got := hermesEnvPath(); got != "/tmp/x/hermes/.env" {
		t.Fatalf("hermes env path = %q", got)
	}
}

// TestClaudeApplyRemovesStaleWindow proves a pinned window is dropped when the
// alias is used: the gateway decides the window per request, and a stale pin
// makes Claude Code send more tokens than the routed model can take.
func TestClaudeApplyRemovesStaleWindow(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	old := `{"env":{"CLAUDE_CODE_MAX_CONTEXT_TOKENS":"1000000"}}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_SETTINGS", p)

	res, err := claudeApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Content, "CLAUDE_CODE_MAX_CONTEXT_TOKENS") {
		t.Fatalf("stale window kept:\n%s", res.Content)
	}
}

// TestClaudeApplyKeepsExplicitWindow proves a window given by the caller is
// written, since the CLI resolves it from the model table.
func TestClaudeApplyKeepsExplicitWindow(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("CLAUDE_SETTINGS", p)

	res, err := claudeApply(ApplyOptions{
		GatewayURL: "http://127.0.0.1:10178",
		MaxContext: 128000,
		DryRun:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, `"CLAUDE_CODE_MAX_CONTEXT_TOKENS": "128000"`) {
		t.Fatalf("window not written:\n%s", res.Content)
	}
}

// TestClaudeApplyRemovesEmptyAPIKey proves an empty ANTHROPIC_API_KEY is
// dropped: Claude Code treats an empty key as a logged-out session.
func TestClaudeApplyRemovesEmptyAPIKey(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	old := `{"env":{"ANTHROPIC_API_KEY":""}}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_SETTINGS", p)

	res, err := claudeApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Content, "ANTHROPIC_API_KEY") {
		t.Fatalf("empty key kept:\n%s", res.Content)
	}
}

// TestClaudeApplyWritesAuthToken proves the platform key goes into the env.
func TestClaudeApplyWritesAuthToken(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("CLAUDE_SETTINGS", p)

	res, err := claudeApply(ApplyOptions{
		GatewayURL: "http://127.0.0.1:10178",
		APIKey:     "sk-test",
		DryRun:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, `"ANTHROPIC_AUTH_TOKEN": "sk-test"`) {
		t.Fatalf("auth token not written:\n%s", res.Content)
	}
}

// TestClaudeApplyPreservesUnrelatedSettings proves the setup does not wipe
// settings the user put there.
func TestClaudeApplyPreservesUnrelatedSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	old := `{"permissions":{"allow":["Bash(ls:*)"]},"hooks":{"x":1}}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_SETTINGS", p)

	res, err := claudeApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "permissions") || !strings.Contains(res.Content, "hooks") {
		t.Fatalf("unrelated settings dropped:\n%s", res.Content)
	}
}

// TestBackupFile proves the backup keeps the previous content and that a
// missing file is not an error.
func TestBackupFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(p, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}

	bak, err := backupFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bak == "" {
		t.Fatalf("no backup path returned")
	}
	b, err := os.ReadFile(bak)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "original" {
		t.Fatalf("backup content = %q", b)
	}

	// A missing file has nothing to back up.
	bak, err = backupFile(filepath.Join(dir, "missing.json"))
	if err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if bak != "" {
		t.Fatalf("backup path for a missing file = %q", bak)
	}
}

// TestUpsertEnv proves the dotenv helper replaces a key in place, appends a
// new one and keeps everything else.
func TestUpsertEnv(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")

	if err := os.WriteFile(p, []byte("OTHER=1\nXYLEM_GATEWAY_KEY=old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := upsertEnv(p, "XYLEM_GATEWAY_KEY", "new"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, "XYLEM_GATEWAY_KEY=new") {
		t.Fatalf("not replaced:\n%s", got)
	}
	if strings.Contains(got, "=old") {
		t.Fatalf("old value survived:\n%s", got)
	}
	if !strings.Contains(got, "OTHER=1") {
		t.Fatalf("unrelated entry dropped:\n%s", got)
	}

	// A new key is appended, and a missing file is created.
	p2 := filepath.Join(dir, "sub", ".env")
	if err := upsertEnv(p2, "XYLEM_GATEWAY_KEY", "k"); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(p2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "XYLEM_GATEWAY_KEY=k") {
		t.Fatalf("not written:\n%s", b)
	}
}

// TestHermesCurrentReadsConfig proves the YAML reader finds the model and the
// base URL.
func TestHermesCurrentReadsConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	content := `model:
  default: xylem-auto-1.1
  base_url: http://127.0.0.1:10178/v1
  provider: xylem
`
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", dir)

	model, base := hermesCurrent()
	if model != AutoAlias {
		t.Fatalf("model = %q, want %q", model, AutoAlias)
	}
	if base != "http://127.0.0.1:10178/v1" {
		t.Fatalf("base = %q", base)
	}
}

// TestHermesCurrentMissingFile proves a missing config is not an error.
func TestHermesCurrentMissingFile(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	model, base := hermesCurrent()
	if model != "" || base != "" {
		t.Fatalf("model=%q base=%q, want empty", model, base)
	}
}

// TestHermesApplyPreviewCommands proves the dry run previews the hermes
// commands and keeps the key out of the config (it goes to .env).
func TestHermesApplyPreviewCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)

	res, err := hermesApply(ApplyOptions{
		GatewayURL: "http://127.0.0.1:10178",
		APIKey:     "sk-test",
		DryRun:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := res.Content
	if !strings.Contains(out, "hermes config set providers.xylem.api http://127.0.0.1:10178/v1") {
		t.Fatalf("provider not set:\n%s", out)
	}
	if !strings.Contains(out, "hermes config set model.default "+AutoAlias) {
		t.Fatalf("model not set:\n%s", out)
	}
	// The User-Agent header is what attributes the requests in the console.
	if !strings.Contains(out, "extra_headers.User-Agent hermes-agent") {
		t.Fatalf("user-agent not set:\n%s", out)
	}
	// The key itself must not appear in the config preview.
	if strings.Contains(out, "sk-test") {
		t.Fatalf("key leaked into the config preview:\n%s", out)
	}
	// The key is referenced through the env var, expanded by Hermes.
	if !strings.Contains(out, "${XYLEM_GATEWAY_KEY}") {
		t.Fatalf("key reference missing:\n%s", out)
	}
}

// TestFindAgent proves the agent lookup by id and by name.
func TestFindAgent(t *testing.T) {
	a, ok := FindAgent("claude")
	if !ok || a.ID != "claude" {
		t.Fatalf("claude not found: %+v %v", a, ok)
	}
	if _, ok := FindAgent("no-such-agent"); ok {
		t.Fatalf("unknown agent found")
	}
}

// TestAgentsHaveCompleteEntries proves every agent carries the four callbacks
// the TUI and the CLI call: a nil callback is a nil-pointer panic at runtime.
func TestAgentsHaveCompleteEntries(t *testing.T) {
	for _, a := range Agents() {
		if a.ID == "" || a.Name == "" {
			t.Fatalf("agent without an id/name: %+v", a)
		}
		if a.Detect == nil || a.Current == nil || a.Apply == nil || a.ConfigAt == nil {
			t.Fatalf("agent %s has a nil callback: %+v", a.ID, a)
		}
		if a.ConfigAt() == "" {
			t.Fatalf("agent %s has an empty config path", a.ID)
		}
	}
}
