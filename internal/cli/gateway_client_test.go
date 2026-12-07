package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGatewayHealth proves the health probe reaches the gateway and reports a
// failed status with the server's message.
func TestGatewayHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()

	gw := NewGateway(srv.URL, "")
	if err := gw.Health(); err != nil {
		t.Fatal(err)
	}

	// A failing gateway reports the status code.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`{"error":"down"}`))
	}))
	defer bad.Close()
	if err := NewGateway(bad.URL, "").Health(); err == nil {
		t.Fatalf("failing gateway reported healthy")
	} else if !strings.Contains(err.Error(), "503") {
		t.Fatalf("error lacks the status: %v", err)
	}
}

// TestGatewayHealthUnreachable proves an unreachable gateway is an error, not
// a panic or a false "ok".
func TestGatewayHealthUnreachable(t *testing.T) {
	gw := NewGateway("http://127.0.0.1:1", "")
	if err := gw.Health(); err == nil {
		t.Fatalf("unreachable gateway reported healthy")
	}
}

// TestGatewayModelsEnvelope proves the OpenAI list shape is parsed, and that
// the smart-selection aliases are filtered out (the picker offers its own).
func TestGatewayModelsEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{"id": "gpt-4o", "display_name": "GPT-4o", "context_length": 100000, "provider": "openai-gpt", "name": "gpt-4o"},
				{"id": "auto", "context_length": 100000},
				{"id": AutoAlias, "context_length": 100000},
				{"id": "claude-sonnet", "display_name": "Claude Sonnet", "context_length": 200000, "provider": "anthropic-claude", "name": "claude-sonnet"},
			},
		})
	}))
	defer srv.Close()

	models, err := NewGateway(srv.URL, "").Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 {
		t.Fatalf("want 2 models (aliases filtered), got %d: %+v", len(models), models)
	}
	for _, m := range models {
		if m.ID == "auto" || m.ID == AutoAlias {
			t.Fatalf("alias not filtered: %+v", m)
		}
	}
	// The display name and the window come from the OpenAI fields.
	for _, m := range models {
		if m.Name == "" {
			t.Fatalf("name not filled from the id: %+v", m)
		}
		if m.Display == "" {
			t.Fatalf("display not filled: %+v", m)
		}
		if m.MaxContext == 0 {
			t.Fatalf("window not filled from context_length: %+v", m)
		}
	}
}

