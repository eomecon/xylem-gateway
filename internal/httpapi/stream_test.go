package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

func TestWriteChatSSEEmitsChunksAndDone(t *testing.T) {
	resp := &core.ChatResponse{
		ID:    "chatcmpl-test",
		Model: "xylem-auto-1.1",
		Choices: []core.ChatChoice{{
			Index:        0,
			Message:      core.Message{Role: "assistant", Content: "hello"},
			FinishReason: "stop",
		}},
	}
	rec := httptest.NewRecorder()
	WriteChatSSE(rec, resp)

	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("content type = %q", got)
	}
	body := rec.Body.String()
	for _, want := range []string{"chat.completion.chunk", `"content":"hello"`, `"finish_reason":"stop"`, "data: [DONE]"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	if n := strings.Count(body, "data: "); n != 4 {
		t.Fatalf("want 4 data frames (role, content, finish, [DONE]), got %d:\n%s", n, body)
	}
}

func TestWriteChatSSEIncludesToolCalls(t *testing.T) {
	resp := &core.ChatResponse{
		ID:    "chatcmpl-tool",
		Model: "xylem-auto-1.1",
		Choices: []core.ChatChoice{{
			Message: core.Message{
				Role: "assistant",
				ToolCalls: []core.ToolCall{{
					ID: "call_1", Type: "function",
					Function: core.ToolCallFunction{Name: "read", Arguments: `{"path":"/tmp/x"}`},
				}},
			},
			FinishReason: "tool_calls",
		}},
	}
	rec := httptest.NewRecorder()
	WriteChatSSE(rec, resp)
	body := rec.Body.String()
	if !strings.Contains(body, `"tool_calls"`) || !strings.Contains(body, `"name":"read"`) {
		t.Fatalf("tool call missing from stream:\n%s", body)
	}
	if !strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Fatalf("finish reason missing:\n%s", body)
	}
}
