package protocol

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/eomecon/xylem/internal/core"
	"github.com/eomecon/xylem/internal/sse"
)

// The three streaming dialects.
//
// A streamed answer crosses two dialects: the upstream speaks its own, the
// client speaks another. The upstream side is parsed into core.Chunk (see
// internal/core/stream.go); this file is the client side — three frame
// formats, each with its own lifecycle rules.

// ChatStream writes an OpenAI chat-completion stream.
//
// The OpenAI shape is the simplest of the three: every frame is a
// chat.completion.chunk with a delta, and the stream ends with a
// data: [DONE] sentinel. There is no preamble beyond the role frame.
type ChatStream struct {
	w       *sse.Writer
	id      string
	model   string
	created int64
	started bool
	stopped bool
}

// NewChatStream starts an OpenAI chat stream and writes the role frame.
func NewChatStream(w http.ResponseWriter, model string) (*ChatStream, bool) {
	sw, ok := sse.New(w)
	if !ok {
		return nil, false
	}
	cs := &ChatStream{w: sw, model: model, created: time.Now().Unix()}
	cs.start()
	return cs, true
}

func (s *ChatStream) chunk(delta map[string]any, finish any) map[string]any {
	return map[string]any{
		"id":      s.id,
		"object":  "chat.completion.chunk",
		"created": s.created,
		"model":   s.model,
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         delta,
			"finish_reason": finish,
		}},
	}
}

func (s *ChatStream) start() {
	if s.started {
		return
	}
	s.started = true
	s.w.Send(s.chunk(map[string]any{"role": "assistant", "content": ""}, nil))
}

// Write sends one chunk. The first chunk carries the answer's id and model.
func (s *ChatStream) Write(c core.Chunk) error {
	if c.ID != "" && s.id == "" {
		s.id = c.ID
	}
	if s.id == "" {
		s.id = "chatcmpl-xylem"
	}
	if c.Model != "" && s.model == "" {
		s.model = c.Model
	}
	s.start()
	if c.Content != "" {
		s.w.Send(s.chunk(map[string]any{"content": c.Content}, nil))
	}
	if c.Reasoning != "" {
		s.w.Send(s.chunk(map[string]any{"reasoning_content": c.Reasoning}, nil))
	}
	for _, tc := range c.ToolCalls {
		// The name and id arrive with the first fragment; the later fragments
		// carry only the arguments, which the client concatenates per index.
		fn := map[string]any{"arguments": tc.Arguments}
		if tc.Name != "" {
			fn["name"] = tc.Name
		}
		delta := map[string]any{
			"index":    tc.Index,
			"type":     "function",
			"function": fn,
		}
		if tc.ID != "" {
			delta["id"] = tc.ID
		}
		if tc.Type != "" {
			delta["type"] = tc.Type
		}
		s.w.Send(s.chunk(map[string]any{"tool_calls": []any{delta}}, nil))
	}
	return nil
}

// Finish writes the final chunk with the finish reason and the terminator.
func (s *ChatStream) Finish(finish string) {
	// A stream closes exactly once: a second Finish must not emit another
	// finish chunk and [DONE], which a client renders as a duplicated answer.
	if s.stopped {
		return
	}
	s.start()
	if finish == "" {
		finish = "stop"
	}
	s.w.Send(s.chunk(map[string]any{}, finish))
	s.w.Done()
	s.stopped = true
}

// AnthropicStream writes an Anthropic Messages stream.
//
// The Anthropic shape has a strict lifecycle: message_start opens the
// message, every content block is opened with content_block_start and closed
// with content_block_stop, message_delta carries the stop reason and the
// usage, and message_stop closes the message. A client that sees a delta
// without the matching start rejects the whole stream, so the order here is
// part of the contract.
type AnthropicStream struct {
	w         *sse.Writer
	id        string
	model     string
	started   bool
	textOpen  bool
	toolOpen  map[int]bool
	blockOpen bool
	stopped   bool
}

// NewAnthropicStream starts an Anthropic Messages stream.
func NewAnthropicStream(w http.ResponseWriter, model string) (*AnthropicStream, bool) {
	sw, ok := sse.New(w)
	if !ok {
		return nil, false
	}
	return &AnthropicStream{w: sw, model: model, toolOpen: map[int]bool{}}, true
}

// start opens the message.
func (s *AnthropicStream) start(id, model string) {
	if s.started {
		return
	}
	s.started = true
	if id != "" {
		s.id = id
	}
	if model != "" && s.model == "" {
		s.model = model
	}
	if s.id == "" {
		s.id = "msg_xylem"
	}
	s.w.SendEvent("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            s.id,
			"type":          "message",
			"role":          "assistant",
			"model":         s.model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         map[string]any{"input_tokens": 0, "output_tokens": 0},
		},
	})
}

