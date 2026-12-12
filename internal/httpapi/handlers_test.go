package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// The tests below drive the real HTTP handlers against a fake upstream. They
// are the regression net for the protocol contracts the console and the Agent
// clients depend on: the three entry points, the platform key, the model list
// shape, and the config CRUD the console calls.

// fakeUpstream serves the OpenAI and Anthropic shapes the gateway speaks.
type fakeUpstream struct {
	srv *httptest.Server
	// lastBody is the JSON body of the last upstream request (for assertions).
	lastBody map[string]any
	// lastPath is the upstream path that was called.
	lastPath string
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	t.Helper()
	f := &fakeUpstream{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.lastPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&f.lastBody)
		switch {
		case strings.HasSuffix(r.URL.Path, "/messages"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_1",
				"model":       "claude-sonnet",
				"content":     []map[string]any{{"type": "text", "text": "anthropic-ok"}},
				"stop_reason": "end_turn",
				"usage":       map[string]any{"input_tokens": 5, "output_tokens": 3},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "chatcmpl_1",
				"model": "gpt-4o",
				"choices": []map[string]any{
					{"index": 0, "message": map[string]any{"role": "assistant", "content": "openai-ok"}, "finish_reason": "stop"},
				},
				"usage": map[string]any{"prompt_tokens": 4, "completion_tokens": 2, "total_tokens": 6},
			})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// writeConfig writes a config file with one OpenAI provider pointing at base.
func writeConfig(t *testing.T, base, providerName string, platformKey string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := map[string]any{
		"providers": []map[string]any{{
			"name":       providerName,
			"api_type":   "openai",
			"base_url":   base,
			"timeout_ms": 5000,
			"models": []map[string]any{
				{"name": "gpt-4o", "display": "GPT-4o", "quality": 0.9, "cost": 0.1, "latency_ms": 700, "max_context": 100000},
			},
		}},
	}
	if platformKey != "" {
		cfg["api_key"] = platformKey
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// initRegistry loads a config file and installs it as the active registry.
func initRegistry(t *testing.T, path string) {
	t.Helper()
	reg, err := core.LoadRegistry(path)
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	core.InitRegistry(reg)
}

// do issues a request to a handler and returns the recorder.
func do(t *testing.T, h http.HandlerFunc, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	// 本机回环：Authorize 信任本机，测试的默认视角就是本机用户
	r.RemoteAddr = "127.0.0.1:54321"
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

// decode unmarshals a recorder body into v.
func decode(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), v); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
}

// doParam issues a request to a handler that takes a path parameter.
func doParam(t *testing.T, h func(http.ResponseWriter, *http.Request, string), method, path, param string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	r.RemoteAddr = "127.0.0.1:54321"
	w := httptest.NewRecorder()
	h(w, r, param)
	return w
}

func TestHealth(t *testing.T) {
	w := do(t, Health, "GET", "/health", "", nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d", w.Code)
	}
	var out map[string]string
	decode(t, w, &out)
	if out["status"] != "ok" {
		t.Fatalf("want status ok, got %+v", out)
	}
}

// TestListModelsOpenAIAndAnthropicShape locks the /v1/models contract: both
// SDK shapes read the same list, and every entry carries the context window a
// client probes for (without it, Hermes falls back to 256K).
func TestListModelsOpenAIAndAnthropicShape(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, ListModels, "GET", "/v1/models", "", nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			ID            string `json:"id"`
			Object        string `json:"object"`
			Type          string `json:"type"`
			DisplayName   string `json:"display_name"`
			ContextLength int    `json:"context_length"`
			MaxContext    int    `json:"max_context"`
			MaxOutput     int    `json:"max_output"`
		} `json:"data"`
		HasMore bool   `json:"has_more"`
		FirstID string `json:"first_id"`
		LastID  string `json:"last_id"`
	}
	decode(t, w, &out)

	if out.Object != "list" {
		t.Fatalf("want object=list, got %q", out.Object)
	}
	if out.HasMore {
		t.Fatalf("has_more must be false")
	}
	if out.FirstID == "" || out.LastID == "" {
		t.Fatalf("first_id/last_id missing: %+v", out)
	}

	byID := map[string]int{}
	for _, m := range out.Data {
		byID[m.ID] = m.ContextLength
		if m.Object != "model" || m.Type != "model" {
			t.Fatalf("entry %s lacks object/type: %+v", m.ID, m)
		}
		if m.DisplayName == "" {
			t.Fatalf("entry %s lacks display_name", m.ID)
		}
		if m.ContextLength != m.MaxContext {
			t.Fatalf("entry %s: context_length %d != max_context %d", m.ID, m.ContextLength, m.MaxContext)
		}
	}
	// Both alias names must be present: agents write the alias, clients probe it.
	for _, alias := range []string{"auto", core.AutoModelAlias} {
		if _, ok := byID[alias]; !ok {
			t.Fatalf("model list misses alias %q: %+v", alias, byID)
		}
	}
	// The window is the smallest among the enabled models: no routing decision
	// can exceed it.
	if byID["auto"] != 100000 {
		t.Fatalf("auto window = %d, want 100000", byID["auto"])
	}
}

