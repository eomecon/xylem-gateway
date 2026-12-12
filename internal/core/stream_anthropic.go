package core

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// Anthropic's streaming dialect.
//
// Anthropic does not send "data:" frames with a delta object; it sends named
// events whose payload is the event's own shape:
//
//	event: message_start
//	data: {"type":"message_start","message":{...}}
//
//	event: content_block_start
//	data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}
//
//	event: content_block_delta
//	data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}
//
//	event: content_block_stop
//	data: {"type":"content_block_stop","index":0}
//
//	event: message_delta
//	data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{...}}
//
//	event: message_stop
//	data: {"type":"message_stop"}
//
// The tool call path replaces the text block with a tool_use block whose
// arguments arrive as input_json_delta fragments.

// anthropicStreamEvent is the payload shape of the Anthropic stream events.
type anthropicStreamEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		ID    string             `json:"id"`
		Model string             `json:"model"`
		Usage anthropicStreamUse `json:"usage"`
	} `json:"message"`
	ContentBlock struct {
		Type  string `json:"type"`
		ID    string `json:"id"`
		Name  string `json:"name"`
		Text  string `json:"text"`
		Input any    `json:"input"`
	} `json:"content_block"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`
	Usage anthropicStreamUse `json:"usage"`
}

// anthropicStreamUse is the usage object of message_start and message_delta.
// Anthropic reports cache reads and writes next to input_tokens, and input_tokens
// excludes them; a cache hit therefore shows up here and nowhere else.
type anthropicStreamUse struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

// reported says whether the upstream put any token count on this event.
func (u anthropicStreamUse) reported() bool {
	return u.InputTokens > 0 || u.OutputTokens > 0 ||
		u.CacheReadInputTokens > 0 || u.CacheCreationInputTokens > 0
}

// usage normalises the counts onto the internal Usage: the prompt total includes
// the cached part (same meaning as UsageUp.promptTokens), and the cached/written
// parts are reported separately.
func (u anthropicStreamUse) usage() *Usage {
	prompt := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
	return &Usage{
		PromptTokens:     prompt,
		CompletionTokens: u.OutputTokens,
		TotalTokens:      prompt + u.OutputTokens,
		CachedTokens:     u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens,
	}
}

// parseAnthropicChunk maps one Anthropic stream event onto the neutral
// Chunk. The block index is what ties the fragments of one tool call
// together, so it is carried into the ToolCallDelta index.
func parseAnthropicChunk(ev sseEvent) (Chunk, error) {
	var e anthropicStreamEvent
	if err := json.Unmarshal([]byte(ev.Data), &e); err != nil {
		return Chunk{}, err
	}
	switch e.Type {
	case "message_start":
		out := Chunk{ID: e.Message.ID, Model: e.Message.Model}
		if e.Message.Usage.reported() {
			out.Usage = e.Message.Usage.usage()
		}
		return out, nil

	case "content_block_start":
		out := Chunk{}
		if e.ContentBlock.Type == "tool_use" {
			out.ToolCalls = []ToolCallDelta{{
				Index: e.Index,
				ID:    e.ContentBlock.ID,
				Type:  "function",
				Name:  e.ContentBlock.Name,
			}}
		}
		return out, nil

	case "content_block_delta":
		out := Chunk{}
		switch e.Delta.Type {
		case "text_delta":
			out.Content = e.Delta.Text
		case "thinking_delta":
			out.Reasoning = e.Delta.Thinking
		case "input_json_delta":
			// The arguments arrive as JSON text fragments: they are
			// concatenated per index by the consumer, not parsed here.
			out.ToolCalls = []ToolCallDelta{{
				Index:     e.Index,
				Arguments: e.Delta.PartialJSON,
			}}
		}
		return out, nil

	case "message_delta":
		out := Chunk{FinishReason: e.Delta.StopReason}
		if e.Usage.reported() {
			out.Usage = e.Usage.usage()
		}
		return out, nil

	case "message_stop":
		// The terminator carries no stop reason: the one from message_delta
		// is the real one ("tool_use" for a tool turn). Reporting "stop" here
		// would overwrite it.
		return Chunk{}, nil
	}
	return Chunk{}, nil
}

// streamAnthropic calls an Anthropic-protocol upstream with stream=true and
// parses the events it answers with.
func streamAnthropic(ctx context.Context, c *AnthropicChatClient, req *ChatRequest, apiKey string, fn func(Chunk) error) error {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	system, msgs, srcLast := anthropicToolMessages(req.Messages)
	payload := map[string]any{
		"model":      req.Model,
		"max_tokens": maxTokens,
		"messages":   msgs,
		"stream":     true,
	}
	if req.Temperature != 0 {
		payload["temperature"] = req.Temperature
	}
	if system != "" {
		payload["system"] = system
	}
	if len(req.Tools) > 0 {
		if tools := anthropicTools(req.Tools); len(tools) > 0 {
			payload["tools"] = tools
		}
	}
	if len(req.ToolChoice) > 0 {
		if tc := anthropicToolChoice(req.ToolChoice); tc != nil {
			payload["tool_choice"] = tc
		}
	}
	// Claude Code streams every turn: without the markers here its tools + system
	// prefix is billed in full on each one (see docs/design/prompt-caching.md).
	applyAnthropicCache(payload, req, srcLast)
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequest("POST", c.BaseURL+"/messages", strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("User-Agent", "xylem-gateway/1.0")
	applyHeaders(httpReq, req.Headers)
	if apiKey != "" {
		httpReq.Header.Set("X-Api-Key", apiKey)
		httpReq.Header.Del("Authorization")
	}
	if httpReq.Header.Get("Anthropic-Version") == "" {
		httpReq.Header.Set("Anthropic-Version", "2023-06-01")
	}
	ensureSessionHeader(httpReq)
	httpReq = httpReq.WithContext(ctx)

	client := newStreamHTTPClient(0)
	resp, err := client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return upstreamError(resp)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		return ErrNotStreamable
	}
	return readSSE(resp.Body, func(ev sseEvent) error {
		chunk, err := parseAnthropicChunk(ev)
		if err != nil {
			return err
		}
		return fn(chunk)
	})
}