// Write sends one chunk.
func (s *AnthropicStream) Write(c core.Chunk) error {
	s.start(c.ID, c.Model)

	if c.Content != "" {
		if !s.textOpen {
			s.textOpen = true
			s.blockOpen = true
			s.w.SendEvent("content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         0,
				"content_block": map[string]any{"type": "text", "text": ""},
			})
		}
		s.w.SendEvent("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": 0,
			"delta": map[string]any{"type": "text_delta", "text": c.Content},
		})
	}

	for _, tc := range c.ToolCalls {
		if !s.toolOpen[tc.Index] {
			s.toolOpen[tc.Index] = true
			// A tool_use block is a separate content block; its index is the
			// upstream's index, offset past the text block.
			idx := tc.Index + 1
			s.w.SendEvent("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": idx,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": map[string]any{},
				},
			})
		}
		if tc.Arguments != "" {
			s.w.SendEvent("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": tc.Index + 1,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": tc.Arguments},
			})
		}
	}
	return nil
}

// Finish closes the open blocks, sends the stop reason and closes the
// message.
func (s *AnthropicStream) Finish(finish string, usage *core.Usage) {
	// A stream closes exactly once: repeating content_block_stop /
	// message_delta / message_stop makes a client render the answer twice.
	if s.stopped {
		return
	}
	s.start("", "")
	if s.textOpen {
		s.textOpen = false
		s.w.SendEvent("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
	}
	for idx := range s.toolOpen {
		s.w.SendEvent("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx + 1})
		s.toolOpen[idx] = false
	}
	if finish == "" {
		finish = "end_turn"
	}
	u := map[string]any{
		"input_tokens":                0,
		"output_tokens":               0,
		"cache_read_input_tokens":     0,
		"cache_creation_input_tokens": 0,
	}
	if usage != nil {
		// Same split as the one-shot response (see ToAnthropicResponse): Anthropic's
		// input_tokens excludes the cache, so a hit is reported in its own field. A
		// client that adds the two must not count the prefix twice.
		u["input_tokens"] = nonNegative(usage.PromptTokens - usage.CachedTokens)
		u["output_tokens"] = usage.CompletionTokens
		u["cache_read_input_tokens"] = usage.CachedTokens
		u["cache_creation_input_tokens"] = usage.CacheWriteTokens
	}
	s.w.SendEvent("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": finish, "stop_sequence": nil},
		"usage": u,
	})
	s.w.SendEvent("message_stop", map[string]any{"type": "message_stop"})
	s.stopped = true
}

// ResponsesStream writes an OpenAI Responses stream.
//
// The Responses shape is event-named: response.created opens it,
// response.output_item.added / response.content_part.added /
// response.output_text.delta carry the text, and response.completed closes it.
type ResponsesStream struct {
	w        *sse.Writer
	id       string
	model    string
	seq      int
	started  bool
	textOpen bool
	textBuf  strings.Builder
	toolOpen map[int]bool
	toolCall map[int]*toolCallState
	stopped  bool
}

type toolCallState struct {
	ID   string
	Name string
	Args strings.Builder
}

// NewResponsesStream starts a Responses stream.
func NewResponsesStream(w http.ResponseWriter, model string) (*ResponsesStream, bool) {
	sw, ok := sse.New(w)
	if !ok {
		return nil, false
	}
	return &ResponsesStream{w: sw, model: model, toolOpen: map[int]bool{}, toolCall: map[int]*toolCallState{}}, true
}

func (s *ResponsesStream) send(event string, payload map[string]any) {
	payload["type"] = event
	payload["sequence_number"] = s.seq
	s.seq++
	s.w.SendEvent(event, payload)
}

// responseObject builds the response envelope the events carry.
func (s *ResponsesStream) responseObject(status string, output []any) map[string]any {
	id := s.id
	if id == "" {
		id = "resp_xylem"
	}
	return map[string]any{
		"id":         id,
		"object":     "response",
		"created_at": time.Now().Unix(),
		"status":     status,
		"model":      s.model,
		"output":     output,
	}
}

