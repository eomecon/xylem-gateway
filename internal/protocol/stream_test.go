package protocol

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eomecon/xylem/internal/core"
)

// The three stream types are closed from more than one place (the normal end
// of the handler, the mid-answer error path, the one-shot fallback). Each of
// those used to write its own terminator, so a request that reached two of
// them handed the client two complete endings and the answer rendered twice.
// These tests pin the idempotence guard: one stream, one closing sequence.

// TestChatStreamFinishIsIdempotent proves a second Finish writes nothing.
func TestChatStreamFinishIsIdempotent(t *testing.T) {
	rec := httptest.NewRecorder()
	stream, ok := NewChatStream(rec, "xylem-auto-1.1")
	if !ok {
		t.Fatal("NewChatStream refused a ResponseRecorder")
	}
	if err := stream.Write(core.Chunk{ID: "chatcmpl-1", Model: "gpt-4o", Content: "hi"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	stream.Finish("stop")
	stream.Finish("stop")

	body := rec.Body.String()
	if n := strings.Count(body, "[DONE]"); n != 1 {
		t.Fatalf("[DONE] appears %d times, want 1\n%s", n, body)
	}
	if n := strings.Count(body, `"finish_reason":"stop"`); n != 1 {
		t.Fatalf("finish chunk appears %d times, want 1\n%s", n, body)
	}
	if n := strings.Count(body, `"content":"hi"`); n != 1 {
		t.Fatalf("the answer text appears %d times, want 1\n%s", n, body)
	}
}

// TestAnthropicStreamFinishIsIdempotent proves a second Finish does not
// repeat content_block_stop / message_delta / message_stop.
func TestAnthropicStreamFinishIsIdempotent(t *testing.T) {
	rec := httptest.NewRecorder()
	stream, ok := NewAnthropicStream(rec, "xylem-auto-1.1")
	if !ok {
		t.Fatal("NewAnthropicStream refused a ResponseRecorder")
	}
	if err := stream.Write(core.Chunk{ID: "msg_1", Model: "claude-sonnet", Content: "hi"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	stream.Finish("end_turn", &core.Usage{PromptTokens: 3, CompletionTokens: 2})
	stream.Finish("end_turn", &core.Usage{PromptTokens: 3, CompletionTokens: 2})

	body := rec.Body.String()
	for _, want := range []string{"event: content_block_stop", "event: message_delta", "event: message_stop"} {
		if n := strings.Count(body, want); n != 1 {
			t.Fatalf("%q appears %d times, want 1\n%s", want, n, body)
		}
	}
	if n := strings.Count(body, `"text":"hi"`); n != 1 {
		t.Fatalf("the answer text appears %d times, want 1\n%s", n, body)
	}
}

// TestResponsesStreamFinishIsIdempotent proves a second Finish does not
// repeat response.completed (which carries the whole output again).
func TestResponsesStreamFinishIsIdempotent(t *testing.T) {
	rec := httptest.NewRecorder()
	stream, ok := NewResponsesStream(rec, "xylem-auto-1.1")
	if !ok {
		t.Fatal("NewResponsesStream refused a ResponseRecorder")
	}
	if err := stream.Write(core.Chunk{ID: "resp_1", Model: "gpt-4o", Content: "hi"}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	stream.Finish("stop", &core.Usage{PromptTokens: 3, CompletionTokens: 2})
	stream.Finish("stop", &core.Usage{PromptTokens: 3, CompletionTokens: 2})

	body := rec.Body.String()
	for _, want := range []string{"event: response.completed", "event: response.output_text.done", "event: response.output_item.done"} {
		if n := strings.Count(body, want); n != 1 {
			t.Fatalf("%q appears %d times, want 1\n%s", want, n, body)
		}
	}
	if n := strings.Count(body, `"delta":"hi"`); n != 1 {
		t.Fatalf("the answer text appears %d times, want 1\n%s", n, body)
	}
}
