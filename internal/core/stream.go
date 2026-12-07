package core

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Streaming support.
//
// The three protocol entries all end up on the same upstream: an OpenAI-style
// chat completion (or an Anthropic-style message when the provider speaks
// that). A streaming request therefore has to survive two hops — the upstream
// speaks its own dialect of SSE, the client speaks another — so the wire
// format is parsed into a protocol-neutral Chunk first and re-framed on the
// way out.

// Chunk is one piece of a streamed answer. It is protocol-neutral on purpose:
// the upstream dialects differ (OpenAI sends delta.content, Anthropic sends
// content_block_delta) and the three client dialects differ again, so mapping
// both sides onto one shape keeps the conversion in one place.
type Chunk struct {
	// Content is the assistant text of this piece.
	Content string
	// Reasoning is the thinking text of this piece, when the model reports it.
	Reasoning string
	// ToolCalls are the tool call deltas of this piece. The arguments of a
	// tool call arrive in fragments: the upstream sends a JSON string split
	// across chunks, so the consumer concatenates them per index.
	ToolCalls []ToolCallDelta
	// FinishReason is set on the last chunk of the answer.
	FinishReason string
	// Usage is set on the chunk that carries the token counts (OpenAI sends it
	// in a final chunk with an empty choices list; Anthropic sends it in
	// message_delta).
	Usage *Usage
	// Model and ID identify the answer, taken from the first chunk.
	Model string
	ID    string
}

// ToolCallDelta is a fragment of a tool call. Index ties the fragments of one
// call together: the name and id arrive with the first fragment, the
// arguments in as many pieces as the upstream wants.
type ToolCallDelta struct {
	Index     int
	ID        string
	Type      string
	Name      string
	Arguments string
}

// StreamClient is the streaming extension of ProviderClient. A provider that
// speaks SSE implements it; one that does not is called without it and the
// caller falls back to the one-shot path.
type StreamClient interface {
	// Stream calls the upstream with stream=true and calls fn for every chunk
	// it parses. The first error from fn stops the stream and is returned.
	Stream(ctx context.Context, req *ChatRequest, apiKey string, fn func(Chunk) error) error
}

// ErrNotStreamable says the upstream answered a streaming request with a
// one-shot body. The caller then replays that body as chunks instead of
// failing the turn.
var ErrNotStreamable = errors.New("upstream does not stream")

// streamRequestTimeout bounds the wait for the upstream response *headers*.
// The body may then stream for as long as it likes: a client timeout on the
// whole request would cut a long answer off mid-sentence.
const streamRequestTimeout = 30 * time.Second

// newStreamHTTPClient returns a client for streaming calls: no overall
// timeout (the answer may take minutes), but the headers must arrive soon.
func newStreamHTTPClient(timeoutMs int) *http.Client {
	if timeoutMs <= 0 {
		timeoutMs = 60000
	}
	return &http.Client{
		Timeout: 0,
		Transport: &http.Transport{
			ResponseHeaderTimeout: streamRequestTimeout,
			IdleConnTimeout:       90 * time.Second,
			DisableCompression:    true,
		},
	}
}

// sseEvent is one parsed SSE frame.
type sseEvent struct {
	// Name is the event name ("" for a data-only frame).
	Name string
	// Data is the payload of the frame.
	Data string
}

// readSSE reads SSE frames from r and calls fn for each one. It stops at EOF
// or on a "[DONE]" sentinel (OpenAI's terminator) and returns the error that
// ended it, if any.
//
// The reader is deliberately line-based rather than a full SSE parser: the two
// upstream dialects we speak only use "data:" frames and an optional "event:"
// line, so a full parser would be more code than the dialects justify.
func readSSE(r io.Reader, fn func(sseEvent) error) error {
	sc := bufio.NewScanner(r)
	// A single SSE frame can be larger than the scanner's default 64KB limit
	// (a tool call's arguments, a long content block). Raise it and keep the
	// frame bounded by the same 64MB cap the one-shot path uses.
	sc.Buffer(make([]byte, 0, 64*1024), maxUpstreamBody)

	var name string
	var data []string
	flush := func() error {
		if len(data) == 0 && name == "" {
			return nil
		}
		ev := sseEvent{Name: name, Data: strings.Join(data, "\n")}
		name = ""
		data = nil
		return fn(ev)
	}

	for sc.Scan() {
		line := sc.Text()
		// A trailing \r (some upstreams use CRLF) would break the prefix match.
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			// Blank line: end of frame.
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			// Comment / keep-alive.
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			name = value
		case "data":
			data = append(data, value)
		}
	}
	if err := sc.Err(); err != nil {
		// A truncated stream ends here: report what we got so far.
		return err
	}
	// A stream that ends without a final blank line still has a frame pending.
	return flush()
}

// isDoneSentinel reports whether a data frame is the OpenAI terminator.
func isDoneSentinel(data string) bool {
	return strings.TrimSpace(data) == "[DONE]"
}