// TestListModelsWindowIsSmallestEnabled proves the alias window is the minimum
// of the enabled models, not the maximum or a hardcoded number.
func TestListModelsWindowIsSmallestEnabled(t *testing.T) {
	up := newFakeUpstream(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"p","api_type":"openai","base_url":"` + up.srv.URL + `","models":[
		{"name":"big","max_context":1000000,"quality":0.9},
		{"name":"small","max_context":8000,"quality":0.9}]}]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	initRegistry(t, path)

	w := do(t, ListModels, "GET", "/v1/models", "", nil)
	var out struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
		} `json:"data"`
	}
	decode(t, w, &out)
	for _, m := range out.Data {
		if m.ID == "auto" || m.ID == core.AutoModelAlias {
			if m.ContextLength != 8000 {
				t.Fatalf("alias %s window = %d, want the smallest (8000)", m.ID, m.ContextLength)
			}
		}
	}
}

// TestChatCompletionsEndToEnd proves the OpenAI entry reaches the upstream and
// returns its answer.
func TestChatCompletionsEndToEnd(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, ChatCompletions, "POST", "/v1/chat/completions",
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"User-Agent": "curl/8.0"})
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	decode(t, w, &out)
	if len(out.Choices) == 0 || out.Choices[0].Message.Content != "openai-ok" {
		t.Fatalf("unexpected choices: %s", w.Body.String())
	}
	if out.Usage.PromptTokens != 4 {
		t.Fatalf("usage not carried: %s", w.Body.String())
	}
}

