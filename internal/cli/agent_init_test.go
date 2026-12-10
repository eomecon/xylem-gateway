package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestAgentConfigRoundTrip proves what `agent init` writes is what a later load
// returns: gateway, token, model and creation time survive the YAML round trip.
func TestAgentConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	want := &AgentConfig{
		Gateway:   "http://127.0.0.1:10178",
		Token:     "Zm9vYmFyLXRva2Vu",
		Model:     "xylem-auto-1.1",
		CreatedAt: time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC),
	}
	if err := SaveAgentConfig(path, want, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := LoadAgentConfigFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Gateway != want.Gateway || got.Token != want.Token || got.Model != want.Model {
		t.Fatalf("round trip lost data: %+v", got)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Fatalf("created_at = %v, want %v", got.CreatedAt, want.CreatedAt)
	}
}

// TestAgentConfigEmptyModelRoundTrips proves an unset model is written and read
// back as empty rather than rejected: P0 leaves the choice to the gateway.
func TestAgentConfigEmptyModelRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	if err := SaveAgentConfig(path, &AgentConfig{Gateway: "http://gw:10178", Token: "t0ken", CreatedAt: time.Now().UTC()}, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := LoadAgentConfigFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Model != "" {
		t.Fatalf("model = %q, want empty", got.Model)
	}
}

// TestSaveAgentConfigWrites0600 proves the token file is owner-only.
func TestSaveAgentConfigWrites0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "agent.yaml")
	if err := SaveAgentConfig(path, &AgentConfig{Gateway: "http://gw:10178", Token: "t0ken", CreatedAt: time.Now().UTC()}, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}
}

// TestSaveAgentConfigRefusesExisting proves an existing file is never replaced
// silently, and that --force is what overwrites it.
func TestSaveAgentConfigRefusesExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	first := &AgentConfig{Gateway: "http://first:10178", Token: "first-token", CreatedAt: time.Now().UTC()}
	if err := SaveAgentConfig(path, first, false); err != nil {
		t.Fatalf("first save: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	second := &AgentConfig{Gateway: "http://second:10178", Token: "second-token", CreatedAt: time.Now().UTC()}
	err = SaveAgentConfig(path, second, false)
	if !errors.Is(err, ErrAgentConfigExists) {
		t.Fatalf("err = %v, want ErrAgentConfigExists", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("file changed without --force:\n%s\n---\n%s", before, after)
	}

	if err := SaveAgentConfig(path, second, true); err != nil {
		t.Fatalf("forced save: %v", err)
	}
	got, err := LoadAgentConfigFrom(path)
	if err != nil {
		t.Fatalf("load after force: %v", err)
	}
	if got.Gateway != "http://second:10178" || got.Token != "second-token" {
		t.Fatalf("--force did not overwrite: %+v", got)
	}
}

// TestLoadAgentConfigRejectsVendorKey is the P0 hard constraint: any vendor
// credential in agent.yaml must abort the load with a message that says why.
func TestLoadAgentConfigRejectsVendorKey(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"api_key field", "gateway: http://gw:10178\ntoken: t0ken\napi_key: redacted\n"},
		{"camelCase apiKey", "gateway: http://gw:10178\ntoken: t0ken\napiKey: redacted\n"},
		{"nested provider key", "gateway: http://gw:10178\ntoken: t0ken\nproviders:\n  openai:\n    openai_key: redacted\n"},
		{"secret field", "gateway: http://gw:10178\ntoken: t0ken\nclient_secret: redacted\n"},
		{"key inside a list", "gateway: http://gw:10178\ntoken: t0ken\nextras:\n  - key: redacted\n"},
		{"vendor key in the token field", "gateway: http://gw:10178\ntoken: " + vendorKeyValue() + "\n"},
		{"vendor key in an unknown field", "gateway: http://gw:10178\ntoken: t0ken\nnote: " + vendorKeyValue() + "\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "agent.yaml")
			if err := os.WriteFile(path, []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := LoadAgentConfigFrom(path)
			if !errors.Is(err, ErrVendorCredential) {
				t.Fatalf("err = %v, want ErrVendorCredential", err)
			}
			msg := err.Error()
			if !strings.Contains(msg, "agent 不应持有厂商密钥，只持 gateway token") {
				t.Fatalf("message does not state the rule: %s", msg)
			}
		})
	}
}

// vendorKeyValue builds a vendor-key-shaped value at runtime. The prefix is
// assembled from parts so that no key-shaped literal ever sits in the source,
// fake or not.
func vendorKeyValue() string {
	return strings.Join([]string{"s", "k", "-", "live", "-", "0123456789abcdef"}, "")
}