// upstreamChunk is the OpenAI chat-completion chunk shape.
type upstreamChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		TotalTokens         int `json:"total_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// parseOpenAIChunk maps one upstream SSE frame onto the neutral Chunk.
func parseOpenAIChunk(data string) (Chunk, error) {
	var up upstreamChunk
	if err := json.Unmarshal([]byte(data), &up); err != nil {
		return Chunk{}, err
	}
	out := Chunk{ID: up.ID, Model: up.Model}
	for _, c := range up.Choices {
		if c.Delta.Content != "" {
			out.Content += c.Delta.Content
		}
		if out.Reasoning == "" {
			out.Reasoning = c.Delta.ReasoningContent
		}
		if out.Reasoning == "" {
			out.Reasoning = c.Delta.Reasoning
		}
		for _, tc := range c.Delta.ToolCalls {
			out.ToolCalls = append(out.ToolCalls, ToolCallDelta{
				Index:     tc.Index,
				ID:        tc.ID,
				Type:      tc.Type,
				Name:      tc.Function.Name,
				Arguments: tc.Function.Arguments,
			})
		}
		if c.FinishReason != "" {
			out.FinishReason = c.FinishReason
		}
	}
	if up.Usage != nil {
		u := &Usage{
			PromptTokens:     up.Usage.PromptTokens,
			CompletionTokens: up.Usage.CompletionTokens,
			TotalTokens:      up.Usage.TotalTokens,
		}
		if up.Usage.PromptTokensDetails != nil {
			u.CachedTokens = up.Usage.PromptTokensDetails.CachedTokens
		}
		if u.TotalTokens == 0 {
			u.TotalTokens = u.PromptTokens + u.CompletionTokens
		}
		out.Usage = u
	}
	return out, nil
}

// openaiStreamPayload builds the upstream body for a streaming chat
// completion.
//
// It mirrors the one-shot payload (ChatWithTools) exactly — same messages,
// same tool_calls, same tools — and adds stream=true. The two must stay in
// step: a tool turn that works without streaming and breaks with it would
// send the model a different conversation.
func openaiStreamPayload(req *ChatRequest, model string) (map[string]any, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	msgs := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		item := map[string]any{"role": m.Role}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			item["content"] = m.Content
		}
		if m.ToolCallID != "" {
			item["tool_call_id"] = m.ToolCallID
		}
		if m.Name != "" {
			item["name"] = m.Name
		}
		if m.ReasoningContent != "" {
			item["reasoning_content"] = m.ReasoningContent
		}
		if len(m.ToolCalls) > 0 {
			tcs := make([]any, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				t := tc.Type
				if t == "" {
					t = "function"
				}
				tcs = append(tcs, map[string]any{
					"id":   tc.ID,
					"type": t,
					"function": map[string]any{
						"name":      tc.Function.Name,
						"arguments": tc.Function.Arguments,
					},
				})
			}
			item["tool_calls"] = tcs
		}
		msgs = append(msgs, item)
	}
	payload := map[string]any{
		"model":       model,
		"messages":    msgs,
		"max_tokens":  maxTokens,
		"temperature": req.Temperature,
		"stream":      true,
		"stream_options": map[string]any{
			"include_usage": true,
		},
	}
	if len(req.Tools) > 0 {
		payload["tools"] = json.RawMessage(req.Tools)
	}
	if len(req.ToolChoice) > 0 {
		payload["tool_choice"] = json.RawMessage(req.ToolChoice)
	}
	return payload, nil
}

// streamOpenAI calls an OpenAI-style upstream with stream=true and parses the
// SSE it answers with.
func streamOpenAI(ctx context.Context, c *OpenAIChatClient, req *ChatRequest, model, apiKey string, fn func(Chunk) error) error {
	payload, err := openaiStreamPayload(req, model)
	if err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequest("POST", c.BaseURL+"/chat/completions", strings.NewReader(string(data)))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("User-Agent", "xylem-gateway/1.0")
	applyHeaders(httpReq, req.Headers)
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		httpReq.Header.Del("X-Api-Key")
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
	// An upstream that answers a stream request with a plain JSON body is not
	// streaming: the caller replays it instead of failing the turn.
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		return ErrNotStreamable
	}
	return readSSE(resp.Body, func(ev sseEvent) error {
		if isDoneSentinel(ev.Data) {
			// The terminator ends the stream normally. It must not look like
			// a failure: the caller would report an error for a stream that
			// completed as asked.
			return errStreamDone
		}
		chunk, err := parseOpenAIChunk(ev.Data)
		if err != nil {
			// A frame we cannot parse ends the stream; the pieces we already
			// delivered stay delivered.
			return err
		}
		return fn(chunk)
	})
}

// errStreamDone ends a stream normally. It is an internal sentinel: the
// callers turn it into a nil error.
var errStreamDone = errors.New("stream done")
