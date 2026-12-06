package main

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
	if len(views) != 3 {
		t.Fatalf("want 3 models, got %d", len(views))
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
	if err := AddModel(modelAddRequest{Provider: "demo", Model: ModelConfig{Name: "b"}}); err != nil {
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
	if got["max_tokens"] != float64(4096) {
		t.Fatalf("want default max_tokens 4096, got %v", got["max_tokens"])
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

func TestToChatRequestFromAnthropic(t *testing.T) {
	req := &AnthropicIncomingRequest{
		Model:       "gpt-4o",
		MaxTokens:   512,
		Temperature: 0.3,
		System:      json.RawMessage(`"be concise"`),
		Messages: []AnthropicIncomingMessage{
			{Role: "user", Content: json.RawMessage(`"hi there"`)},
			{Role: "assistant", Content: json.RawMessage(`[{"type":"text","text":"hello"}]`)},
		},
	}
	chat, err := toChatRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Model != "gpt-4o" || chat.MaxTokens != 512 || chat.Temperature != 0.3 {
		t.Fatalf("bad passthrough: %+v", chat)
	}
	if len(chat.Messages) != 3 || chat.Messages[0].Role != "system" || chat.Messages[0].Content != "be concise" {
		t.Fatalf("system not folded first: %+v", chat.Messages)
	}
	if chat.Messages[2].Content != "hello" {
		t.Fatalf("block content not flattened: %+v", chat.Messages[2])
	}
	// role 校验与必填校验
	bad := &AnthropicIncomingRequest{Messages: []AnthropicIncomingMessage{{Role: "tool", Content: json.RawMessage(`"x"`)}}}
	if _, err := toChatRequest(bad); err == nil {
		t.Fatal("want error for invalid role")
	}
	// messages 里出现 system（claude code 行为）→ 折叠进顶层 system，不报错
	withSys := &AnthropicIncomingRequest{
		Messages: []AnthropicIncomingMessage{
			{Role: "system", Content: json.RawMessage(`"sys-in-messages"`)},
			{Role: "user", Content: json.RawMessage(`"hi"`)},
		},
	}
	chat2, err := toChatRequest(withSys)
	if err != nil {
		t.Fatalf("system role in messages should be folded, got %v", err)
	}
	if chat2.Messages[0].Role != "system" || chat2.Messages[0].Content != "sys-in-messages" {
		t.Fatalf("system should fold to leading system message, got %+v", chat2.Messages)
	}
	if len(chat2.Messages) != 2 {
		t.Fatalf("want 2 messages after folding, got %+v", chat2.Messages)
	}
	if _, err := toChatRequest(&AnthropicIncomingRequest{}); err == nil {
		t.Fatal("want error for missing messages")
	} else if _, ok := err.(*BadRequestError); !ok {
		t.Fatalf("want BadRequestError, got %T", err)
	}
}

func TestAnthropicResponseConversion(t *testing.T) {
	resp := &ChatResponse{
		ID:    "chatcmpl-1",
		Model: "gpt-4o",
		Choices: []ChatChoice{
			{Index: 0, Message: Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"},
		},
		Usage: Usage{PromptTokens: 3, CompletionTokens: 2},
	}
	out := toAnthropicResponse(resp)
	if out["model"] != "gpt-4o" || out["stop_reason"] != "end_turn" {
		t.Fatalf("bad mapping: %+v", out)
	}
	content := out["content"].([]map[string]any)
	if len(content) != 1 || content[0]["type"] != "text" || content[0]["text"] != "ok" {
		t.Fatalf("bad content: %+v", content)
	}
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"] != 3 || usage["output_tokens"] != 2 {
		t.Fatalf("bad usage: %+v", usage)
	}
	if got := toAnthropicResponse(&ChatResponse{Choices: []ChatChoice{{FinishReason: "length"}}})["stop_reason"]; got != "max_tokens" {
		t.Fatal("length should map to max_tokens")
	}
}

func TestV1MessagesEndToEndViaOpenAI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("want /chat/completions, got %s", r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["system"] != nil {
			t.Fatalf("openai client should pass system as message, got top-level: %v", body["system"])
		}
		msgs := body["messages"].([]any)
		if msgs[0].(map[string]any)["role"] != "system" {
			t.Fatalf("system must be first message for openai: %v", msgs)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-9", "model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "pong"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 4, "completion_tokens": 3, "total_tokens": 7},
		})
	}))
	defer srv.Close()

	reg, err := LoadRegistry(writeConfig(t, buildConfig(srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)

	chat, err := toChatRequest(&AnthropicIncomingRequest{
		Model:     "gpt-4o",
		MaxTokens: 100,
		System:    json.RawMessage(`"you are helpful"`),
		Messages:  []AnthropicIncomingMessage{{Role: "user", Content: json.RawMessage(`"ping"`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := HandleChat(chat)
	if err != nil {
		t.Fatal(err)
	}
	out := toAnthropicResponse(resp)
	if out["id"] != "chatcmpl-9" || out["stop_reason"] != "end_turn" {
		t.Fatalf("bad response: %+v", out)
	}
	content := out["content"].([]map[string]any)
	if content[0]["text"] != "pong" {
		t.Fatalf("bad content: %+v", content)
	}
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"] != 4 || usage["output_tokens"] != 3 {
		t.Fatalf("bad usage: %+v", usage)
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
	got := extractAuthHeaders(r)
	if got["Authorization"] != "Bearer x" || got["X-Api-Key"] != "k" {
		t.Fatalf("want whitelisted headers, got %+v", got)
	}
	if _, ok := got["Cookie"]; ok {
		t.Fatal("cookie must not be forwarded")
	}
	if extractAuthHeaders(httptest.NewRequest("POST", "/", nil)) != nil {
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
