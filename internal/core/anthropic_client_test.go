package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An Anthropic-protocol upstream needs its own dialect: tools become {name, description, input_schema},
// assistant tool_calls become tool_use blocks, tool results become tool_result blocks at the head of a
// user turn, and the reply comes back as tool_use + stop_reason=tool_use.
func TestAnthropicChatWithToolsMapsToolsAndHistory(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id":    "msg-9",
			"model": "claude-up",
			"content": []map[string]any{
				{"type": "thinking", "thinking": "先看目录", "signature": "sig-1"},
				{"type": "tool_use", "id": "toolu_9", "name": "Bash", "input": map[string]any{"command": "ls"}},
			},
			"stop_reason": "tool_use",
			"usage":       map[string]any{"input_tokens": 11, "output_tokens": 5},
		})
	}))
	defer srv.Close()

	c := NewAnthropicChatClient(srv.URL, 5000)
	req := &ChatRequest{
		Model:     "claude-up",
		MaxTokens: 64,
		Messages: []Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "列目录"},
			{Role: "assistant", Content: "我来看看", ReasoningContent: "先确认路径", ReasoningSignature: "sig-0",
				ToolCalls: []ToolCall{{ID: "toolu_1", Type: "function",
					Function: ToolCallFunction{Name: "Bash", Arguments: `{"command":"pwd"}`}}}},
			{Role: "tool", ToolCallID: "toolu_1", Content: "/tmp"},
			{Role: "user", Content: "继续"},
		},
		Tools:      json.RawMessage(`[{"type":"function","function":{"name":"Bash","description":"run","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}}]`),
		ToolChoice: json.RawMessage(`{"type":"function","function":{"name":"Bash"}}`),
	}
	resp, err := c.ChatWithTools(context.Background(), "claude-up", req, "")
	if err != nil {
		t.Fatal(err)
	}

	if got["system"] != "sys" {
		t.Fatalf("system not hoisted: %v", got["system"])
	}
	tools, _ := got["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools not forwarded: %v", got["tools"])
	}
	tool := tools[0].(map[string]any)
	schema, _ := tool["input_schema"].(map[string]any)
	if tool["name"] != "Bash" || tool["description"] != "run" || schema["type"] != "object" {
		t.Fatalf("tool not remapped to Anthropic shape: %v", tool)
	}
	tc, _ := got["tool_choice"].(map[string]any)
	if tc["type"] != "tool" || tc["name"] != "Bash" {
		t.Fatalf("tool_choice not remapped: %v", got["tool_choice"])
	}

	msgs, _ := got["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("want 3 turns (user / assistant / merged user), got %d: %v", len(msgs), msgs)
	}
	if r := msgs[0].(map[string]any)["role"]; r != "user" {
		t.Fatalf("turn 0 role = %v", r)
	}
	asst := msgs[1].(map[string]any)
	if asst["role"] != "assistant" {
		t.Fatalf("turn 1 role = %v", asst["role"])
	}
	blocks := asst["content"].([]any)
	if len(blocks) != 3 {
		t.Fatalf("assistant blocks = %v", blocks)
	}
	if b := blocks[0].(map[string]any); b["type"] != "thinking" || b["signature"] != "sig-0" {
		t.Fatalf("signed thinking must be echoed first: %v", b)
	}
	if b := blocks[1].(map[string]any); b["type"] != "text" || b["text"] != "我来看看" {
		t.Fatalf("text block lost: %v", b)
	}
	tu := blocks[2].(map[string]any)
	if tu["type"] != "tool_use" || tu["id"] != "toolu_1" || tu["name"] != "Bash" {
		t.Fatalf("tool_call not turned into tool_use: %v", tu)
	}
	if in, _ := tu["input"].(map[string]any); in["command"] != "pwd" {
		t.Fatalf("tool_use input not parsed: %v", tu["input"])
	}
	last := msgs[2].(map[string]any)["content"].([]any)
	if len(last) != 2 {
		t.Fatalf("tool result and text should share one user turn: %v", last)
	}
	if b := last[0].(map[string]any); b["type"] != "tool_result" || b["tool_use_id"] != "toolu_1" || b["content"] != "/tmp" {
		t.Fatalf("tool_result must lead the user turn: %v", b)
	}
	if b := last[1].(map[string]any); b["type"] != "text" || b["text"] != "继续" {
		t.Fatalf("trailing user text lost: %v", b)
	}

	if len(resp.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("tool_use not parsed back: %+v", resp.Choices[0].Message)
	}
	call := resp.Choices[0].Message.ToolCalls[0]
	if call.ID != "toolu_9" || call.Function.Name != "Bash" || call.Function.Arguments != `{"command":"ls"}` {
		t.Fatalf("bad tool call: %+v", call)
	}
	if resp.Choices[0].FinishReason != "tool_calls" {
		t.Fatalf("stop_reason tool_use must become finish_reason tool_calls, got %q", resp.Choices[0].FinishReason)
	}
	if resp.Choices[0].Message.ReasoningContent != "先看目录" || resp.Choices[0].Message.ReasoningSignature != "sig-1" {
		t.Fatalf("thinking/signature not captured: %+v", resp.Choices[0].Message)
	}
	if resp.Usage.TotalTokens != 16 {
		t.Fatalf("usage total = %d", resp.Usage.TotalTokens)
	}
}

func TestAnthropicStopReasonMapping(t *testing.T) {
	cases := map[string]string{
		"end_turn":      "stop",
		"stop_sequence": "stop",
		"pause_turn":    "stop",
		"":              "stop",
		"max_tokens":    "length",
		"tool_use":      "tool_calls",
		"refusal":       "content_filter",
	}
	for in, want := range cases {
		if got := openAIFinishReason(in); got != want {
			t.Fatalf("openAIFinishReason(%q)=%q want %q", in, got, want)
		}
	}
}

func TestAnthropicToolChoiceMapping(t *testing.T) {
	cases := map[string]map[string]any{
		`"auto"`:     {"type": "auto"},
		`"required"`: {"type": "any"},
		`"none"`:     {"type": "none"},
		`{"type":"function","function":{"name":"Bash"}}`: {"type": "tool", "name": "Bash"},
	}
	for in, want := range cases {
		got := anthropicToolChoice(json.RawMessage(in))
		if len(got) != len(want) {
			t.Fatalf("anthropicToolChoice(%s)=%v want %v", in, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("anthropicToolChoice(%s)[%s]=%v want %v", in, k, got[k], v)
			}
		}
	}
	if got := anthropicToolChoice(json.RawMessage(`{"type":"function","function":{}}`)); got != nil {
		t.Fatalf("nameless tool_choice must be dropped, got %v", got)
	}
}

// A tool turn has no text, and a reasoning model may return thinking alone: both are valid replies,
// only a completely empty response is an error.
func TestAnthropicResponseNeedsNoText(t *testing.T) {
	thinking := &AnthropicResponseUpstream{Content: []ContentBlock{{Type: "thinking", Thinking: "想想", Signature: "s"}}}
	resp, err := anthropicChatResponse(thinking)
	if err != nil {
		t.Fatalf("thinking-only reply rejected: %v", err)
	}
	if resp.Choices[0].Message.ReasoningContent != "想想" {
		t.Fatalf("thinking lost: %+v", resp.Choices[0].Message)
	}
	if _, err := anthropicChatResponse(&AnthropicResponseUpstream{}); err == nil {
		t.Fatal("empty upstream reply must be an error")
	}
}
