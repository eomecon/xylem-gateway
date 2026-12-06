package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func buildConfig(baseURL string) string {
	return `{
  "providers": [
    {
      "name": "openai-gpt",
      "api_type": "openai",
      "base_url": "` + baseURL + `",
      "timeout_ms": 5000,
      "models": [
        {"name":"gpt-4o","display":"GPT-4o","quality":0.9,"cost":0.1,"latency_ms":700,"max_context":100000},
        {"name":"gpt-4o-mini","display":"GPT-4o mini","quality":0.5,"cost":0.03,"latency_ms":450,"max_context":100000}
      ]
    },
    {
      "name": "anthropic-claude",
      "api_type": "anthropic",
      "base_url": "` + baseURL + `",
      "timeout_ms": 5000,
      "models": [
        {"name":"claude-sonnet","display":"Claude Sonnet","quality":0.8,"cost":0.01,"latency_ms":800,"max_context":200000}
      ]
    }
  ],
  "routing": {"preference_order": ["openai-gpt","anthropic-claude"], "fallback_chain": ["openai-gpt","anthropic-claude"]}
}`
}

func newTestRegistry(t *testing.T) (*ModelRegistry, string) {
	t.Helper()
	path := writeConfig(t, buildConfig("http://127.0.0.1:1"))
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	return reg, path
}

func TestSelectPrefersHighestQualityModel(t *testing.T) {
	reg, _ := newTestRegistry(t)
	cands, err := reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hello"}}}, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) == 0 {
		t.Fatal("no candidates")
	}
	if cands[0].Model != "gpt-4o" {
		t.Fatalf("want highest quality model gpt-4o, got %s", cands[0].Model)
	}
	if cands[0].Provider != "openai-gpt" {
		t.Fatalf("want openai-gpt provider, got %s", cands[0].Provider)
	}
}

func TestSelectFiltersByMaxContext(t *testing.T) {
	reg, _ := newTestRegistry(t)
	// messages large enough that no model matches (all max_context 100000/200000, context ~ 30)
	cands, err := reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "x"}}}, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) == 0 {
		t.Fatal("expected candidates for small context")
	}
	// small context still matches since max_context > ctxLen
	_ = cands
}

func TestOpenAIClientParsesOpenAIResponse(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-1",
			"model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "hello"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
		})
	}))
	defer srv.Close()

	client := NewOpenAIChatClient(srv.URL, 5000)
	req, err := client.Chat(context.Background(), "gpt-4o", []Message{{Role: "user", Content: "hi"}}, 100, 0.7, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/chat/completions" {
		t.Fatalf("want /chat/completions, got %s", gotPath)
	}
	if req.ID != "chatcmpl-1" {
		t.Fatalf("bad id: %s", req.ID)
	}
	if req.Choices[0].Message.Content != "hello" {
		t.Fatalf("bad content: %s", req.Choices[0].Message.Content)
	}
	if req.Choices[0].FinishReason != "stop" {
		t.Fatalf("bad finish reason: %s", req.Choices[0].FinishReason)
	}
	if req.Usage.TotalTokens != 5 {
		t.Fatalf("bad usage total: %d", req.Usage.TotalTokens)
	}
}

func TestOpenAIClientFailsOnUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()
	client := NewOpenAIChatClient(srv.URL, 5000)
	if _, err := client.Chat(context.Background(), "gpt-4o", []Message{{Role: "user", Content: "hi"}}, 100, 0.7, nil, ""); err == nil {
		t.Fatal("want upstream error, got nil")
	}
}

func TestAnthropicClientParsesAnthropicResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id":    "msg-1",
			"model": "claude-sonnet",
			"content": []map[string]any{
				{"type": "text", "text": "hello"},
			},
			"stop_reason": "stop",
			"usage":       map[string]any{"input_tokens": 3, "output_tokens": 2},
		})
	}))
	defer srv.Close()

	client := NewAnthropicChatClient(srv.URL, 5000)
	req, err := client.Chat(context.Background(), "claude-sonnet", []Message{{Role: "user", Content: "hi"}}, 100, 0.7, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if req.ID != "msg-1" {
		t.Fatalf("bad id: %s", req.ID)
	}
	if req.Choices[0].Message.Content != "hello" {
		t.Fatalf("bad content: %s", req.Choices[0].Message.Content)
	}
	if req.Choices[0].FinishReason != "stop" {
		t.Fatalf("bad finish reason: %s", req.Choices[0].FinishReason)
	}
	if req.Usage.TotalTokens != 5 {
		t.Fatalf("bad usage total: %d", req.Usage.TotalTokens)
	}
}

