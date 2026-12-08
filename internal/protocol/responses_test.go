package protocol

import (
	"encoding/json"
	"github.com/eomecon/xylem-gateway/internal/core"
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

// TestResponsesSSEEmitsToolCalls checks the Responses event sequence for a
// tool call: the client has to see the call opened, the arguments streamed,
// and the item closed.
func TestResponsesSSEEmitsToolCalls(t *testing.T) {
	rec := httptest.NewRecorder()
	stream, ok := NewResponsesStream(rec, "xylem-auto-1.1")
	if !ok {
		t.Fatal("ResponseRecorder should expose http.Flusher")
	}
	if err := stream.Write(core.Chunk{ID: "resp_1", ToolCalls: []core.ToolCallDelta{{
		Index: 0, ID: "call_9", Type: "function", Name: "shell", Arguments: `{"command":"ls"}`,
	}}}); err != nil {
		t.Fatal(err)
	}
	stream.Finish("tool_calls", &core.Usage{PromptTokens: 3, CompletionTokens: 4})

	body := rec.Body.String()
	for _, want := range []string{
		"event: response.created",
		"event: response.output_item.added",
		"event: response.function_call_arguments.delta",
		"event: response.completed",
		`"call_id":"call_9"`,
		`"name":"shell"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("SSE missing %q\n%s", want, body)
		}
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("bad content type %q", ct)
	}
	// The tool call must be closed: arguments.done + item.done + completed.output.
	if !strings.Contains(body, `"type":"response.function_call_arguments.done"`) {
		t.Fatalf("SSE missing function_call_arguments.done\n%s", body)
	}
	var completed map[string]any
	for _, block := range strings.Split(body, "\n\n") {
		for _, line := range strings.Split(block, "\n") {
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
				continue
			}
			if ev["type"] == "response.completed" {
				completed = ev
			}
		}
	}
	if completed == nil {
		t.Fatalf("no response.completed event\n%s", body)
	}
	output := completed["response"].(map[string]any)["output"].([]any)
	if len(output) != 1 {
		t.Fatalf("completed.output should have the function_call item, got %d items", len(output))
	}
	fc := output[0].(map[string]any)
	if fc["type"] != "function_call" || fc["name"] != "shell" || fc["arguments"] != `{"command":"ls"}` {
		t.Fatalf("completed.output function_call mismatch: %v", fc)
	}
}

// TestResponsesStreamCompletedCarriesText proves the accumulated text lands in
// the done events and in response.completed.output. Codex CLI reads the text
// from completed.output — an empty output there renders as an empty answer
// even when every delta carried the text.
func TestResponsesStreamCompletedCarriesText(t *testing.T) {
	rec := httptest.NewRecorder()
	stream, ok := NewResponsesStream(rec, "xylem-auto-1.1")
	if !ok {
		t.Fatal("ResponseRecorder should expose http.Flusher")
	}
	if err := stream.Write(core.Chunk{ID: "resp_1", Content: "收"}); err != nil {
		t.Fatal(err)
	}
	if err := stream.Write(core.Chunk{Content: "到"}); err != nil {
		t.Fatal(err)
	}
	stream.Finish("stop", &core.Usage{PromptTokens: 3, CompletionTokens: 2})

	body := rec.Body.String()
	// done events must carry the accumulated text, not ""
	if !strings.Contains(body, `"type":"response.output_text.done"`) ||
		!strings.Contains(body, `"text":"收到"`) {
		t.Fatalf("output_text.done should carry the accumulated text\n%s", body)
	}
	// response.completed must embed the text in output[0].content[0].text
	var completed map[string]any
	for _, block := range strings.Split(body, "\n\n") {
		for _, line := range strings.Split(block, "\n") {
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var ev map[string]any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
				continue
			}
			if ev["type"] == "response.completed" {
				completed = ev
			}
		}
	}
	if completed == nil {
		t.Fatalf("no response.completed event\n%s", body)
	}
	resp := completed["response"].(map[string]any)
	output := resp["output"].([]any)
	if len(output) != 1 {
		t.Fatalf("completed.output should have 1 item, got %d\n%s", len(output), body)
	}
	content := output[0].(map[string]any)["content"].([]any)
	text := content[0].(map[string]any)["text"]
	if text != "收到" {
		t.Fatalf("completed.output text should be 收到, got %v", text)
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
