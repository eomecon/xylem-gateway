package httpapi

import (
	"net/http"
	"time"

	"github.com/eomecon/xylem-gateway/internal/core"
	"github.com/eomecon/xylem-gateway/internal/sse"
)

// WriteChatSSE turns a completed chat response into an OpenAI-compatible SSE
// stream. Upstream calls stay non-streaming; this exists because several clients
// (opencode, Codex-style UIs) only accept streamed answers.
func WriteChatSSE(w http.ResponseWriter, resp *core.ChatResponse) {
	stream, ok := sse.New(w)
	if !ok {
		writeJSON(w, 200, resp)
		return
	}

	id := resp.ID
	if id == "" {
		id = "chatcmpl-xylem"
	}
	created := time.Now().Unix()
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

	stream.Send(chunk(map[string]any{"role": "assistant", "content": ""}, nil))
	for _, ch := range resp.Choices {
		if ch.Message.Content != "" {
			stream.Send(chunk(map[string]any{"content": ch.Message.Content}, nil))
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
			stream.Send(chunk(map[string]any{"tool_calls": tcs}, nil))
		}
		finish := ch.FinishReason
		if finish == "" {
			finish = "stop"
		}
		stream.Send(chunk(map[string]any{}, finish))
	}
	stream.Done()
}