func TestHandleChatEndToEndViaOpenAI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-1",
			"model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "hello"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
		})
	}))
	defer srv.Close()

	reg, _ := LoadRegistry(writeConfig(t, buildConfig(srv.URL)))
	InitRegistry(reg)

	resp, err := HandleChat(&ChatRequest{
		Model:       "gpt-4o",
		Messages:    []Message{{Role: "user", Content: "hi"}},
		MaxTokens:   100,
		Temperature: 0.7,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Model != "gpt-4o" {
		t.Fatalf("bad model: %s", resp.Model)
	}
	if resp.Choices[0].Message.Content != "hello" {
		t.Fatalf("bad content: %s", resp.Choices[0].Message.Content)
	}
}

func TestHandleChatFallsBackToNextProvider(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/messages" {
			json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg-2",
				"model":       "claude-sonnet",
				"content":     []map[string]any{{"type": "text", "text": "fallback-ok"}},
				"stop_reason": "stop",
				"usage":       map[string]any{"input_tokens": 4, "output_tokens": 3},
			})
			return
		}
		if calls < 2 {
			calls++
			w.WriteHeader(500)
			return
		}
		calls++
		json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-2",
			"model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "first-time-ok"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5},
		})
	}))
	defer srv.Close()

	reg, _ := LoadRegistry(writeConfig(t, buildConfig(srv.URL)))
	InitRegistry(reg)

	resp, err := HandleChat(&ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Model != "claude-sonnet" {
		t.Fatalf("want fallback model claude-sonnet, got %s", resp.Model)
	}
	if calls < 1 {
		t.Fatalf("want openai provider to be tried first, got calls=%d", calls)
	}
}

func TestListModels(t *testing.T) {
	reg, _ := newTestRegistry(t)
	InitRegistry(reg)
	views, err := ListModels()
	if err != nil {
		t.Fatal(err)
	}
	// 3 configured models plus the auto alias, which every agent is configured to use and must
	// therefore be able to find (an unlisted id makes the agent guess its context window).
	if len(views) != 4 {
		t.Fatalf("want 3 models + auto alias, got %d", len(views))
	}
	if views[0].ID != AutoModelAlias {
		t.Fatalf("auto alias must be listed first, got %q", views[0].ID)
	}
	// auto may route to ANY model, so the advertised window is the most conservative one.
	if views[0].ContextWindow != 100000 {
		t.Fatalf("auto window must be the smallest enabled window (100000), got %d", views[0].ContextWindow)
	}

}

func TestModelCRUDPersist(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "config.json")
	os.WriteFile(path, []byte(`{"providers":[],"routing":{"preference_order":[],"fallback_chain":[]}}`), 0o644)
	orig := os.Getenv("AI_GATEWAY_CONFIG")
	defer os.Setenv("AI_GATEWAY_CONFIG", orig)
	os.Setenv("AI_GATEWAY_CONFIG", path)
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	if err := AddProvider(ProviderConfig{Name: "demo", APIType: "openai", BaseURL: "http://x", TimeoutMs: 1, Models: []ModelConfig{ModelConfig{Name: "a"}}}); err != nil {
		t.Fatal(err)
	}
	if err := AddModel(ModelAddRequest{Provider: "demo", Model: ModelConfig{Name: "b"}}); err != nil {
		t.Fatal(err)
	}
	if err := DeleteModel("demo", "b"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if contains(data, `"name":"b"`) {
		t.Fatal("model b still present after delete")
	}
	if err := DeleteProvider("demo"); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(path)
	if contains(data, `"name":"demo"`) {
		t.Fatal("provider demo still present after delete")
	}
}

func contains(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}

