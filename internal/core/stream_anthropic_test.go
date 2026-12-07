package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeAnthropicStream serves the Anthropic event dialect.
type fakeAnthropicStream struct {
	srv        *httptest.Server
	chunks     []string
	toolArgs   []string
	firstDelay time.Duration
	gap        time.Duration
}

func newFakeAnthropicStream(t *testing.T) *fakeAnthropicStream {
	t.Helper()
	f := &fakeAnthropicStream{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		if f.firstDelay > 0 {
			time.Sleep(f.firstDelay)
		}
		send := func(event, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
			flusher.Flush()
		}
		send("message_start", `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet","usage":{"input_tokens":12}}}`)
		send("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		for i, c := range f.chunks {
			if i > 0 && f.gap > 0 {
				time.Sleep(f.gap)
			}
			send("content_block_delta", fmt.Sprintf(
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}}`, c))
		}
		send("content_block_stop", `{"type":"content_block_stop","index":0}`)
		for _, a := range f.toolArgs {
			send("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"Bash"}}`)
			send("content_block_delta", fmt.Sprintf(
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":%q}}`, a))
			send("content_block_stop", `{"type":"content_block_stop","index":1}`)
		}
		send("message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":7}}`)
		send("message_stop", `{"type":"message_stop"}`)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// TestStreamAnthropicReadsEvents proves the Anthropic event dialect is
// parsed: text deltas, tool call argument fragments and the stop reason.
func TestStreamAnthropicReadsEvents(t *testing.T) {
	up := newFakeAnthropicStream(t)
	up.chunks = []string{"he", "llo"}
	up.toolArgs = []string{`{"cmd":`, `"ls"}`}

	client := NewAnthropicChatClient(up.srv.URL, 5000)
	req := &ChatRequest{
		Model:    "claude-sonnet",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}
	var text strings.Builder
	var args strings.Builder
	var finish string
	var usage *Usage
	err := client.Stream(context.Background(), req, "", func(c Chunk) error {
		text.WriteString(c.Content)
		for _, tc := range c.ToolCalls {
			args.WriteString(tc.Arguments)
		}
		if c.FinishReason != "" {
			finish = c.FinishReason
		}
		if c.Usage != nil && c.Usage.CompletionTokens > 0 {
			usage = c.Usage
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if text.String() != "hello" {
		t.Fatalf("text = %q", text.String())
	}
	if args.String() != `{"cmd":"ls"}` {
		t.Fatalf("tool arguments = %q", args.String())
	}
	if finish != "tool_use" {
		t.Fatalf("finish reason = %q", finish)
	}
	if usage == nil || usage.CompletionTokens != 7 {
		t.Fatalf("usage = %+v", usage)
	}
}

// TestStreamAnthropicDeliversFirstChunkEarly proves the Anthropic path
// streams too, not just the OpenAI one.
func TestStreamAnthropicDeliversFirstChunkEarly(t *testing.T) {
	up := newFakeAnthropicStream(t)
	up.firstDelay = 300 * time.Millisecond
	up.chunks = []string{"one", "two", "three"}
	up.gap = 100 * time.Millisecond

	client := NewAnthropicChatClient(up.srv.URL, 5000)
	start := time.Now()
	var firstAt, total time.Duration
	err := client.Stream(context.Background(), &ChatRequest{
		Model:    "claude-sonnet",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, "", func(c Chunk) error {
		if c.Content != "" && firstAt == 0 {
			firstAt = time.Since(start)
		}
		total = time.Since(start)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if firstAt >= total {
		t.Fatalf("first chunk at %v, answer done at %v; the answer was buffered", firstAt, total)
	}
	if firstAt > 400*time.Millisecond {
		t.Fatalf("first chunk at %v, want it right after the upstream's delay", firstAt)
	}
}

// TestStreamAnthropicNonStreamingUpstream proves an upstream that ignores
// stream=true is reported as not streamable.
func TestStreamAnthropicNonStreamingUpstream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"msg_1","model":"claude-sonnet","content":[{"type":"text","text":"hi"}]}`))
	}))
	defer srv.Close()

	client := NewAnthropicChatClient(srv.URL, 5000)
	err := client.Stream(context.Background(), &ChatRequest{
		Model:    "claude-sonnet",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, "", func(Chunk) error { return nil })
	if err == nil {
		t.Fatalf("a plain body was accepted as a stream")
	}
	if !errors.Is(err, ErrNotStreamable) {
		t.Fatalf("err = %v, want ErrNotStreamable", err)
	}
}
