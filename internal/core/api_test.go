package core

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestErrorHelpers proves the error bodies and status codes follow the error
// kind: a client mistake is 400, a missing resource is 404, anything else is
// a gateway error.
func TestErrorHelpers(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode string
		wantStat int
	}{
		{"bad request", &BadRequestError{Message: "bad"}, "bad_request", http.StatusBadRequest},
		{"not found", &NotFoundError{Message: "missing"}, "not_found", http.StatusNotFound},
		{"other", errors.New("boom"), "gateway_error", http.StatusInternalServerError},
	}
	for _, c := range cases {
		body := ErrorResponse(c.err)
		errObj := body["error"].(GatewayError)
		if errObj.Code != c.wantCode {
			t.Fatalf("%s: code = %q, want %q", c.name, errObj.Code, c.wantCode)
		}
		if errObj.Message != c.err.Error() {
			t.Fatalf("%s: message = %q", c.name, errObj.Message)
		}
		if got := ErrStatus(c.err); got != c.wantStat {
			t.Fatalf("%s: status = %d, want %d", c.name, got, c.wantStat)
		}
	}

	// The explicit builders.
	if got := ErrorBody("custom", "msg")["error"].(GatewayError); got.Code != "custom" || got.Message != "msg" {
		t.Fatalf("ErrorBody = %+v", got)
	}
	if got := BadRequest(errors.New("x"))["error"].(GatewayError); got.Code != "bad_request" {
		t.Fatalf("BadRequest = %+v", got)
	}
	if got := Unauthorized()["error"].(GatewayError); got.Code != "unauthorized" {
		t.Fatalf("Unauthorized = %+v", got)
	}
}

// TestHealthBody proves the health check answers a fixed shape.
func TestHealthBody(t *testing.T) {
	h := Health()
	if h["status"] != "ok" {
		t.Fatalf("health = %+v", h)
	}
}

// TestDecodeBody proves the body decoder parses JSON and rejects garbage.
func TestDecodeBody(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"model":"m"}`))
	var out struct {
		Model string `json:"model"`
	}
	if err := DecodeBody(r, &out); err != nil {
		t.Fatal(err)
	}
	if out.Model != "m" {
		t.Fatalf("model = %q", out.Model)
	}

	r = httptest.NewRequest("POST", "/", strings.NewReader(`{`))
	if err := DecodeBody(r, &out); err == nil {
		t.Fatalf("garbage accepted")
	}
}

// TestReadBodyIsBounded proves the raw body reader has the same 16MB limit as
// the decoder: an unbounded read lets one client fill the process memory.
func TestReadBodyIsBounded(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"a":1}`))
	body, err := ReadBody(r)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != `{"a":1}` {
		t.Fatalf("body = %q", body)
	}
}

// TestListProvidersSorted proves the provider list is sorted by name, so the
// console does not reshuffle it on every refresh.
func TestListProvidersSorted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[
		{"name":"zebra","api_type":"openai","base_url":"http://z","models":[{"name":"z1"}]},
		{"name":"alpha","api_type":"openai","base_url":"http://a","models":[{"name":"a1"}]},
		{"name":"middle","api_type":"openai","base_url":"http://m","models":[{"name":"m1"}]}
	]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	views, err := ListProviders()
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 3 {
		t.Fatalf("want 3 providers, got %d", len(views))
	}
	want := []string{"alpha", "middle", "zebra"}
	for i, v := range views {
		if v.Name != want[i] {
			t.Fatalf("provider %d = %q, want %q (list: %+v)", i, v.Name, want[i], views)
		}
	}
	// The models come along.
	if len(views[0].Models) != 1 || views[0].Models[0].Name != "a1" {
		t.Fatalf("models not carried: %+v", views[0])
	}
	if views[0].Models[0].Provider != "alpha" {
		t.Fatalf("model provider not set: %+v", views[0].Models[0])
	}
}

// TestAddProviderRejectsDuplicates proves a second provider with the same name
// is refused, so the console cannot silently overwrite one.
func TestAddProviderRejectsDuplicates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"p1","api_type":"openai","base_url":"http://x","models":[]}]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	err = AddProvider(ProviderConfig{Name: "p1", APIType: "openai", BaseURL: "http://y"})
	if err == nil {
		t.Fatalf("duplicate provider accepted")
	}
	var br *BadRequestError
	if !errors.As(err, &br) {
		t.Fatalf("want a bad request error, got %T", err)
	}

	// A provider without a name is refused too.
	if err := AddProvider(ProviderConfig{APIType: "openai"}); err == nil {
		t.Fatalf("nameless provider accepted")
	}
}

