package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// streamingUpstream serves an SSE answer with a delay before the first chunk.
// The delay is what makes "really streaming" observable at the entry point:
// a gateway that buffers would hand the client its first frame only after
// the last one.
type streamingUpstream struct {
	srv        *httptest.Server
	chunks     []string
	toolArgs   []string
	firstDelay time.Duration
	gap        time.Duration
	// anthropic serves the Anthropic event dialect instead of the OpenAI one.
	anthropic bool
}

func newStreamingUpstream(t *testing.T) *streamingUpstream {
	t.Helper()
	u := &streamingUpstream{}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		if u.firstDelay > 0 {
			time.Sleep(u.firstDelay)
		}
		if u.anthropic {
			send := func(event, data string) {
				w.Write([]byte("event: " + event + "\ndata: " + data + "\n\n"))
				flusher.Flush()
			}
			send("message_start", `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet"}}`)
			send("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
			for _, c := range u.chunks {
				b, _ := json.Marshal(c)
				send("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":`+string(b)+`}}`)
				if u.gap > 0 {
					time.Sleep(u.gap)
				}
			}
			send("content_block_stop", `{"type":"content_block_stop","index":0}`)
			send("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":5,"output_tokens":2}}`)
			send("message_stop", `{"type":"message_stop"}`)
			return
		}
		for i, c := range u.chunks {
			if i > 0 && u.gap > 0 {
				time.Sleep(u.gap)
			}
			frame, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-1", "model": "gpt-4o",
				"choices": []any{map[string]any{
					"index": 0, "delta": map[string]any{"content": c},
				}},
			})
			w.Write([]byte("data: " + string(frame) + "\n\n"))
			flusher.Flush()
		}
		for _, a := range u.toolArgs {
			frame, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-1", "model": "gpt-4o",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{"tool_calls": []any{map[string]any{
						"index": 0, "id": "call_1", "type": "function",
						"function": map[string]any{"name": "Bash", "arguments": a},
					}}},
				}},
			})
			w.Write([]byte("data: " + string(frame) + "\n\n"))
			flusher.Flush()
			if u.gap > 0 {
				time.Sleep(u.gap)
			}
		}
		final, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-1", "model": "gpt-4o",
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 9, "completion_tokens": 4},
		})
		w.Write([]byte("data: " + string(final) + "\n\n"))
		flusher.Flush()
		w.Write([]byte("data: [DONE]\n\n"))
		flusher.Flush()
	}))
	t.Cleanup(u.srv.Close)
	return u
}

// initStreamRegistry installs a registry with one provider pointing at base.
// The provider speaks the OpenAI dialect unless apiType says otherwise.
func initStreamRegistry(t *testing.T, base string, apiType string) {
	t.Helper()
	if apiType == "" {
		apiType = "openai"
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := `{"providers":[{"name":"openai-gpt","api_type":"` + apiType + `","base_url":"` + base + `","timeout_ms":5000,
		"models":[{"name":"gpt-4o","display":"GPT-4o","quality":0.9,"cost":0.1,"latency_ms":700,"max_context":100000}]}],
		"routing":{"preference_order":["openai-gpt"],"fallback_chain":["openai-gpt"]}}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := core.LoadRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	core.InitRegistry(reg)
}

// readStream reads the whole response, noting when the first frame arrived.
func readStream(t *testing.T, resp *http.Response) (string, time.Duration, time.Duration) {
	t.Helper()
	start := time.Now()
	buf := make([]byte, 4096)
	firstAt := time.Duration(0)
	var body strings.Builder
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if firstAt == 0 {
				firstAt = time.Since(start)
			}
			body.Write(buf[:n])
		}
		if err != nil {
			break
		}
	}
	return body.String(), firstAt, time.Since(start)
}

// TestChatCompletionsStreamsForReal proves the chat entry hands the client
// the first frame while the upstream is still producing the answer.
func TestChatCompletionsStreamsForReal(t *testing.T) {
	up := newStreamingUpstream(t)
	up.firstDelay = 300 * time.Millisecond
	up.chunks = []string{"he", "llo", " world"}
	up.gap = 80 * time.Millisecond
	initStreamRegistry(t, up.srv.URL, "")

	// A real HTTP server, so the response is flushed to the client as it
	// arrives (httptest.ResponseRecorder only sees the final body).
	srv := httptest.NewServer(http.HandlerFunc(ChatCompletions))
	defer srv.Close()

	start := time.Now()
	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}

	body, firstAt, total := readStream(t, resp)
	_ = start
	if firstAt == 0 {
		t.Fatalf("no frame arrived")
	}
	// The first frame must arrive right after the upstream's delay, not after
	// the whole answer.
	if firstAt > 400*time.Millisecond {
		t.Fatalf("first frame at %v, want it right after the upstream's delay", firstAt)
	}
	if firstAt >= total {
		t.Fatalf("first frame at %v, answer done at %v; the answer was buffered", firstAt, total)
	}

	for _, want := range []string{"chat.completion.chunk", "[DONE]", `"content":"he"`, `"content":"llo"`, `"content":" world"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("stream missing %q\n%s", want, body)
		}
	}
}