// TestChatCompletionsRejectsBadJSON proves a malformed body is a 400, not a
// crash.
func TestChatCompletionsRejectsBadJSON(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, ChatCompletions, "POST", "/v1/chat/completions", `{"model":`, nil)
	if w.Code != 400 {
		t.Fatalf("want 400, got %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	decode(t, w, &out)
	if out.Error.Code != "bad_request" {
		t.Fatalf("want error code bad_request, got %+v", out.Error)
	}
}

// TestMessagesEndToEnd proves the Anthropic entry converts the request, calls
// the upstream and converts the answer back.
func TestMessagesEndToEnd(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, Messages, "POST", "/v1/messages",
		`{"model":"gpt-4o","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
		map[string]string{"User-Agent": "claude-cli/1.0.0"})
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	decode(t, w, &out)
	if out.Type != "message" || out.Role != "assistant" {
		t.Fatalf("not an Anthropic message: %s", w.Body.String())
	}
	if len(out.Content) == 0 || out.Content[0].Type != "text" {
		t.Fatalf("no text block: %s", w.Body.String())
	}
	if out.StopReason == "" {
		t.Fatalf("stop_reason missing: %s", w.Body.String())
	}
	if out.Usage.InputTokens != 4 || out.Usage.OutputTokens != 2 {
		t.Fatalf("usage not carried: %s", w.Body.String())
	}
}

// TestMessagesForwardsToolsUpstream proves the Anthropic bridge sends the
// tool definitions to the upstream. Without them the model writes the call as
// prose and the agent never runs the tool.
func TestMessagesForwardsToolsUpstream(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	body := `{"model":"gpt-4o","max_tokens":64,"tools":[{"name":"Bash","description":"run a command",
		"input_schema":{"type":"object","properties":{"cmd":{"type":"string"}}}}],
		"messages":[{"role":"user","content":"run echo"}]}`
	w := do(t, Messages, "POST", "/v1/messages", body, nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	tools, ok := up.lastBody["tools"].([]any)
	if !ok || len(tools) == 0 {
		t.Fatalf("tools not forwarded upstream: %+v", up.lastBody)
	}
	tool := tools[0].(map[string]any)
	fn, ok := tool["function"].(map[string]any)
	if !ok {
		t.Fatalf("tool not in OpenAI shape: %+v", tool)
	}
	if fn["name"] != "Bash" {
		t.Fatalf("tool name lost: %+v", fn)
	}
}

// TestResponsesEndToEnd proves the Responses entry (Codex CLI) answers.
func TestResponsesEndToEnd(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, Responses, "POST", "/v1/responses",
		`{"model":"gpt-4o","input":"hi"}`,
		map[string]string{"User-Agent": "codex/1.0"})
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]any
	decode(t, w, &out)
	if out["object"] == nil {
		t.Fatalf("not a Responses object: %s", w.Body.String())
	}
}

// TestDeviceLoginGatesRemoteClients proves the device-token flow: a remote
// client with no token is rejected, and the token minted by approving a device
// code opens the LLM entries.
func TestDeviceLoginGatesRemoteClients(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	// 远程无 token：拒绝（do 默认回环，这里手动改成非回环）
	req := httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	req.RemoteAddr = "203.0.113.9:443"
	rec := httptest.NewRecorder()
	ChatCompletions(rec, req)
	if rec.Code != 401 {
		t.Fatalf("remote request without a token must be 401, got %d", rec.Code)
	}

	// 走设备登录：申请 → 轮询(pending) → 授权 → 轮询(token)
	w := do(t, StartDevice, "POST", "/api/auth/device", `{"label":"test"}`, nil)
	if w.Code != 200 {
		t.Fatalf("start device: %d %s", w.Code, w.Body.String())
	}
	var start struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	decode(t, w, &start)

	w = do(t, PollDevice, "POST", "/api/auth/device/token",
		`{"device_code":"`+start.DeviceCode+`"}`, nil)
	if w.Code != 428 {
		t.Fatalf("pending poll must be 428, got %d", w.Code)
	}

	w = do(t, ApproveDevice, "POST", "/api/auth/device/verify",
		`{"user_code":"`+start.UserCode+`"}`, nil)
	if w.Code != 200 {
		t.Fatalf("approve: %d %s", w.Code, w.Body.String())
	}

	w = do(t, PollDevice, "POST", "/api/auth/device/token",
		`{"device_code":"`+start.DeviceCode+`"}`, nil)
	if w.Code != 200 {
		t.Fatalf("approved poll must be 200, got %d %s", w.Code, w.Body.String())
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	decode(t, w, &tok)
	if tok.AccessToken == "" {
		t.Fatal("approved poll must carry an access token")
	}

	// 带 token 的远程请求：放行
	req = httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	req.RemoteAddr = "203.0.113.9:443"
	req.Header.Set("X-Api-Key", tok.AccessToken)
	rec = httptest.NewRecorder()
	ChatCompletions(rec, req)
	if rec.Code != 200 {
		t.Fatalf("remote request with a device token must be 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 错误 token：拒绝
	req = httptest.NewRequest("POST", "/v1/messages",
		strings.NewReader(`{"model":"gpt-4o","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`))
	req.RemoteAddr = "203.0.113.9:443"
	req.Header.Set("Authorization", "Bea"+"rer wrong")
	rec = httptest.NewRecorder()
	Messages(rec, req)
	if rec.Code != 401 {
		t.Fatalf("wrong token must be 401, got %d", rec.Code)
	}
}

// TestChatCompletionsStream proves stream:true returns SSE frames.
func TestChatCompletionsStream(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, ChatCompletions, "POST", "/v1/chat/completions",
		`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`, nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("want text/event-stream, got %q", ct)
	}
	body := w.Body.String()
	if !strings.Contains(body, "chat.completion.chunk") {
		t.Fatalf("no chunk frames: %s", body)
	}
	if !strings.Contains(body, "[DONE]") {
		t.Fatalf("no [DONE] sentinel: %s", body)
	}
}

// TestConfigRoundTrip proves GET/PUT /api/config is a working pair.
func TestConfigRoundTrip(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, GetConfig, "GET", "/api/config", "", nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d", w.Code)
	}
	var cfg map[string]any
	decode(t, w, &cfg)
	providers, ok := cfg["providers"].([]any)
	if !ok || len(providers) != 1 {
		t.Fatalf("unexpected providers: %s", w.Body.String())
	}

	// Save it back unchanged.
	w = do(t, SaveConfig, "PUT", "/api/config", w.Body.String(), nil)
	if w.Code != 200 {
		t.Fatalf("want 200 on save, got %d: %s", w.Code, w.Body.String())
	}
}

