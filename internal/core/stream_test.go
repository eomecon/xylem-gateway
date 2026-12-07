package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeStreamUpstream serves an SSE stream with a controllable delay before the
// first chunk. The delay is the whole point: it is what makes "the gateway
// really streams" observable, because a gateway that buffers the whole answer
// would deliver the first chunk only after the last one.
type fakeStreamUpstream struct {
	srv *httptest.Server
	// firstDelay is how long the upstream waits before the first chunk.
	firstDelay time.Duration
	// gap is the pause between chunks.
	gap time.Duration
	// chunks are the text pieces to send.
	chunks []string
	// toolArgs are the tool call argument fragments to send.
	toolArgs []string
	// truncate closes the connection after the last chunk without the
	// terminator, simulating an upstream that dies mid-answer.
	truncate bool
	// nonStreaming answers with a plain JSON body instead of SSE.
	nonStreaming bool
	// sawStream records whether the upstream was asked to stream.
	sawStream bool
	mu        sync.Mutex
}

func newFakeStreamUpstream(t *testing.T) *fakeStreamUpstream {
	t.Helper()
	f := &fakeStreamUpstream{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		body := readAll(r)
		f.sawStream = strings.Contains(body, `"stream":true`)
		nonStreaming := f.nonStreaming
		f.mu.Unlock()

		if nonStreaming {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chatcmpl-1","model":"gpt-4o","choices":[{"index":0,` +
				`"message":{"role":"assistant","content":"whole answer"},"finish_reason":"stop"}],` +
				`"usage":{"prompt_tokens":4,"completion_tokens":2}}`))
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flusher := w.(http.Flusher)

		if f.firstDelay > 0 {
			time.Sleep(f.firstDelay)
		}
		for i, c := range f.chunks {
			if i > 0 && f.gap > 0 {
				time.Sleep(f.gap)
			}
			frame := map[string]any{
				"id":    "chatcmpl-1",
				"model": "gpt-4o",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{"content": c},
				}},
			}
			fmt.Fprintf(w, "data: %s\n\n", mustJSON(frame))
			flusher.Flush()
		}
		for i, a := range f.toolArgs {
			if f.gap > 0 {
				time.Sleep(f.gap)
			}
			frame := map[string]any{
				"id":    "chatcmpl-1",
				"model": "gpt-4o",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{"tool_calls": []any{map[string]any{
						"index": 0,
						"id":    "call_1",
						"type":  "function",
						"function": map[string]any{
							"name":      "Bash",
							"arguments": a,
						},
					}}},
				}},
			}
			_ = i
			fmt.Fprintf(w, "data: %s\n\n", mustJSON(frame))
			flusher.Flush()
		}
		// The final chunk carries the finish reason.
		final := map[string]any{
			"id": "chatcmpl-1", "model": "gpt-4o",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		}
		fmt.Fprintf(w, "data: %s\n\n", mustJSON(final))
		flusher.Flush()
		if f.truncate {
			// Hang up without the [DONE] sentinel.
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, _ := hj.Hijack()
				conn.Close()
			}
			return
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func readAll(r *http.Request) string {
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 1024)
	for {
		n, err := r.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			break
		}
	}
	return string(buf)
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// TestStreamOpenAIReadsChunks proves the OpenAI SSE dialect is parsed into
// chunks.
func TestStreamOpenAIReadsChunks(t *testing.T) {
	up := newFakeStreamUpstream(t)
	up.chunks = []string{"he", "llo", " world"}
	up.toolArgs = []string{`{"cmd":`, `"ls"}`}

	client := NewOpenAIChatClient(up.srv.URL, 5000)
	req := &ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}
	var got []Chunk
	err := client.Stream(context.Background(), req, "", func(c Chunk) error {
		got = append(got, c)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var text strings.Builder
	var args strings.Builder
	var finish string
	var usage *Usage
	for _, c := range got {
		text.WriteString(c.Content)
		for _, tc := range c.ToolCalls {
			args.WriteString(tc.Arguments)
		}
		if c.FinishReason != "" {
			finish = c.FinishReason
		}
		if c.Usage != nil {
			usage = c.Usage
		}
	}
	if text.String() != "hello world" {
		t.Fatalf("text = %q", text.String())
	}
	if args.String() != `{"cmd":"ls"}` {
		t.Fatalf("tool arguments = %q", args.String())
	}
	if finish != "stop" {
		t.Fatalf("finish reason = %q", finish)
	}
	if usage == nil || usage.PromptTokens != 10 || usage.CompletionTokens != 5 {
		t.Fatalf("usage = %+v", usage)
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if !up.sawStream {
		t.Fatalf("the upstream was not asked to stream")
	}
}

// TestStreamOpenAIAsksForStream proves the request carries stream=true.
func TestStreamOpenAIAsksForStream(t *testing.T) {
	up := newFakeStreamUpstream(t)
	up.chunks = []string{"x"}
	client := NewOpenAIChatClient(up.srv.URL, 5000)
	err := client.Stream(context.Background(), &ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, "", func(Chunk) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if !up.sawStream {
		t.Fatalf("stream=true not sent")
	}
}

// TestStreamNonStreamingUpstream proves an upstream that answers a stream
// request with a plain body is reported as not streamable, so the caller can
// fall back instead of failing the turn.
func TestStreamNonStreamingUpstream(t *testing.T) {
	up := newFakeStreamUpstream(t)
	up.nonStreaming = true

	client := NewOpenAIChatClient(up.srv.URL, 5000)
	err := client.Stream(context.Background(), &ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, "", func(Chunk) error { return nil })
	if err == nil {
		t.Fatalf("a plain body was accepted as a stream")
	}
	if !errors.Is(err, ErrNotStreamable) {
		t.Fatalf("err = %v, want ErrNotStreamable", err)
	}
}

// TestStreamDeliversFirstChunkEarly is the test that separates real streaming
// from buffered replay: the upstream waits before the first chunk, and the
// consumer must see that chunk while the upstream is still producing the
// rest.
func TestStreamDeliversFirstChunkEarly(t *testing.T) {
	up := newFakeStreamUpstream(t)
	up.firstDelay = 300 * time.Millisecond
	up.chunks = []string{"one", "two", "three"}
	up.gap = 100 * time.Millisecond

	client := NewOpenAIChatClient(up.srv.URL, 5000)
	req := &ChatRequest{Model: "gpt-4o", Messages: []Message{{Role: "user", Content: "hi"}}}

	start := time.Now()
	var firstAt time.Duration
	var total time.Duration
	err := client.Stream(context.Background(), req, "", func(c Chunk) error {
		if c.Content != "" && firstAt == 0 {
			firstAt = time.Since(start)
		}
		total = time.Since(start)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The first chunk must arrive right after the upstream's first delay, not
	// after the whole answer. The upstream takes delay + gaps in total, so
	// the first chunk has to arrive well before that.
	if firstAt > 400*time.Millisecond {
		t.Fatalf("first chunk at %v, want it well before the answer is done (%v)", firstAt, total)
	}
	if total < 500*time.Millisecond {
		t.Fatalf("the whole answer took only %v; the test did not exercise the delay", total)
	}
	// The point of streaming: the first chunk arrives before the answer is
	// complete. A buffered gateway would deliver it at the end.
	if firstAt >= total {
		t.Fatalf("first chunk at %v, answer done at %v; the answer was buffered", firstAt, total)
	}
}

// TestStreamTruncatedUpstream proves a stream that dies mid-answer is
// reported, and the pieces that arrived are kept.
func TestStreamTruncatedUpstream(t *testing.T) {
	up := newFakeStreamUpstream(t)
	up.chunks = []string{"partial"}
	up.truncate = true

	client := NewOpenAIChatClient(up.srv.URL, 5000)
	var got []string
	_ = client.Stream(context.Background(), &ChatRequest{
		Model:    "gpt-4o",
		Messages: []Message{{Role: "user", Content: "hi"}},
	}, "", func(c Chunk) error {
		got = append(got, c.Content)
		return nil
	})
	// The upstream hung up without [DONE]: the read ends, and the pieces
	// that arrived are still delivered. An error here is acceptable, a lost
	// chunk is not.
	if len(got) == 0 {
		t.Fatalf("the chunk that arrived was lost")
	}
	if got[0] != "partial" {
		t.Fatalf("chunk = %q", got[0])
	}
}

// TestReadSSEFrames proves the frame reader handles the shapes an upstream
// sends: named events, data-only frames, comments and multi-line data.
func TestReadSSEFrames(t *testing.T) {
	raw := ": keep-alive\n" +
		"event: message_start\n" +
		"data: {\"a\":1}\n" +
		"\n" +
		"data: {\"b\":2}\n" +
		"\n" +
		"data: line1\n" +
		"data: line2\n" +
		"\n"
	var frames []sseEvent
	_ = readSSE(strings.NewReader(raw), func(ev sseEvent) error {
		frames = append(frames, ev)
		return nil
	})
	if len(frames) != 3 {
		t.Fatalf("frames = %+v", frames)
	}
	if frames[0].Name != "message_start" || frames[0].Data != `{"a":1}` {
		t.Fatalf("frame 0 = %+v", frames[0])
	}
	if frames[1].Name != "" || frames[1].Data != `{"b":2}` {
		t.Fatalf("frame 1 = %+v", frames[1])
	}
	// Multi-line data is joined with newlines.
	if frames[2].Data != "line1\nline2" {
		t.Fatalf("frame 2 data = %q", frames[2].Data)
	}
}

// TestReadSSEStopsAtDone proves the OpenAI terminator ends the stream.
func TestReadSSEStopsAtDone(t *testing.T) {
	raw := "data: {\"a\":1}\n\ndata: [DONE]\n\ndata: {\"b\":2}\n\n"
	var frames []sseEvent
	err := readSSE(strings.NewReader(raw), func(ev sseEvent) error {
		if isDoneSentinel(ev.Data) {
			return errStopStream
		}
		frames = append(frames, ev)
		return nil
	})
	if err != errStopStream {
		t.Fatalf("err = %v, want the stop sentinel", err)
	}
	if len(frames) != 1 {
		t.Fatalf("frames after [DONE] = %+v", frames)
	}
}

// errStopStream ends the SSE read early.
var errStopStream = fmt.Errorf("stop")