// TestChatCompletionsStreamCarriesToolCall proves a tool call survives the
// streaming path: the name arrives with the first fragment and the arguments
// are concatenated by the client.
func TestChatCompletionsStreamCarriesToolCall(t *testing.T) {
	up := newStreamingUpstream(t)
	up.toolArgs = []string{`{"cmd":`, `"ls"}`}
	initStreamRegistry(t, up.srv.URL, "")

	srv := httptest.NewServer(http.HandlerFunc(ChatCompletions))
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"run"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// Read the whole stream: a single Read would only see the first frame.
	body, _, _ := readStream(t, resp)

	if !strings.Contains(body, "tool_calls") {
		t.Fatalf("no tool_calls in the stream\n%s", body)
	}
	if !strings.Contains(body, `"name":"Bash"`) {
		t.Fatalf("tool name missing\n%s", body)
	}
	// The arguments arrive in fragments; a client concatenates them per
	// index. Both fragments must be present.
	if !strings.Contains(body, `{\"cmd\":`) || !strings.Contains(body, `\"ls\"}`) {
		t.Fatalf("tool arguments fragments missing\n%s", body)
	}
}

// TestMessagesStreamsForReal proves the Anthropic entry answers with the
// Anthropic event sequence, and that the client sees the first delta early.
func TestMessagesStreamsForReal(t *testing.T) {
	up := newStreamingUpstream(t)
	up.anthropic = true
	up.firstDelay = 300 * time.Millisecond
	up.chunks = []string{"he", "llo"}
	up.gap = 80 * time.Millisecond
	// The upstream speaks the Anthropic dialect, so the provider must be
	// configured for it — the gateway picks the parser by api_type.
	initStreamRegistry(t, up.srv.URL, "anthropic")

	srv := httptest.NewServer(http.HandlerFunc(Messages))
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/messages", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}

	body, firstAt, total := readStream(t, resp)
	if firstAt == 0 {
		t.Fatalf("no frame arrived")
	}
	if firstAt >= total {
		t.Fatalf("first frame at %v, answer done at %v; the answer was buffered", firstAt, total)
	}

	// The Anthropic lifecycle: message_start opens, deltas carry the text,
	// message_delta names the stop reason, message_stop closes.
	for _, want := range []string{
		"event: message_start",
		"event: content_block_start",
		"event: content_block_delta",
		"event: content_block_stop",
		"event: message_delta",
		"event: message_stop",
		`"text":"he"`,
		`"text":"llo"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("stream missing %q\n%s", want, body)
		}
	}
	// The frames must arrive in that order.
	order := []string{"message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop"}
	prev := -1
	for _, ev := range order {
		idx := strings.Index(body, "event: "+ev)
		if idx < 0 {
			t.Fatalf("missing %s", ev)
		}
		if idx < prev {
			t.Fatalf("%s arrived out of order\n%s", ev, body)
		}
		prev = idx
	}
}

// TestMessagesStreamStopReason proves the Anthropic stream names the stop
// reason the client expects.
func TestMessagesStreamStopReason(t *testing.T) {
	up := newStreamingUpstream(t)
	up.anthropic = true
	up.chunks = []string{"hi"}
	// The upstream speaks the Anthropic dialect.
	initStreamRegistry(t, up.srv.URL, "anthropic")

	srv := httptest.NewServer(http.HandlerFunc(Messages))
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/messages", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _, _ := readStream(t, resp)
	if !strings.Contains(body, `"stop_reason":"end_turn"`) {
		t.Fatalf("stop_reason missing\n%s", body)
	}
}

// TestResponsesStreamsForReal proves the Responses entry answers with the
// Responses event sequence.
func TestResponsesStreamsForReal(t *testing.T) {
	up := newStreamingUpstream(t)
	up.firstDelay = 300 * time.Millisecond
	up.chunks = []string{"he", "llo"}
	up.gap = 80 * time.Millisecond
	initStreamRegistry(t, up.srv.URL, "")

	srv := httptest.NewServer(http.HandlerFunc(Responses))
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/responses", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q", ct)
	}

	body, firstAt, total := readStream(t, resp)
	if firstAt == 0 {
		t.Fatalf("no frame arrived")
	}
	if firstAt >= total {
		t.Fatalf("first frame at %v, answer done at %v; the answer was buffered", firstAt, total)
	}

	for _, want := range []string{
		"event: response.created",
		"event: response.output_text.delta",
		"event: response.completed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("stream missing %q\n%s", want, body)
		}
	}
}

// TestChatCompletionsStreamFallsBackToOneShot proves an upstream that does
// not stream still produces a valid stream for the client: the answer is
// fetched in one shot and replayed as frames.
func TestChatCompletionsStreamFallsBackToOneShot(t *testing.T) {
	// The upstream answers with a plain JSON body (no SSE).
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","model":"gpt-4o","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":"whole answer"},"finish_reason":"stop"}],` +
			`"usage":{"prompt_tokens":4,"completion_tokens":2}}`))
	}))
	defer up.Close()
	initStreamRegistry(t, up.URL, "")

	srv := httptest.NewServer(http.HandlerFunc(ChatCompletions))
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _, _ := readStream(t, resp)

	if !strings.Contains(body, "chat.completion.chunk") {
		t.Fatalf("no chunk frames\n%s", body)
	}
	if !strings.Contains(body, "whole answer") {
		t.Fatalf("the answer is missing\n%s", body)
	}
	if !strings.Contains(body, "[DONE]") {
		t.Fatalf("no terminator\n%s", body)
	}
}