// Write sends one chunk.
func (s *ResponsesStream) Write(c core.Chunk) error {
	if c.ID != "" && s.id == "" {
		s.id = c.ID
	}
	if c.Model != "" && s.model == "" {
		s.model = c.Model
	}
	if !s.started {
		s.started = true
		s.send("response.created", map[string]any{"response": s.responseObject("in_progress", []any{})})
		s.send("response.in_progress", map[string]any{"response": s.responseObject("in_progress", []any{})})
	}

	if c.Content != "" {
		if !s.textOpen {
			s.textOpen = true
			item := map[string]any{
				"type":   "message",
				"id":     "msg_" + s.id,
				"status": "in_progress",
				"role":   "assistant",
				"content": []any{
					map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
				},
			}
			s.send("response.output_item.added", map[string]any{"output_index": 0, "item": item})
			s.send("response.content_part.added", map[string]any{
				"item_id": item["id"], "output_index": 0, "content_index": 0,
				"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
			})
		}
		s.send("response.output_text.delta", map[string]any{
			"item_id": "msg_" + s.id, "output_index": 0, "content_index": 0, "delta": c.Content,
		})
		s.textBuf.WriteString(c.Content)
	}

	for _, tc := range c.ToolCalls {
		st := s.toolCall[tc.Index]
		if st == nil {
			st = &toolCallState{}
			s.toolCall[tc.Index] = st
		}
		if tc.ID != "" && st.ID == "" {
			st.ID = tc.ID
		}
		if tc.Name != "" && st.Name == "" {
			st.Name = tc.Name
		}
		if !s.toolOpen[tc.Index] {
			s.toolOpen[tc.Index] = true
			s.send("response.output_item.added", map[string]any{
				"output_index": tc.Index + 1,
				"item": map[string]any{
					"type":      "function_call",
					"id":        "fc_" + s.id,
					"call_id":   tc.ID,
					"name":      tc.Name,
					"arguments": "",
					"status":    "in_progress",
				},
			})
		}
		if tc.Arguments != "" {
			s.send("response.function_call_arguments.delta", map[string]any{
				"item_id": "fc_" + s.id, "output_index": tc.Index + 1, "delta": tc.Arguments,
			})
			st.Args.WriteString(tc.Arguments)
		}
	}
	return nil
}

// Finish closes the answer and the response.
func (s *ResponsesStream) Finish(finish string, usage *core.Usage) {
	// A stream closes exactly once: a second response.completed (with the
	// full output again) is read by Codex as a second answer.
	if s.stopped {
		return
	}
	if !s.started {
		s.started = true
		s.send("response.created", map[string]any{"response": s.responseObject("in_progress", []any{})})
	}
	finalText := s.textBuf.String()
	output := []any{}
	if s.textOpen {
		s.textOpen = false
		s.send("response.output_text.done", map[string]any{
			"item_id": "msg_" + s.id, "output_index": 0, "content_index": 0, "text": finalText,
		})
		s.send("response.content_part.done", map[string]any{
			"item_id": "msg_" + s.id, "output_index": 0, "content_index": 0,
			"part": map[string]any{"type": "output_text", "text": finalText, "annotations": []any{}},
		})
		item := map[string]any{
			"type": "message", "id": "msg_" + s.id, "status": "completed", "role": "assistant",
			"content": []any{map[string]any{"type": "output_text", "text": finalText, "annotations": []any{}}},
		}
		s.send("response.output_item.done", map[string]any{
			"output_index": 0,
			"item":         item,
		})
		output = append(output, item)
	}
	for idx := range s.toolCall {
		if !s.toolOpen[idx] {
			continue
		}
		st := s.toolCall[idx]
		args := st.Args.String()
		s.send("response.function_call_arguments.done", map[string]any{
			"item_id": "fc_" + s.id, "output_index": idx + 1, "arguments": args,
		})
		item := map[string]any{
			"type":      "function_call",
			"id":        "fc_" + s.id,
			"call_id":   st.ID,
			"name":      st.Name,
			"arguments": args,
			"status":    "completed",
		}
		s.send("response.output_item.done", map[string]any{
			"output_index": idx + 1,
			"item":         item,
		})
		output = append(output, item)
	}
	u := map[string]any{
		"input_tokens":  0,
		"output_tokens": 0,
		"total_tokens":  0,
	}
	if usage != nil {
		u["input_tokens"] = usage.PromptTokens
		u["output_tokens"] = usage.CompletionTokens
		u["total_tokens"] = usage.TotalTokens
		if u["total_tokens"] == 0 {
			u["total_tokens"] = usage.PromptTokens + usage.CompletionTokens
		}
	}
	resp := s.responseObject("completed", output)
	resp["usage"] = u
	s.send("response.completed", map[string]any{"response": resp})
	s.stopped = true
}

// ChunkJSON is a helper for tests and debugging: the JSON of one chunk.
func ChunkJSON(c core.Chunk) string {
	b, _ := json.Marshal(c)
	return string(b)
}