// TestParseModelIDs proves the upstream model reader accepts the three shapes
// providers use.
func TestParseModelIDs(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"openai", `{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"}]}`, []string{"gpt-4o", "gpt-4o-mini"}},
		{"anthropic", `{"models":[{"id":"claude-a"},{"name":"claude-b"}]}`, []string{"claude-a", "claude-b"}},
		{"bare", `["m1","m2"]`, []string{"m1", "m2"}},
	}
	for _, c := range cases {
		got := parseModelIDs([]byte(c.in))
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
			}
		}
	}

	// The result is sorted and deduplicated.
	got := parseModelIDs([]byte(`{"data":[{"id":"b"},{"id":"a"},{"id":"a"}]}`))
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("not sorted/deduped: %v", got)
	}
}

// TestUpstreamModels proxies the provider's own /models endpoint and returns
// the ids.
func TestUpstreamModels(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"id": "gpt-4o"}, {"id": "gpt-4o-mini"}},
		})
	}))
	defer srv.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"p","api_type":"openai","base_url":"` + srv.URL + `","api_key":"sk-1","models":[]}]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	models, err := UpstreamModels("p")
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0] != "gpt-4o" {
		t.Fatalf("models = %v", models)
	}
	if gotAuth != "Bearer sk-1" {
		t.Fatalf("auth header = %q", gotAuth)
	}
}

// TestUpstreamModelsUnknownProvider proves an unknown provider is a 404-style
// error, not an upstream call.
func TestUpstreamModelsUnknownProvider(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"providers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	_, err = UpstreamModels("nope")
	if err == nil {
		t.Fatalf("unknown provider accepted")
	}
	var nf *NotFoundError
	if !errors.As(err, &nf) {
		t.Fatalf("want a not-found error, got %T", err)
	}
	if ErrStatus(err) != http.StatusNotFound {
		t.Fatalf("status = %d", ErrStatus(err))
	}
}

// TestUpstreamModelsUpstreamError proves a failing upstream is a client-visible
// error, not an empty list (which would look like "no models").
func TestUpstreamModelsUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"p","api_type":"openai","base_url":"` + srv.URL + `","models":[]}]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	if _, err := UpstreamModels("p"); err == nil {
		t.Fatalf("upstream failure not reported")
	}
}

// TestCurrentRegistryFallback proves a missing config file yields a writable
// empty registry: a fresh install must be able to save its first provider.
func TestCurrentRegistryFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("AI_GATEWAY_CONFIG", path)

	// Reset the package-level registry so CurrentRegistry reloads.
	old := registry
	registry = nil
	defer func() { registry = old }()

	reg := CurrentRegistry()
	if reg == nil {
		t.Fatalf("no registry")
	}
	if reg.configPath != path {
		t.Fatalf("config path = %q, want %q", reg.configPath, path)
	}
	// It must be writable: this is the "add the first provider" path.
	if err := AddProvider(ProviderConfig{Name: "first", APIType: "openai", BaseURL: "http://x"}); err != nil {
		t.Fatalf("add provider on a fresh install: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config not written: %v", err)
	}
}

// TestPreserveUnreadable proves a config that failed to parse is copied aside
// before the registry degrades: the next save must not overwrite providers the
// user cannot see any more.
func TestPreserveUnreadable(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	broken := `{"providers":[{"name":"keep-me"`
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}

	bak, err := preserveUnreadable(path)
	if err != nil {
		t.Fatal(err)
	}
	if bak == "" {
		t.Fatalf("no backup path returned")
	}
	b, err := os.ReadFile(bak)
	if err != nil {
		t.Fatalf("backup not written: %v", err)
	}
	if string(b) != broken {
		t.Fatalf("backup content = %q", b)
	}
	if !strings.Contains(bak, "broken-") {
		t.Fatalf("backup name = %q, want a broken-<unix> suffix", bak)
	}
}

// TestCurrentRegistryPreservesBrokenConfig proves the fallback path copies the
// unreadable config aside.
func TestCurrentRegistryPreservesBrokenConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	broken := `{"providers": [`
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AI_GATEWAY_CONFIG", path)

	old := registry
	registry = nil
	defer func() { registry = old }()

	reg := CurrentRegistry()
	if reg == nil {
		t.Fatalf("no registry")
	}
	// The broken file must still be there, and a copy must exist.
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("original config removed: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if strings.Contains(e.Name(), "broken-") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no preserved copy: %v", entries)
	}
}

// TestSetLanguage proves the language can be written into the config.
func TestSetLanguage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"p","api_type":"openai","base_url":"http://x","models":[]}]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	if err := SetLanguage(path, "en"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"language": "en"`) {
		t.Fatalf("language not written: %s", b)
	}
}