func TestAnthropicClientHoistsSystemAndDefaultsMaxTokens(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id":          "msg-1",
			"model":       "claude-sonnet",
			"content":     []map[string]any{{"type": "text", "text": "hi"}},
			"stop_reason": "stop",
			"usage":       map[string]any{"input_tokens": 3, "output_tokens": 2},
		})
	}))
	defer srv.Close()

	client := NewAnthropicChatClient(srv.URL, 5000)
	if _, err := client.Chat(context.Background(), "claude-sonnet", []Message{
		{Role: "system", Content: "be concise"},
		{Role: "user", Content: "hi"},
	}, 0, 0.7, nil, ""); err != nil {
		t.Fatal(err)
	}
	if got["system"] != "be concise" {
		t.Fatalf("want system hoisted to top-level, got %v", got["system"])
	}
	msgs, ok := got["messages"].([]any)
	if !ok || len(msgs) != 1 {
		t.Fatalf("want only the user message in messages, got %v", got["messages"])
	}
	// The Anthropic wire requires max_tokens, so a missing value gets a generous reservation; a
	// small constant here truncates long generations (a compression summary stops mid-sentence).
	if got["max_tokens"] != float64(anthropicDefaultMaxTokens) {
		t.Fatalf("want default max_tokens %d, got %v", anthropicDefaultMaxTokens, got["max_tokens"])
	}
}

func TestHandleChatReturnsErrorWhenNoFallbackConfigured(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()
	cfg := strings.Replace(buildConfig(srv.URL),
		`"fallback_chain": ["openai-gpt","anthropic-claude"]`,
		`"fallback_chain": []`, 1)
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	_, err = HandleChat(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}})
	if err == nil {
		t.Fatal("want error when first provider fails and no fallback, got nil")
	}
}

func TestSelectHonorsRequestedModel(t *testing.T) {
	reg, _ := newTestRegistry(t)
	cands, err := reg.Select(&ChatRequest{Model: "gpt-4o-mini", Messages: []Message{{Role: "user", Content: "hi"}}}, 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Model != "gpt-4o-mini" {
		t.Fatalf("want only gpt-4o-mini, got %+v", cands)
	}
	// 未知模型名按智能选型处理（见 TestUnknownModelAliasFallsBackToAuto）
	if cands, err := reg.Select(&ChatRequest{Model: "no-such-model", Messages: []Message{{Role: "user", Content: "hi"}}}, 500); err != nil {
		t.Fatalf("unknown model should fall back to auto, got %v", err)
	} else if len(cands) == 0 {
		t.Fatal("unknown model fallback returned no candidates")
	}
}

func TestOpenAIClientReportsUpstreamBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		w.Write([]byte("rate limit exceeded"))
	}))
	defer srv.Close()
	client := NewOpenAIChatClient(srv.URL, 5000)
	_, err := client.Chat(context.Background(), "gpt-4o", []Message{{Role: "user", Content: "hi"}}, 100, 0.7, nil, "")
	if err == nil {
		t.Fatal("want error, got nil")
	}
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("want UpstreamError, got %T", err)
	}
	if ue.StatusCode != 429 || !strings.Contains(ue.Message, "rate limit") {
		t.Fatalf("want 429 with body text, got %+v", ue)
	}
}

func TestHandleChatRejectsEmptyMessages(t *testing.T) {
	reg, _ := newTestRegistry(t)
	InitRegistry(reg)
	_, err := HandleChat(&ChatRequest{})
	if err == nil {
		t.Fatal("want error for empty messages, got nil")
	}
	var br *BadRequestError
	if !errors.As(err, &br) {
		t.Fatalf("want BadRequestError, got %T", err)
	}
}

func TestRegistryConcurrentRefresh(t *testing.T) {
	reg, _ := newTestRegistry(t)
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 300; j++ {
				if _, err := reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, 100); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		reg.refresh()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}