// TestGatewayModelsLegacyArray proves the pre-2.1 bare array is still read, so
// the CLI works against an older gateway.
func TestGatewayModelsLegacyArray(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"provider":"p","name":"gpt-4o","display":"GPT-4o","max_context":1000}]`))
	}))
	defer srv.Close()

	models, err := NewGateway(srv.URL, "").Models()
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].Name != "gpt-4o" {
		t.Fatalf("models = %+v", models)
	}
}

// TestGatewayModelsError proves a failing /v1/models is an error, not an empty
// list (which would read as "no models available").
func TestGatewayModelsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
	}))
	defer srv.Close()

	if _, err := NewGateway(srv.URL, "").Models(); err == nil {
		t.Fatalf("failing /v1/models returned no error")
	}
}

// TestGatewaySendsAPIKey proves the platform key is sent in both header forms
// the gateway accepts.
func TestGatewaySendsAPIKey(t *testing.T) {
	var auth, apiKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		apiKey = r.Header.Get("X-Api-Key")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	if _, err := NewGateway(srv.URL, "sk-test").Models(); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer sk-test" {
		t.Fatalf("Authorization = %q", auth)
	}
	if apiKey != "sk-test" {
		t.Fatalf("X-Api-Key = %q", apiKey)
	}
}

// TestDefaultGatewayURL proves the env override wins over the default.
func TestDefaultGatewayURL(t *testing.T) {
	t.Setenv("XYLEM_GATEWAY_URL", "")
	if got := DefaultGatewayURL(); got != "http://127.0.0.1:10178" {
		t.Fatalf("default = %q", got)
	}
	t.Setenv("XYLEM_GATEWAY_URL", "http://gw:9000")
	if got := DefaultGatewayURL(); got != "http://gw:9000" {
		t.Fatalf("override = %q", got)
	}
	// A whitespace-only value is not an override.
	t.Setenv("XYLEM_GATEWAY_URL", "   ")
	if got := DefaultGatewayURL(); got != "http://127.0.0.1:10178" {
		t.Fatalf("whitespace override = %q", got)
	}
}

// TestResolveAPIKey proves the platform key is found in the env first, then
// in the config file.
func TestResolveAPIKey(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"api_key":"sk-from-file"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AI_GATEWAY_CONFIG", cfgPath)
	t.Setenv("XYLEM_API_KEY", "")

	key, from := ResolveAPIKey()
	if key != "sk-from-file" {
		t.Fatalf("key = %q", key)
	}
	if from != cfgPath {
		t.Fatalf("from = %q, want the config path", from)
	}

	// The env wins.
	t.Setenv("XYLEM_API_KEY", "sk-from-env")
	key, from = ResolveAPIKey()
	if key != "sk-from-env" || from != "XYLEM_API_KEY" {
		t.Fatalf("key=%q from=%q", key, from)
	}

	// No key in the override file: the search continues to the other
	// candidates, so point HOME at an empty dir to get a clean answer.
	t.Setenv("XYLEM_API_KEY", "")
	t.Setenv("AI_GATEWAY_CONFIG", filepath.Join(dir, "missing.json"))
	t.Setenv("HOME", dir)
	key, from = ResolveAPIKey()
	if key != "" || from != "" {
		t.Fatalf("key=%q from=%q, want empty", key, from)
	}
}

// TestConfigCandidatesIncludesOverride proves the env config path is the
// first candidate.
func TestConfigCandidatesIncludesOverride(t *testing.T) {
	t.Setenv("AI_GATEWAY_CONFIG", "/tmp/override.json")
	cands := configCandidates()
	if len(cands) == 0 || cands[0] != "/tmp/override.json" {
		t.Fatalf("candidates = %v", cands)
	}
}

// TestInitLanguagePrecedence proves the language priority: flag > env >
// config > system.
func TestInitLanguagePrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"language":"zh"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AI_GATEWAY_CONFIG", cfgPath)

	// The flag wins over everything.
	t.Setenv("XYLEM_LANG", "zh")
	if got := InitLanguage("en"); got != "en" {
		t.Fatalf("flag language = %q", got)
	}

	// The env wins over the config.
	if got := InitLanguage(""); got != "zh" {
		t.Fatalf("env language = %q", got)
	}

	// The config wins over the system locale.
	t.Setenv("XYLEM_LANG", "")
	t.Setenv("LANG", "en_US.UTF-8")
	if got := InitLanguage(""); got != "zh" {
		t.Fatalf("config language = %q", got)
	}

	// With no config and no env, the system locale decides.
	if err := os.WriteFile(cfgPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := InitLanguage(""); got != "en" {
		t.Fatalf("system language = %q", got)
	}
}

// TestConfigLanguageReadsField proves the config language is read and
// normalized, and an invalid value yields an empty string.
func TestConfigLanguage(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	t.Setenv("AI_GATEWAY_CONFIG", cfgPath)

	if err := os.WriteFile(cfgPath, []byte(`{"language":"en"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := configLanguage(); got != "en" {
		t.Fatalf("language = %q", got)
	}

	if err := os.WriteFile(cfgPath, []byte(`{"language":"klingon"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := configLanguage(); got != "" {
		t.Fatalf("invalid language = %q, want empty", got)
	}

	// A missing override file yields an empty string, not an error — but the
	// search continues to the other candidates, so point HOME at an empty dir.
	t.Setenv("AI_GATEWAY_CONFIG", filepath.Join(dir, "missing.json"))
	t.Setenv("HOME", dir)
	if got := configLanguage(); got != "" {
		t.Fatalf("missing config language = %q", got)
	}
}

// TestSaveConfigLanguagePreservesConfig proves only the language field changes.
func TestSaveConfigLanguagePreservesConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	original := `{"providers":[{"name":"p","api_type":"openai","base_url":"http://x"}]}`
	if err := os.WriteFile(p, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := saveConfigLanguage(p, "en"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if cfg["language"] != "en" {
		t.Fatalf("language = %v", cfg["language"])
	}
	providers, ok := cfg["providers"].([]any)
	if !ok || len(providers) != 1 {
		t.Fatalf("providers lost: %s", b)
	}
}

// TestSaveConfigLanguageCreatesFile proves a missing config is created with
// the language, so `xylem lang en` works before the first setup.
func TestSaveConfigLanguageCreatesFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := saveConfigLanguage(p, "zh"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"language": "zh"`) {
		t.Fatalf("not written: %s", b)
	}
}

// TestContainsStr proves the helper the setup command uses to avoid printing
// the same change twice.
func TestContainsStr(t *testing.T) {
	list := []string{"a", "b"}
	if !containsStr(list, "a") {
		t.Fatalf("a not found")
	}
	if containsStr(list, "c") {
		t.Fatalf("c found")
	}
	if containsStr(nil, "a") {
		t.Fatalf("found in an empty list")
	}
}

// TestVersion proves the version string is returned.
func TestVersion(t *testing.T) {
	if Version() == "" {
		t.Fatalf("empty version")
	}
}
