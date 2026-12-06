package protocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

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
	chat, err := ToChatRequest(req)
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
	if _, err := ToChatRequest(bad); err == nil {
		t.Fatal("want error for invalid role")
	}
	// messages 里出现 system（claude code 行为）→ 折叠进顶层 system，不报错
	withSys := &AnthropicIncomingRequest{
		Messages: []AnthropicIncomingMessage{
			{Role: "system", Content: json.RawMessage(`"sys-in-messages"`)},
			{Role: "user", Content: json.RawMessage(`"hi"`)},
		},
	}
	chat2, err := ToChatRequest(withSys)
	if err != nil {
		t.Fatalf("system role in messages should be folded, got %v", err)
	}
	if chat2.Messages[0].Role != "system" || chat2.Messages[0].Content != "sys-in-messages" {
		t.Fatalf("system should fold to leading system message, got %+v", chat2.Messages)
	}
	if len(chat2.Messages) != 2 {
		t.Fatalf("want 2 messages after folding, got %+v", chat2.Messages)
	}
	if _, err := ToChatRequest(&AnthropicIncomingRequest{}); err == nil {
		t.Fatal("want error for missing messages")
	} else if _, ok := err.(*core.BadRequestError); !ok {
		t.Fatalf("want core.BadRequestError, got %T", err)
	}
}

func TestAnthropicResponseConversion(t *testing.T) {
	resp := &core.ChatResponse{
		ID:    "chatcmpl-1",
		Model: "gpt-4o",
		Choices: []core.ChatChoice{
			{Index: 0, Message: core.Message{Role: "assistant", Content: "ok"}, FinishReason: "stop"},
		},
		Usage: core.Usage{PromptTokens: 3, CompletionTokens: 2},
	}
	out := ToAnthropicResponse(resp)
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
	if got := ToAnthropicResponse(&core.ChatResponse{Choices: []core.ChatChoice{{FinishReason: "length"}}})["stop_reason"]; got != "max_tokens" {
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

	reg, err := core.LoadRegistry(writeConfig(t, buildConfig(srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	core.InitRegistry(reg)

	chat, err := ToChatRequest(&AnthropicIncomingRequest{
		Model:     "gpt-4o",
		MaxTokens: 100,
		System:    json.RawMessage(`"you are helpful"`),
		Messages:  []AnthropicIncomingMessage{{Role: "user", Content: json.RawMessage(`"ping"`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := core.HandleChat(chat)
	if err != nil {
		t.Fatal(err)
	}
	out := ToAnthropicResponse(resp)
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

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func buildConfig(baseURL string) string {
	return `{"providers":[
	  {"name":"openai-gpt","api_type":"openai","base_url":"` + baseURL + `","timeout_ms":5000,
	   "models":[{"name":"gpt-4o","display":"GPT-4o","quality":0.9,"cost":0.1,"latency_ms":700,"max_context":100000}]}
	],"routing":{"preference_order":["openai-gpt"],"fallback_chain":["openai-gpt"]}}`
}