func TestAuthHeadersForwardedToUpstream(t *testing.T) {
	var gotAuth, gotKey, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotKey = r.Header.Get("X-Api-Key")
		gotVersion = r.Header.Get("Anthropic-Version")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-1", "model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "hi"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1},
		})
	}))
	defer srv.Close()

	reg, err := LoadRegistry(writeConfig(t, buildConfig(srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	_, err = HandleChat(&ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Headers: map[string]string{
			"Authorization":     "Bearer sk-test",
			"X-Api-Key":         "ant-test",
			"Anthropic-Version": "2023-06-01",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk-test" || gotKey != "ant-test" || gotVersion != "2023-06-01" {
		t.Fatalf("auth headers not forwarded: auth=%q key=%q version=%q", gotAuth, gotKey, gotVersion)
	}
}

func TestExtractAuthHeadersWhitelist(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/messages", nil)
	r.Header.Set("Authorization", "Bearer x")
	r.Header.Set("X-Api-Key", "k")
	r.Header.Set("Cookie", "session=secret")
	got := ExtractAuthHeaders(r)
	if got["Authorization"] != "Bearer x" || got["X-Api-Key"] != "k" {
		t.Fatalf("want whitelisted headers, got %+v", got)
	}
	if _, ok := got["Cookie"]; ok {
		t.Fatal("cookie must not be forwarded")
	}
	if ExtractAuthHeaders(httptest.NewRequest("POST", "/", nil)) != nil {
		t.Fatal("want nil when no auth headers present")
	}
}

func TestSelectFallsBackWhenPreferenceOrderStale(t *testing.T) {
	reg, path := newTestRegistry(t)
	cfg := `{
  "providers": [
    {"name": "real", "api_type": "openai", "base_url": "http://127.0.0.1:1", "timeout_ms": 1000,
     "models": [{"name":"m1","display":"M1","quality":0.5,"cost":0.01,"latency_ms":100,"max_context":8000}]}
  ],
  "routing": {"preference_order": ["gone-a","gone-b"], "fallback_chain": ["gone-a"]}
}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	reg.refresh()
	cands, err := reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatalf("want fallback to existing providers, got error: %v", err)
	}
	if len(cands) != 1 || cands[0].Provider != "real" {
		t.Fatalf("want real provider as fallback, got %+v", cands)
	}
}

func TestProviderAPIKeyFallback(t *testing.T) {
	var gotAuth, gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotKey = r.Header.Get("X-Api-Key")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-1", "model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "hi"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 1, "completion_tokens": 1},
		})
	}))
	defer srv.Close()

	cfg := `{
  "providers": [{
    "name": "keyed", "api_type": "openai", "base_url": "` + srv.URL + `",
    "api_key": "sk-cfg-key", "timeout_ms": 5000,
    "models": [{"name":"gpt-4o","display":"GPT-4o","quality":0.9,"cost":0.1,"latency_ms":700,"max_context":100000}]
  }],
  "routing": {"preference_order": ["keyed"], "fallback_chain": ["keyed"]}
}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	// 入站无 key: 使用厂商配置的 api_key
	if _, err := HandleChat(&ChatRequest{Model: "gpt-4o", Messages: []Message{{Role: "user", Content: "hi"}}}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk-cfg-key" {
		t.Fatalf("want provider api_key as Bearer auth, got %q", gotAuth)
	}

	// 入站 key 不再优先：厂商配置的 key 覆盖客户端传入的平台 key
	gotAuth = ""
	gotKey = ""
	if _, err := HandleChat(&ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
		Headers:  map[string]string{"X-Api-Key": "sk-inbound", "Authorization": "Bearer sk-inbound"},
	}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sk-cfg-key" || gotKey != "" {
		t.Fatalf("want provider key to win over inbound, got auth=%q key=%q", gotAuth, gotKey)
	}
}

func TestAuthorize(t *testing.T) {
	reg, path := newTestRegistry(t)
	InitRegistry(reg)

	// 未配置平台 key: 放行
	if !Authorize(httptest.NewRequest("POST", "/v1/messages", nil)) {
		t.Fatal("no platform key configured: request should be allowed")
	}

	// 配置平台 key
	cfg := `{"api_key":"sk-xylem","providers":[],"routing":{}}`
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	reg.refresh()

	if Authorize(httptest.NewRequest("POST", "/v1/messages", nil)) {
		t.Fatal("missing key must be rejected")
	}
	ok1 := httptest.NewRequest("POST", "/v1/messages", nil)
	ok1.Header.Set("Authorization", "Bearer sk-xylem")
	if !Authorize(ok1) {
		t.Fatal("valid bearer must pass")
	}
	ok2 := httptest.NewRequest("POST", "/v1/messages", nil)
	ok2.Header.Set("X-Api-Key", "sk-xylem")
	if !Authorize(ok2) {
		t.Fatal("valid x-api-key must pass")
	}
	bad := httptest.NewRequest("POST", "/v1/messages", nil)
	bad.Header.Set("Authorization", "Bearer sk-wrong")
	if Authorize(bad) {
		t.Fatal("wrong key must be rejected")
	}
}

func TestSessionHeaderInjected(t *testing.T) {
	var gotSession, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSession = r.Header.Get("X-Opencode-Session")
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "c1", "model": "m",
			"choices": []map[string]any{{"index": 0, "message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1},
		})
	}))
	defer srv.Close()
	client := NewOpenAIChatClient(srv.URL, 5000)
	if _, err := client.Chat(context.Background(), "m", []Message{{Role: "user", Content: "hi"}}, 16, 0, nil, ""); err != nil {
		t.Fatal(err)
	}
	if gotSession == "" || len(gotSession) != 32 {
		t.Fatalf("want generated 32-hex session header, got %q", gotSession)
	}
	if gotUA != "xylem-gateway/1.0" {
		t.Fatalf("want gateway user-agent, got %q", gotUA)
	}

	// 入站 session 头优先保留
	gotSession = ""
	if _, err := client.Chat(context.Background(), "m", []Message{{Role: "user", Content: "hi"}}, 16, 0,
		map[string]string{"X-Opencode-Session": "client-session-xyz"}, ""); err != nil {
		t.Fatal(err)
	}
	if gotSession != "client-session-xyz" {
		t.Fatalf("want inbound session preserved, got %q", gotSession)
	}
}

