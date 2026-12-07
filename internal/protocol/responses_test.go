package protocol

import (
	"github.com/eomecon/xylem-gateway/internal/core"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResponsesToChatRequest(t *testing.T) {
	raw := `{
	  "model": "xylem-auto-1.1",
	  "instructions": "be brief",
	  "input": [
	    {"type":"message","role":"developer","content":[{"type":"input_text","text":"dev rules"}]},
	    {"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},
	    {"type":"function_call","call_id":"call_1","name":"shell","arguments":"{\"command\":\"ls\"}"},
	    {"type":"function_call_output","call_id":"call_1","output":"a.txt"},
	    {"type":"reasoning","summary":[]}
	  ],
	  "tools": [
	    {"type":"function","name":"shell","description":"run","parameters":{"type":"object"}},
	    {"type":"web_search"}
	  ],
	  "tool_choice": "auto",
	  "max_output_tokens": 128
	}`
	var req ResponsesRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatal(err)
	}
	chat, err := responsesToChatRequest(&req)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Source != "responses" || chat.Model != "xylem-auto-1.1" || chat.MaxTokens != 128 {
		t.Fatalf("bad header fields: %+v", chat)
	}
	if len(chat.Messages) != 5 {
		t.Fatalf("want 5 messages, got %d: %+v", len(chat.Messages), chat.Messages)
	}
	if chat.Messages[0].Role != "system" { // instructions
		t.Fatalf("instructions should be system, got %q", chat.Messages[0].Role)
	}
	if chat.Messages[1].Role != "system" || chat.Messages[1].Content != "dev rules" {
		t.Fatalf("developer should map to system, got %+v", chat.Messages[1])
	}
	if chat.Messages[4].Role != "tool" || chat.Messages[4].ToolCallID != "call_1" {
		t.Fatalf("tool output not mapped: %+v", chat.Messages[4])
	}
	fc := chat.Messages[3]
	if fc.Role != "assistant" || len(fc.ToolCalls) != 1 || fc.ToolCalls[0].Function.Name != "shell" {
		t.Fatalf("function_call not mapped: %+v", fc)
	}
	// 只保留 function 类型工具
	var tools []map[string]any
	if err := json.Unmarshal(chat.Tools, &tools); err != nil {
		t.Fatalf("tools not marshaled: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("want 1 chat tool, got %d", len(tools))
	}
}

func TestResponsesSSEEmitsToolCalls(t *testing.T) {
	resp := &core.ChatResponse{
		Model: "m",
		Choices: []core.ChatChoice{{
			Message: core.Message{
				Role: "assistant",
				ToolCalls: []core.ToolCall{{
					ID:       "call_9",
					Function: core.ToolCallFunction{Name: "shell", Arguments: `{"command":"ls"}`},
				}},
			},
		}},
		Usage: core.Usage{PromptTokens: 3, CompletionTokens: 4},
	}
	rec := httptest.NewRecorder()
	writeResponsesSSE(rec, resp, "xylem-auto-1.1")
	body := rec.Body.String()
	for _, want := range []string{
		"event: response.created",
		"event: response.output_item.added",
		"event: response.function_call_arguments.delta",
		"event: response.function_call_arguments.done",
		"event: response.completed",
		`"call_id":"call_9"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("SSE missing %q\n%s", want, body)
		}
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("bad content type %q", ct)
	}
}

func TestResponsesNonStreamShape(t *testing.T) {
	resp := &core.ChatResponse{
		ID:    "chatcmpl-abc",
		Model: "m",
		Choices: []core.ChatChoice{{
			Message: core.Message{Role: "assistant", Content: "收到"},
		}},
		Usage: core.Usage{PromptTokens: 5, CompletionTokens: 2},
	}
	obj := buildResponseObject(resp, "xylem-auto-1.1", "completed")
	if !strings.HasPrefix(obj["id"].(string), "resp_") {
		t.Fatalf("response id should be prefixed: %v", obj["id"])
	}
	output := obj["output"].([]map[string]any)
	if len(output) != 1 || output[0]["type"] != "message" {
		t.Fatalf("bad output: %+v", output)
	}
	usage := obj["usage"].(map[string]any)
	if usage["input_tokens"] != 5 || usage["output_tokens"] != 2 {
		t.Fatalf("bad usage: %+v", usage)
	}
}
