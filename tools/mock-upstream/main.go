// Command mock-upstream is a fake OpenAI/Anthropic upstream for the
// containerised end-to-end tests.
//
// It exists so the tests can assert on the gateway's behaviour instead of on
// a third party's. A real upstream makes the result depend on that service's
// current state (rate limits, model availability, non-deterministic output)
// and costs real quota; a mock makes every assertion exact and lets the test
// *deliberately* produce the awkward cases — a slow first token, a stream
// that dies halfway, tool call arguments split across frames.
//
// Behaviour is driven entirely by environment variables, so the same binary
// serves every scenario:
//
//	MOCK_MODE           openai (default) | anthropic
//	MOCK_TEXT           the answer text (default "ok")
//	MOCK_CHUNKS         how many pieces to split the text into (default 1)
//	MOCK_FIRST_DELAY_MS delay before the first chunk (default 0)
//	MOCK_GAP_MS         delay between chunks (default 0)
//	MOCK_TOOL_ARGS      JSON fragments of a tool call's arguments, comma
//	                    separated; when set the upstream answers with a tool
//	                    call instead of text
//	MOCK_FINISH_REASON  finish reason to report (default "stop")
//	MOCK_TRUNCATE_AFTER close the connection after N chunks, without the
//	                    terminator (simulates an upstream that dies)
//	MOCK_STATUS         HTTP status to answer with (default 200); a non-200
//	                    answers with an OpenAI-shaped error body
//	MOCK_ADDR           listen address (default :18099)
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// config is the mock's behaviour, read from the environment.
type config struct {
	mode          string
	text          string
	chunks        int
	firstDelay    time.Duration
	gap           time.Duration
	toolArgs      []string
	finishReason  string
	truncateAfter int
	status        int
	addr          string
}

func envInt(name string, def int) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		log.Fatalf("%s: %q is not a number", name, v)
	}
	return n
}

func loadConfig() config {
	c := config{
		mode:          envOr("MOCK_MODE", "openai"),
		text:          envOr("MOCK_TEXT", "ok"),
		chunks:        envInt("MOCK_CHUNKS", 1),
		firstDelay:    time.Duration(envInt("MOCK_FIRST_DELAY_MS", 0)) * time.Millisecond,
		gap:           time.Duration(envInt("MOCK_GAP_MS", 0)) * time.Millisecond,
		finishReason:  envOr("MOCK_FINISH_REASON", "stop"),
		truncateAfter: envInt("MOCK_TRUNCATE_AFTER", 0),
		status:        envInt("MOCK_STATUS", 200),
		addr:          envOr("MOCK_ADDR", ":18099"),
	}
	if c.chunks < 1 {
		c.chunks = 1
	}
	if raw := strings.TrimSpace(os.Getenv("MOCK_TOOL_ARGS")); raw != "" {
		// The fragments are separated by commas: a comma inside JSON would
		// have to be escaped, which is awkward to write in a shell. The
		// separator that cannot appear in JSON is a newline, so both are
		// accepted.
		for _, part := range strings.Split(strings.ReplaceAll(raw, "\n", ","), ",") {
			if p := strings.TrimSpace(part); p != "" {
				c.toolArgs = append(c.toolArgs, p)
			}
		}
	}
	return c
}