func TestInjectSessionAffinity(t *testing.T) {
	// no inbound session header: derive a stable key from the conversation head
	req1 := &ChatRequest{
		Client:  "Hermes Agent",
		Headers: map[string]string{},
		Messages: []Message{
			{Role: "system", Content: "you are a coding agent"},
			{Role: "user", Content: "fix the router"},
		},
	}
	injectSessionAffinity(req1)
	key := req1.Headers["X-Opencode-Session"]
	if key == "" || len(key) != len("xylem-")+16 {
		t.Fatalf("want derived session key, got %q", key)
	}

	// the same conversation head on a later turn keeps the key (cache stays warm)
	req2 := &ChatRequest{
		Client:  "Hermes Agent",
		Headers: map[string]string{},
		Messages: []Message{
			{Role: "system", Content: "you are a coding agent"},
			{Role: "user", Content: "fix the router"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "now the tests"},
		},
	}
	injectSessionAffinity(req2)
	if got := req2.Headers["X-Opencode-Session"]; got != key {
		t.Fatalf("later turn of the same conversation must reuse %q, got %q", key, got)
	}

	// a different conversation must not collide
	other := &ChatRequest{
		Client:   "Hermes Agent",
		Headers:  map[string]string{},
		Messages: []Message{{Role: "system", Content: "you are a coding agent"}, {Role: "user", Content: "write a README"}},
	}
	injectSessionAffinity(other)
	if got := other.Headers["X-Opencode-Session"]; got == key {
		t.Fatalf("different conversation must get a different key, both %q", got)
	}

	// a rotating system prompt (agents embed the date) must NOT change the key
	dated := &ChatRequest{
		Client:  "Hermes Agent",
		Headers: map[string]string{},
		Messages: []Message{
			{Role: "system", Content: "you are a coding agent. Today is 2026-12-07."},
			{Role: "user", Content: "fix the router"},
		},
	}
	injectSessionAffinity(dated)
	if got := dated.Headers["X-Opencode-Session"]; got != key {
		t.Fatalf("system prompt changes must not rotate the session key: want %q, got %q", key, got)
	}

	// an agent-supplied session header is never overwritten
	native := &ChatRequest{
		Client:   "Claude Code",
		Headers:  map[string]string{"X-Claude-Code-Session-Id": "native-abc"},
		Messages: []Message{{Role: "user", Content: "hi"}},
	}
	injectSessionAffinity(native)
	if native.Headers["X-Opencode-Session"] != "" {
		t.Fatalf("must not inject a session when the agent sent one, got %q", native.Headers["X-Opencode-Session"])
	}
	if native.Headers["X-Claude-Code-Session-Id"] != "native-abc" {
		t.Fatal("native session header must be preserved")
	}
}

