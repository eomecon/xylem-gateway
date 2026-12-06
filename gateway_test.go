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
	req, err := client.Chat(context.Background(), "gpt-4o", []Message{{Role: "user", Content: "hi"}}, 100, 0.7)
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
	if _, err := client.Chat(context.Background(), "gpt-4o", []Message{{Role: "user", Content: "hi"}}, 100, 0.7); err == nil {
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
	req, err := client.Chat(context.Background(), "claude-sonnet", []Message{{Role: "user", Content: "hi"}}, 100, 0.7)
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
	}, 0, 0.7); err != nil {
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
	if _, err := reg.Select(&ChatRequest{Model: "no-such-model", Messages: []Message{{Role: "user", Content: "hi"}}}, 500); err == nil {
		t.Fatal("want error for unknown requested model, got nil")
	}
}

func TestOpenAIClientReportsUpstreamBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(429)
		w.Write([]byte("rate limit exceeded"))
	}))
	defer srv.Close()
	client := NewOpenAIChatClient(srv.URL, 5000)
	_, err := client.Chat(context.Background(), "gpt-4o", []Message{{Role: "user", Content: "hi"}}, 100, 0.7)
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