// TestSaveConfigRejectsBadJSON proves a broken config body is a 400 and does
// not overwrite the working config.
func TestSaveConfigRejectsBadJSON(t *testing.T) {
	up := newFakeUpstream(t)
	path := writeConfig(t, up.srv.URL, "openai-gpt", "")
	initRegistry(t, path)

	w := do(t, SaveConfig, "PUT", "/api/config", `{"providers":`, nil)
	if w.Code != 400 {
		t.Fatalf("want 400, got %d: %s", w.Code, w.Body.String())
	}

	// The file on disk must still be the good config.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "openai-gpt") {
		t.Fatalf("config was damaged by the failed save: %s", data)
	}
}

// TestProviderCRUD proves the console's provider add/delete cycle works.
func TestProviderCRUD(t *testing.T) {
	up := newFakeUpstream(t)
	path := writeConfig(t, up.srv.URL, "openai-gpt", "")
	initRegistry(t, path)

	w := do(t, AddProvider, "POST", "/api/providers",
		`{"name":"second","api_type":"openai","base_url":"`+up.srv.URL+`","models":[{"name":"m1"}]}`, nil)
	if w.Code != 200 {
		t.Fatalf("add provider: want 200, got %d: %s", w.Code, w.Body.String())
	}

	w = do(t, ListProviders, "GET", "/api/providers", "", nil)
	if w.Code != 200 {
		t.Fatalf("list providers: want 200, got %d", w.Code)
	}
	var views []map[string]any
	decode(t, w, &views)
	names := map[string]bool{}
	for _, v := range views {
		names[v["name"].(string)] = true
	}
	if !names["openai-gpt"] || !names["second"] {
		t.Fatalf("providers missing: %+v", views)
	}

	w = doParam(t, DeleteProvider, "DELETE", "/api/providers/second", "second", "")
	if w.Code != 200 {
		t.Fatalf("delete provider: want 200, got %d: %s", w.Code, w.Body.String())
	}
	w = do(t, ListProviders, "GET", "/api/providers", "", nil)
	decode(t, w, &views)
	for _, v := range views {
		if v["name"] == "second" {
			t.Fatalf("provider not deleted: %+v", views)
		}
	}
}

// TestDeleteModelWithSlashInName proves a model id containing a slash is
// deleted by query params. A path segment would split on the slash and delete
// the wrong model.
func TestDeleteModelWithSlashInName(t *testing.T) {
	up := newFakeUpstream(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"zhipu","api_type":"openai","base_url":"` + up.srv.URL + `","models":[
		{"name":"coding-zhipu/glm-5.3"},{"name":"plain"}]}]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	initRegistry(t, path)

	w := do(t, DeleteModel, "DELETE", "/api/models?provider=zhipu&name=coding-zhipu%2Fglm-5.3", "", nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}

	// Only the slashed model is gone.
	w = do(t, GetConfig, "GET", "/api/config", "", nil)
	var out struct {
		Providers []struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		} `json:"providers"`
	}
	decode(t, w, &out)
	for _, p := range out.Providers {
		for _, m := range p.Models {
			if m.Name == "coding-zhipu/glm-5.3" {
				t.Fatalf("slashed model not deleted: %s", w.Body.String())
			}
		}
	}
}

// TestDeleteModelRequiresParams proves the query params are mandatory.
func TestDeleteModelRequiresParams(t *testing.T) {
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := do(t, DeleteModel, "DELETE", "/api/models?provider=openai-gpt", "", nil)
	if w.Code != 400 {
		t.Fatalf("want 400 without the name, got %d", w.Code)
	}
}

// TestAddModel proves a model can be added by name and is persisted.
func TestAddModel(t *testing.T) {
	up := newFakeUpstream(t)
	path := writeConfig(t, up.srv.URL, "openai-gpt", "")
	initRegistry(t, path)

	w := do(t, AddModel, "POST", "/api/models",
		`{"provider":"openai-gpt","model":{"name":"gpt-4o-mini"}}`, nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}

	w = do(t, GetConfig, "GET", "/api/config", "", nil)
	if !strings.Contains(w.Body.String(), "gpt-4o-mini") {
		t.Fatalf("model not persisted: %s", w.Body.String())
	}
}