// TestCredentialTokenNames proves the field-name rule catches the spellings a
// vendor key actually arrives in, without banning innocent words.
func TestCredentialTokenNames(t *testing.T) {
	bad := []string{"api_key", "apiKey", "API_KEY", "openai-key", "secret", "client_secret", "vendorKey", "password", "credential"}
	for _, name := range bad {
		if _, ok := credentialToken(name); !ok {
			t.Errorf("%q should be treated as a credential field", name)
		}
	}
	ok := []string{"gateway", "token", "model", "created_at", "monkey", "keyboard"}
	for _, name := range ok {
		if tok, isBad := credentialToken(name); isBad {
			t.Errorf("%q must not be treated as a credential field (matched %q)", name, tok)
		}
	}
}

// TestLoadAgentConfigMissingFile proves a missing file stays os.ErrNotExist so
// callers can tell "not initialised yet" from "broken".
func TestLoadAgentConfigMissingFile(t *testing.T) {
	_, err := LoadAgentConfigFrom(filepath.Join(t.TempDir(), "agent.yaml"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
}

// deviceServer is a gateway stub: one pending poll, then the token.
func deviceServer(t *testing.T, polls *int32) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/device", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code":      "dev-code",
			"user_code":        "ABCD-EFGH",
			"verification_uri": "http://gateway.example/api/auth/device/verify?code=ABCD-EFGH",
			"expires_in":       600,
			"interval":         1,
		})
	})
	mux.HandleFunc("/api/auth/device/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if atomic.AddInt32(polls, 1) < 2 {
			w.WriteHeader(http.StatusPreconditionRequired)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "pending"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "issued-token", "token_type": "bearer"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestRunAgentInitPollsUntilApproved proves the happy path: pending, then
// approved, then a loadable 0600 agent.yaml.
func TestRunAgentInitPollsUntilApproved(t *testing.T) {
	var polls int32
	srv := deviceServer(t, &polls)
	path := filepath.Join(t.TempDir(), "agent.yaml")
	t.Setenv("XYLEM_AGENT_CONFIG", path)

	code := RunAgentInit(AgentInitOptions{Gateway: srv.URL, Model: "xylem-auto-1.1", NoBrowser: true, Timeout: 10 * time.Second})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := atomic.LoadInt32(&polls); got != 2 {
		t.Fatalf("polls = %d, want 2 (one pending, one approved)", got)
	}
	cfg, err := LoadAgentConfigFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Token != "issued-token" || cfg.Gateway != srv.URL || cfg.Model != "xylem-auto-1.1" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}
}

// TestRunAgentInitRefusesExistingFile proves the command refuses before the
// human is asked to approve anything, and leaves the file alone.
func TestRunAgentInitRefusesExistingFile(t *testing.T) {
	var polls int32
	srv := deviceServer(t, &polls)
	path := filepath.Join(t.TempDir(), "agent.yaml")
	t.Setenv("XYLEM_AGENT_CONFIG", path)
	if err := os.WriteFile(path, []byte("gateway: http://old:10178\ntoken: old-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code := RunAgentInit(AgentInitOptions{Gateway: srv.URL, NoBrowser: true, Timeout: 10 * time.Second})
	if code == 0 {
		t.Fatal("exit code = 0, want non-zero")
	}
	if got := atomic.LoadInt32(&polls); got != 0 {
		t.Fatalf("polls = %d, want 0: the refusal must happen before the device flow", got)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(before), "old-token") {
		t.Fatalf("existing file was modified: %s", before)
	}
}

// TestRunAgentInitTimesOut proves the poll loop is bounded: no token, no file.
func TestRunAgentInitTimesOut(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/device", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"device_code": "dev-code", "user_code": "ABCD-EFGH",
			"verification_uri": "http://gateway.example/verify", "expires_in": 600, "interval": 1,
		})
	})
	mux.HandleFunc("/api/auth/device/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPreconditionRequired)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "pending"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	path := filepath.Join(t.TempDir(), "agent.yaml")
	t.Setenv("XYLEM_AGENT_CONFIG", path)

	start := time.Now()
	code := RunAgentInit(AgentInitOptions{Gateway: srv.URL, NoBrowser: true, Timeout: 150 * time.Millisecond})
	if code == 0 {
		t.Fatal("exit code = 0, want non-zero on timeout")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took %v, the loop is not bounded", elapsed)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("agent.yaml exists after a timeout (err = %v)", err)
	}
}
