package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A reasoning provider needs its own thinking echoed back on assistant turns, and its thinking may be
// the only output when the token budget runs out while reasoning.
func TestChatWithToolsKeepsReasoningContent(t *testing.T) {
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"chatcmpl-r","model":"m","choices":[{"index":0,`+
			`"message":{"role":"assistant","content":"","reasoning_content":"thought"},"finish_reason":"length"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":8}}`)
	}))
	defer srv.Close()

	c := NewOpenAIChatClient(srv.URL, 5000)
	req := &ChatRequest{
		Model:     "m",
		MaxTokens: 8,
		Messages: []Message{
			{Role: "user", Content: "hi"},
			{Role: "assistant", Content: "", ReasoningContent: "thought", ToolCalls: []ToolCall{
				{ID: "c1", Type: "function", Function: ToolCallFunction{Name: "f", Arguments: `{}`}},
			}},
			{Role: "tool", ToolCallID: "c1", Content: "ok"},
		},
	}
	resp, err := c.ChatWithTools(context.Background(), "m", req, "")
	if err != nil {
		t.Fatal(err)
	}
	msgs, ok := sent["messages"].([]any)
	if !ok || len(msgs) != 3 {
		t.Fatalf("messages not forwarded: %v", sent["messages"])
	}
	asst, _ := msgs[1].(map[string]any)
	if asst["reasoning_content"] != "thought" {
		t.Fatalf("reasoning_content must be echoed upstream, got %v", asst)
	}
	if _, has := asst["tool_calls"]; !has {
		t.Fatalf("tool_calls dropped when content is empty: %v", asst)
	}
	if got := resp.Choices[0].Message.ReasoningContent; got != "thought" {
		t.Fatalf("reasoning_content not parsed from upstream: %q", got)
	}
	if resp.Choices[0].FinishReason != "length" {
		t.Fatalf("finish_reason lost: %q", resp.Choices[0].FinishReason)
	}
}

func TestDetectClient(t *testing.T) {
	cases := map[string]string{
		"hermes-agent/0.23.4 (cli; macos)":                     "Hermes Agent",
		"Hermes-Agent/0.23.6":                                  "Hermes Agent",
		"opencode/2.4.5":                                       "OpenCode",
		"omp/19.4.5":                                           "omp",
		"claude-cli/2.1.337 (external, cli)":                   "Claude Code",
		"codex_cli_rs/0.174.0":                                 "Codex CLI",
		"OpenAI/Python 2.15.0":                                 "OpenAI SDK",
	}
	for ua, want := range cases {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r.Header.Set("User-Agent", ua)
		if got, _ := DetectClient(r); got != want {
			t.Fatalf("DetectClient(%q)=%q want %q", ua, got, want)
		}
	}
}