func envOr(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// splitText cuts the text into n pieces, never losing a character.
func splitText(s string, n int) []string {
	if n <= 1 || s == "" {
		return []string{s}
	}
	runes := []rune(s)
	if len(runes) <= n {
		return []string{s}
	}
	size := (len(runes) + n - 1) / n
	var out []string
	for i := 0; i < len(runes); i += size {
		end := i + size
		if end > len(runes) {
			end = len(runes)
		}
		out = append(out, string(runes[i:end]))
	}
	return out
}

// wantsStream reports whether the request asked for a stream. The gateway
// sends stream=true only when the client wants SSE, so the mock has to
// answer in the matching shape: a plain body otherwise, an event stream when
// asked.
func wantsStream(r *http.Request) bool {
	var body struct {
		Stream bool `json:"stream"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return false
	}
	return body.Stream
}

// serveOneShot answers with a plain JSON body, the shape the non-streaming
// path expects.
func serveOneShot(w http.ResponseWriter, c config) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(mustJSON(map[string]any{
		"id": "chatcmpl-mock", "model": "mock-model",
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": c.text},
			"finish_reason": c.finishReason,
		}},
		"usage": map[string]any{"prompt_tokens": 4, "completion_tokens": 2},
	})))
}

// writeSSE writes one SSE frame and flushes it, so the client sees it now.
func writeSSE(w http.ResponseWriter, flusher http.Flusher, event, data string) {
	if event != "" {
		fmt.Fprintf(w, "event: %s\n", event)
	}
	fmt.Fprintf(w, "data: %s\n\n", data)
	flusher.Flush()
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// hijack closes the connection without a terminator, simulating an upstream
// that dies mid-answer.
func hijack(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		conn, _, err := hj.Hijack()
		if err == nil {
			conn.Close()
		}
	}
}

func main() {
	c := loadConfig()
	mux := http.NewServeMux()

	mux.HandleFunc("/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if c.status != http.StatusOK {
			writeError(w, c.status)
			return
		}
		if wantsStream(r) {
			if c.mode == "anthropic" {
				serveAnthropic(w, c)
				return
			}
			serveOpenAI(w, c)
			return
		}
		serveOneShot(w, c)
	})

	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		if c.status != http.StatusOK {
			writeError(w, c.status)
			return
		}
		if wantsStream(r) {
			if c.mode == "anthropic" {
				serveAnthropic(w, c)
				return
			}
			serveOpenAI(w, c)
			return
		}
		serveOneShot(w, c)
	})

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	log.Printf("mock-upstream listening on %s (mode=%s chunks=%d first_delay=%s gap=%s tool_args=%d truncate_after=%d)",
		c.addr, c.mode, c.chunks, c.firstDelay, c.gap, len(c.toolArgs), c.truncateAfter)
	srv := &http.Server{Addr: c.addr, Handler: mux}
	log.Fatal(srv.ListenAndServe())
}

func writeError(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(mustJSON(map[string]any{
		"error": map[string]any{
			"message": "mock upstream failure",
			"type":    "mock_error",
			"code":    status,
		},
	})))
}

// serveOpenAI answers in the OpenAI chat-completion dialect.
func serveOpenAI(w http.ResponseWriter, c config) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher := w.(http.Flusher)

	if c.firstDelay > 0 {
		time.Sleep(c.firstDelay)
	}

	pieces := splitText(c.text, c.chunks)
	sent := 0
	for i, piece := range pieces {
		if i > 0 && c.gap > 0 {
			time.Sleep(c.gap)
		}
		frame := map[string]any{
			"id": "chatcmpl-mock", "model": "mock-model",
			"choices": []any{map[string]any{
				"index": 0,
				"delta": map[string]any{"content": piece},
			}},
		}
		writeSSE(w, flusher, "", mustJSON(frame))
		sent++
		if c.truncateAfter > 0 && sent >= c.truncateAfter {
			hijack(w)
			return
		}
	}

	if len(c.toolArgs) > 0 {
		for _, arg := range c.toolArgs {
			if c.gap > 0 {
				time.Sleep(c.gap)
			}
			frame := map[string]any{
				"id": "chatcmpl-mock", "model": "mock-model",
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{"tool_calls": []any{map[string]any{
						"index":    0,
						"id":       "call_mock_1",
						"type":     "function",
						"function": map[string]any{"name": "Bash", "arguments": arg},
					}}},
				}},
			}
			writeSSE(w, flusher, "", mustJSON(frame))
			sent++
			if c.truncateAfter > 0 && sent >= c.truncateAfter {
				hijack(w)
				return
			}
		}
	}

	final := map[string]any{
		"id": "chatcmpl-mock", "model": "mock-model",
		"choices": []any{map[string]any{
			"index": 0, "delta": map[string]any{}, "finish_reason": c.finishReason,
		}},
		"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
	}
	writeSSE(w, flusher, "", mustJSON(final))
	writeSSE(w, flusher, "", "[DONE]")
}

// serveAnthropic answers in the Anthropic Messages event dialect.
func serveAnthropic(w http.ResponseWriter, c config) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher := w.(http.Flusher)

	if c.firstDelay > 0 {
		time.Sleep(c.firstDelay)
	}

	writeSSE(w, flusher, "message_start", `{"type":"message_start","message":{"id":"msg_mock_1","model":"mock-model","usage":{"input_tokens":12}}}`)
	writeSSE(w, flusher, "content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)

	pieces := splitText(c.text, c.chunks)
	sent := 0
	for i, piece := range pieces {
		if i > 0 && c.gap > 0 {
			time.Sleep(c.gap)
		}
		writeSSE(w, flusher, "content_block_delta", mustJSON(map[string]any{
			"type":  "content_block_delta",
			"index": 0,
			"delta": map[string]any{"type": "text_delta", "text": piece},
		}))
		sent++
		if c.truncateAfter > 0 && sent >= c.truncateAfter {
			hijack(w)
			return
		}
	}
	writeSSE(w, flusher, "content_block_stop", `{"type":"content_block_stop","index":0}`)

	if len(c.toolArgs) > 0 {
		writeSSE(w, flusher, "content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_mock_1","name":"Bash"}}`)
		for _, arg := range c.toolArgs {
			writeSSE(w, flusher, "content_block_delta", mustJSON(map[string]any{
				"type":  "content_block_delta",
				"index": 1,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": arg},
			}))
			sent++
			if c.truncateAfter > 0 && sent >= c.truncateAfter {
				hijack(w)
				return
			}
		}
		writeSSE(w, flusher, "content_block_stop", `{"type":"content_block_stop","index":1}`)
	}

	writeSSE(w, flusher, "message_delta", mustJSON(map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": c.finishReason},
		"usage": map[string]any{"input_tokens": 12, "output_tokens": 7},
	}))
	writeSSE(w, flusher, "message_stop", `{"type":"message_stop"}`)
}