// TestStatsEndpoint proves the stats endpoint answers with the ledger shape
// the console renders.
func TestStatsEndpoint(t *testing.T) {
	w := do(t, Stats, "GET", "/api/stats", "", nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d", w.Code)
	}
	var out struct {
		Total       int64            `json:"total"`
		OK          int64            `json:"ok"`
		Err         int64            `json:"err"`
		BySource    map[string]int64 `json:"by_source"`
		ByIntent    map[string]int64 `json:"by_intent"`
		IntentStats map[string]any   `json:"intent_stats"`
		Health      map[string]any   `json:"health"`
		Recent      []map[string]any `json:"recent"`
	}
	decode(t, w, &out)
	if out.Total < 0 {
		t.Fatalf("total missing: %s", w.Body.String())
	}
	if out.BySource == nil || out.ByIntent == nil {
		t.Fatalf("maps missing: %s", w.Body.String())
	}
}

// TestServeUIIsEmbedded proves the console is served from the binary.
func TestServeUIIsEmbedded(t *testing.T) {
	w := do(t, ServeUI, "GET", "/ui/", "", nil)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("not the console HTML: %.120s", w.Body.String())
	}
}

// TestProviderModelsProxiesUpstream proves the console's model dropdown can
// ask the upstream for its list.
func TestProviderModelsProxiesUpstream(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"id": "gpt-4o"}},
		})
	}))
	defer srv.Close()

	initRegistry(t, writeConfig(t, srv.URL, "openai-gpt", ""))

	w := doParam(t, ProviderModels, "GET", "/api/providers/openai-gpt/models", "openai-gpt", "")
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	if gotPath != "/models" {
		t.Fatalf("upstream path = %q, want /models", gotPath)
	}
}

// TestUpdateProvider proves PUT replaces a provider's configuration.
func TestUpdateProvider(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	t.Setenv("XYLEM_STATS", filepath.Join(t.TempDir(), "stats.jsonl"))
	up := newFakeUpstream(t)
	path := writeConfig(t, up.srv.URL, "openai-gpt", "")
	initRegistry(t, path)

	// Update the base_url and api_key.
	newURL := up.srv.URL + "/v2"
	body := `{"name":"openai-gpt","api_type":"openai","base_url":"` + newURL + `","api_key":"sk-test-key","models":[{"name":"gpt-4o"}]}`
	w := doParam(t, UpdateProvider, "PUT", "/api/providers/openai-gpt", "openai-gpt", body)
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}

	// Verify the config was updated.
	w = do(t, GetConfig, "GET", "/api/config", "", nil)
	if !strings.Contains(w.Body.String(), newURL) {
		t.Fatalf("base_url not updated: %s", w.Body.String())
	}
}

// TestUpdateProviderNotFound proves PUT on a non-existent provider returns 404.
func TestUpdateProviderNotFound(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	t.Setenv("XYLEM_STATS", filepath.Join(t.TempDir(), "stats.jsonl"))
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	body := `{"name":"ghost","api_type":"openai","base_url":"http://x","models":[]}`
	w := doParam(t, UpdateProvider, "PUT", "/api/providers/ghost", "ghost", body)
	if w.Code != 404 {
		t.Fatalf("want 404, got %d: %s", w.Code, w.Body.String())
	}
}

// TestTestProvider proves the test endpoint returns success for a working provider.
func TestTestProvider(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	t.Setenv("XYLEM_STATS", filepath.Join(t.TempDir(), "stats.jsonl"))
	up := newFakeUpstream(t)
	initRegistry(t, writeConfig(t, up.srv.URL, "openai-gpt", ""))

	w := doParam(t, TestProvider, "POST", "/api/providers/openai-gpt/test", "openai-gpt", "")
	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var result map[string]any
	decode(t, w, &result)
	if result["ok"] != true {
		t.Fatalf("want ok=true, got %+v", result)
	}
}

// TestTestProviderNoModels proves the test endpoint returns 400 when the provider has no models.
func TestTestProviderNoModels(t *testing.T) {
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	t.Setenv("XYLEM_STATS", filepath.Join(t.TempDir(), "stats.jsonl"))
	up := newFakeUpstream(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"empty","api_type":"openai","base_url":"` + up.srv.URL + `","models":[]}]}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	initRegistry(t, path)

	w := doParam(t, TestProvider, "POST", "/api/providers/empty/test", "empty", "")
	if w.Code != 400 {
		t.Fatalf("want 400, got %d: %s", w.Code, w.Body.String())
	}
}