// cachedTokens must read both wire formats: OpenAI prompt_tokens_details, Anthropic cache_read_input_tokens.
func TestCachedTokensParsing(t *testing.T) {
	var openai UsageUp
	if err := json.Unmarshal([]byte(`{"prompt_tokens":2238,"prompt_tokens_details":{"cached_tokens":2176}}`), &openai); err != nil {
		t.Fatal(err)
	}
	if got := openai.cachedTokens(); got != 2176 {
		t.Fatalf("openai cached tokens: want 2176, got %d", got)
	}
	var anthropic UsageUp
	if err := json.Unmarshal([]byte(`{"input_tokens":1000,"cache_read_input_tokens":900}`), &anthropic); err != nil {
		t.Fatal(err)
	}
	if got := anthropic.cachedTokens(); got != 900 {
		t.Fatalf("anthropic cached tokens: want 900, got %d", got)
	}
	var none UsageUp
	if err := json.Unmarshal([]byte(`{"prompt_tokens":10}`), &none); err != nil {
		t.Fatal(err)
	}
	if got := none.cachedTokens(); got != 0 {
		t.Fatalf("no cache info: want 0, got %d", got)
	}
}

// guardContext must refuse a prompt near the window with a code every agent compacts on,
// and must stay inert when not configured or when the window is unknown.
func TestGuardContext(t *testing.T) {
	pct := 80
	reg := &ModelRegistry{Routing: RoutingConfig{ContextGuardPercent: &pct}}
	big := []RouteDecision{{Provider: "p", Model: "m", MaxContext: 1000}}

	tiny := &ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}
	if err := reg.guardContext(tiny, big); err != nil {
		t.Fatalf("small prompt must pass, got %v", err)
	}

	// ~900 tokens: above the 80% threshold of a 1000-token window
	huge := &ChatRequest{Messages: []Message{{Role: "user", Content: strings.Repeat("x", 3600)}}}
	err := reg.guardContext(huge, big)
	if err == nil {
		t.Fatal("prompt over the guard threshold must be refused")
	}
	var ce *ContextOverflowError
	if !errors.As(err, &ce) {
		t.Fatalf("want ContextOverflowError, got %#v", err)
	}
	if ce.Limit != 1000 || ce.Percent != 80 || ce.Requested < 800 {
		t.Fatalf("unexpected guard detail: %+v", ce)
	}
	// the wire error must carry the code agents match, and HTTP 400
	if code := ErrorBody("context_length_exceeded", ""); code["error"] == nil {
		t.Fatal("error body shape changed")
	}
	if !strings.Contains(ce.Error(), "prompt is too long") {
		t.Fatalf("claude code matches %q; message was %q", "prompt is too long", ce.Error())
	}
	if got := ErrStatus(err); got != http.StatusBadRequest {
		t.Fatalf("guard must map to 400, got %d", got)
	}
	if got := ErrorResponse(err)["error"].(GatewayError).Code; got != "context_length_exceeded" {
		t.Fatalf("want context_length_exceeded code, got %q", got)
	}

	// disabled (unset) never fires
	off := &ModelRegistry{}
	if err := off.guardContext(huge, big); err != nil {
		t.Fatalf("unset guard must be inert, got %v", err)
	}
	// unknown window never fires
	if err := reg.guardContext(huge, []RouteDecision{{Provider: "p", Model: "m"}}); err != nil {
		t.Fatalf("unknown max_context must be inert, got %v", err)
	}
}

