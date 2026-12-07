package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// WriteChatSSE turns a completed chat response into an OpenAI-compatible SSE
// stream. Upstream calls stay non-streaming; this exists because several clients
// (opencode, Codex-style UIs) only accept streamed answers.
func WriteChatSSE(w http.ResponseWriter, resp *core.ChatResponse) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, 200, resp)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	w.WriteHeader(200)

	id := resp.ID
	if id == "" {
		id = "chatcmpl-xylem"
	}
	created := time.Now().Unix()
	send := func(payload map[string]any) {
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   resp.Model,
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			}},
		}
	}

	send(chunk(map[string]any{"role": "assistant", "content": ""}, nil))
	for _, ch := range resp.Choices {
		if ch.Message.Content != "" {
			send(chunk(map[string]any{"content": ch.Message.Content}, nil))
		}
		if len(ch.Message.ToolCalls) > 0 {
			tcs := make([]any, 0, len(ch.Message.ToolCalls))
			for i, tc := range ch.Message.ToolCalls {
				tcs = append(tcs, map[string]any{
					"index": i,
					"id":    tc.ID,
					"type":  "function",
					"function": map[string]any{
						"name":      tc.Function.Name,
						"arguments": tc.Function.Arguments,
					},
				})
			}
			send(chunk(map[string]any{"tool_calls": tcs}, nil))
		}
		finish := ch.FinishReason
		if finish == "" {
			finish = "stop"
		}
		send(chunk(map[string]any{}, finish))
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	flusher.Flush()
}