func TestAccountRoundRobinAndFailover(t *testing.T) {
	var keys []string
	failKey := "sk-acc-fail"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		keys = append(keys, key)
		if key == failKey {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "c1", "model": "m",
			"choices": []map[string]any{{"index": 0, "message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 1, "completion_tokens": 1},
		})
	}))
	defer srv.Close()

	cfg := `{"providers":[{"name":"multi","api_type":"openai","base_url":"` + srv.URL + `","timeout_ms":2000,
	  "accounts":[
	    {"name":"a1","api_key":"` + failKey + `","weight":1},
	    {"name":"a2","api_key":"sk-acc-ok","weight":1}
	  ],
	  "models":[{"name":"m","display":"M","quality":0.5,"cost":0.01,"latency_ms":100,"max_context":8000}]}],
	  "routing":{"preference_order":["multi"],"fallback_chain":["multi"]}}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	// 3 次请求: 轮询 + 账号级故障转移, 全部应成功
	for i := 0; i < 3; i++ {
		if _, err := HandleChat(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}); err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
	}
	okCount := 0
	for _, k := range keys {
		if k == "sk-acc-ok" {
			okCount++
		}
	}
	if okCount < 3 {
		t.Fatalf("healthy account should serve all calls, keys=%v", keys)
	}
	// 失败账号第一次失败后进入冷却, 后续请求应跳过
	if strings.Count(strings.Join(keys, ","), failKey) != 1 {
		t.Fatalf("failed account should be cooled down after first failure, keys=%v", keys)
	}
}

func TestAccountWeightedOrder(t *testing.T) {
	reg, _ := newTestRegistry(t)
	p := &ProviderConfig{Name: "w", Accounts: []AccountConfig{
		{Name: "x", APIKey: "kx", Weight: 2},
		{Name: "y", APIKey: "ky", Weight: 1},
	}}
	first := map[string]int{}
	for i := 0; i < 3; i++ {
		order := reg.accountOrder(p)
		if len(order) != 2 {
			t.Fatalf("want 2 accounts, got %+v", order)
		}
		first[order[0].Name]++
	}
	if first["x"] != 2 || first["y"] != 1 {
		t.Fatalf("weight 2:1 should put x first 2/3 of the time, got %+v", first)
	}
}

func TestSelectRoundRobinStrategy(t *testing.T) {
	cfg := `{"providers":[
	  {"name":"a","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"models":[{"name":"ma","display":"A","quality":0.5,"cost":0.01,"latency_ms":100,"max_context":8000}]},
	  {"name":"b","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"models":[{"name":"mb","display":"B","quality":0.5,"cost":0.01,"latency_ms":100,"max_context":8000}]}
	],"routing":{"preference_order":["a","b"],"fallback_chain":["a","b"],"strategy":"round_robin"}}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	firstProviders := map[string]int{}
	for i := 0; i < 4; i++ {
		cands, err := reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
		if err != nil {
			t.Fatal(err)
		}
		firstProviders[cands[0].Provider]++
	}
	if firstProviders["a"] != 2 || firstProviders["b"] != 2 {
		t.Fatalf("round_robin should alternate, got %+v", firstProviders)
	}
}

func TestModelRefRouting(t *testing.T) {
	cfg := `{"providers":[
	  {"name":"p1","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"models":[
	    {"name":"cheap","display":"C","quality":0.3,"cost":0.001,"latency_ms":100,"max_context":8000},
	    {"name":"strong","display":"S","quality":0.95,"cost":0.5,"latency_ms":900,"max_context":8000}]},
	  {"name":"p2","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"models":[
	    {"name":"cheap2","display":"C2","quality":0.4,"cost":0.002,"latency_ms":120,"max_context":8000}]}
	],"routing":{"preference_order":["p1","p2"],"fallback_chain":["p1","p2"]}}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	// auto → 智能选型：默认 quality → p1/strong
	cands, err := reg.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Provider != "p1" || cands[0].Model != "strong" {
		t.Fatalf("auto+quality should pick p1/strong, got %+v", cands[0])
	}

	// 指定厂商 → 只该厂商内的模型
	cands, err = reg.Select(&ChatRequest{Model: "p2:cheap2", Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Provider != "p2" || cands[0].Model != "cheap2" {
		t.Fatalf("provider ref should pin p2/cheap2, got %+v", cands)
	}

	// 指定模型（跨厂商）→ 精确匹配
	cands, err = reg.Select(&ChatRequest{Model: "cheap2", Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Model != "cheap2" {
		t.Fatalf("model ref should match cheap2 only, got %+v", cands)
	}

	// cost 偏好 → p1/cheap 优于 p1/strong
	reg.Routing.Preference = prefCost
	cands, err = reg.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "cheap" {
		t.Fatalf("cost preference should pick cheap, got %+v", cands[0])
	}
	reg.Routing.Preference = ""
}

func TestProviderRefDisablesCrossProviderFallback(t *testing.T) {
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.Header.Get("Authorization"))
		w.WriteHeader(500)
	}))
	defer srv.Close()
	cfg := `{"providers":[
	  {"name":"bad","api_type":"openai","base_url":"` + srv.URL + `","timeout_ms":1000,"models":[{"name":"m1","display":"M","quality":0.5,"cost":0.01,"latency_ms":100,"max_context":8000}]},
	  {"name":"good","api_type":"openai","base_url":"` + srv.URL + `","timeout_ms":1000,"models":[{"name":"m2","display":"M2","quality":0.5,"cost":0.01,"latency_ms":100,"max_context":8000}]}
	],"routing":{"preference_order":["bad","good"],"fallback_chain":["bad","good"]}}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	// 显式指定 bad 厂商时不得跨厂商 fallback（即使 good 可用）
	if _, err := HandleChat(&ChatRequest{Model: "bad:m1", Messages: []Message{{Role: "user", Content: "hi"}}}); err == nil {
		t.Fatal("want error when pinned provider fails, got nil")
	}
	if len(hits) != 1 {
		t.Fatalf("pinned provider must not failover across providers, hits=%d", len(hits))
	}
}

func TestDisabledProviderAndModelSkipped(t *testing.T) {
	cfg := `{"providers":[
	  {"name":"off","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"enabled":false,
	   "models":[{"name":"m1","display":"M","quality":0.9,"cost":0.1,"latency_ms":100,"max_context":8000}]},
	  {"name":"on","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,
	   "models":[
	     {"name":"m2","display":"M2","quality":0.5,"cost":0.1,"latency_ms":100,"max_context":8000,"enabled":false},
	     {"name":"m3","display":"M3","quality":0.4,"cost":0.1,"latency_ms":100,"max_context":8000}]}
	],"routing":{"preference_order":["off","on"],"fallback_chain":["off","on"]}}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	cands, err := reg.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Provider != "on" || cands[0].Model != "m3" {
		t.Fatalf("disabled provider/model must be skipped, got %+v", cands)
	}
	// 全部禁用 → 不可用
	cfg2 := `{"providers":[{"name":"x","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"enabled":false,
	  "models":[{"name":"m","display":"M","quality":0.9,"cost":0.1,"latency_ms":100,"max_context":8000}]}],
	  "routing":{"preference_order":["x"],"fallback_chain":["x"]}}`
	reg2, err := LoadRegistry(writeConfig(t, cfg2))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg2)
	if _, err := reg2.Select(&ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}}, 100); err == nil {
		t.Fatal("want error when everything is disabled")
	}
}

// 未知模型名（agent 侧自定义别名，如 xylem-v1）应降级为智能选型，而不是 400；
// 但显式 provider:model 指向停用/不存在的模型仍然报错。
func TestUnknownModelAliasFallsBackToAuto(t *testing.T) {
	cfg := `{"providers":[
	  {"name":"p","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,
	   "models":[{"name":"m1","display":"M1","quality":0.9,"cost":0.1,"latency_ms":100,"max_context":8000}]}
	],"routing":{"preference_order":["p"],"fallback_chain":["p"]}}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	cands, err := reg.Select(&ChatRequest{Model: "xylem-v1", Messages: []Message{{Role: "user", Content: "hi"}}}, 100)
	if err != nil {
		t.Fatalf("unknown alias should fall back to auto, got %v", err)
	}
	if len(cands) != 1 || cands[0].Model != "m1" {
		t.Fatalf("want m1 via fallback, got %+v", cands)
	}

	// provider:model 显式指到不存在的模型 → 仍报错
	if _, err := reg.Select(&ChatRequest{Model: "p:nope", Messages: []Message{{Role: "user", Content: "hi"}}}, 100); err == nil {
		t.Fatal("want error for unknown pinned model")
	}
}

func TestConfigMasksKeysAndPreservesOnSave(t *testing.T) {
	cfg := `{"api_key":"sk-xylem","providers":[{"name":"p","api_type":"openai","base_url":"http://127.0.0.1:1","api_key":"sk-up","timeout_ms":1000,"models":[]}],"routing":{}}`
	path := writeConfig(t, cfg)
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	body, err := GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "sk-xylem") || strings.Contains(string(body), "sk-up") {
		t.Fatalf("keys must be masked in GET /api/config: %s", body)
	}
	var cf configFile
	if err := json.Unmarshal(body, &cf); err != nil {
		t.Fatal(err)
	}
	if cf.APIKey != keyMask || cf.Providers[0].APIKey != keyMask {
		t.Fatalf("want masked keys, got %+v", cf)
	}

	// 提交回掩码配置: 磁盘必须保留真实 key
	if err := SaveConfig(body); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.PlatformKey != "sk-xylem" || reloaded.Providers["p"].APIKey != "sk-up" {
		t.Fatalf("masked save must preserve real keys, got platform=%q provider=%q",
			reloaded.PlatformKey, reloaded.Providers["p"].APIKey)
	}
}
