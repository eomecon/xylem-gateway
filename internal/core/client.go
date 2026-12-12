package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type ProviderClient interface {
	// apiKey is the selected provider account key; empty means no upstream auth (pass inbound headers through).
	Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers map[string]string, apiKey string) (*ChatResponse, error)
}

// maxUpstreamBody caps one upstream JSON response. Real completions are a few
// hundred KB; the cap keeps a broken or hostile upstream from streaming an
// unbounded body into memory (the error path already had an 8KB limit).
const maxUpstreamBody = 64 << 20

// decodeUpstream reads one upstream JSON body and unmarshals it.
//
// ReadAll + Unmarshal instead of json.NewDecoder: on this repo's payloads the
// decoder is ~4x slower (it re-enters reflection for every token), and reading
// the body first is what makes a size limit possible at all. Unmarshal also
// rejects trailing garbage, which an upstream response should never carry.
func decodeUpstream(r io.Reader, v any) error {
	return decodeUpstreamLimit(r, v, maxUpstreamBody)
}

func decodeUpstreamLimit(r io.Reader, v any, limit int64) error {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > limit {
		return fmt.Errorf("upstream response exceeds %d bytes", limit)
	}
	return json.Unmarshal(body, v)
}

type UpstreamError struct {
	StatusCode int
	Message    string
	// Header carries the upstream response headers, so a 429's Retry-After survives
	// the hop from the HTTP client to the cooldown bookkeeping. Clone it: the
	// response body is closed before the error reaches the caller.
	Header http.Header
}

func (e *UpstreamError) Error() string {
	return "upstream error: " + e.Message
}

type ChatResponseUpstream struct {
	ID      string     `json:"id"`
	Model   string     `json:"model"`
	Choices []ChoiceUp `json:"choices"`
	Usage   UsageUp    `json:"usage"`
}

type ChoiceUp struct {
	Index        int       `json:"index"`
	Message      MessageUp `json:"message"`
	FinishReason string    `json:"finish_reason"`
}

type MessageUp struct {
	Role             string     `json:"role"`
	Content          string     `json:"content"`
	ToolCalls        []ToolCall `json:"tool_calls"`
	ReasoningContent string     `json:"reasoning_content"`
}

type UsageUp struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	// Anthropic wire: input_tokens EXCLUDES cached reads/creations, so the billed prompt total is
	// input + cache_read + cache_creation.
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	// OpenAI wire
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	// DeepSeek wire: same idea under a different name
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"`
}

// promptTokens normalises the prompt total: OpenAI-compatible wires already include cached tokens in
// prompt_tokens, Anthropic reports them separately, so its total is input + cache_read + cache_creation.
// Keeping one meaning (total, cached included) is what makes the cache hit rate a sane ratio.
func (u UsageUp) promptTokens() int {
	if u.PromptTokens > 0 {
		return u.PromptTokens
	}
	return u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
}

// cachedTokens is the number of prompt tokens served from the upstream prefix cache. Empty for
// upstreams that do not report it, which simply means the console shows no cache hit rate.
func (u UsageUp) cachedTokens() int {
	if u.PromptTokensDetails.CachedTokens > 0 {
		return u.PromptTokensDetails.CachedTokens
	}
	if u.CacheReadInputTokens > 0 {
		return u.CacheReadInputTokens
	}
	return u.PromptCacheHitTokens
}

type OpenAIChatClient struct {
	BaseURL string
	Client  *http.Client
}

func NewOpenAIChatClient(baseURL string, timeoutMs int) *OpenAIChatClient {
	return &OpenAIChatClient{
		BaseURL: baseURL,
		Client:  &http.Client{Timeout: time.Duration(timeoutMs) * time.Millisecond},
	}
}

func (c *OpenAIChatClient) Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers map[string]string, apiKey string) (*ChatResponse, error) {
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	payload := map[string]any{
		"model":       model,
		"messages":    make([]map[string]any, 0, len(messages)),
		"max_tokens":  maxTokens,
		"temperature": temperature,
	}
	for _, m := range messages {
		payload["messages"] = append(payload["messages"].([]map[string]any), map[string]any{"role": m.Role, "content": m.Content})
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", c.BaseURL+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "xylem-gateway/1.0")
	applyHeaders(req, headers)
	// core of platform forwarding: the provider account key overrides the platform key sent by the client
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Del("X-Api-Key")
	}
	ensureSessionHeader(req)
	req = req.WithContext(ctx)
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, upstreamError(resp)
	}
	up := &ChatResponseUpstream{}
	if err := decodeUpstream(resp.Body, up); err != nil {
		return nil, err
	}
	if len(up.Choices) == 0 {
		return nil, errors.New("upstream returned no choices")
	}
	return &ChatResponse{
		ID:      up.ID,
		Model:   up.Model,
		Choices: []ChatChoice{convertChoice(up.Choices[0])},
		Usage: Usage{
			PromptTokens:     up.Usage.PromptTokens,
			CompletionTokens: up.Usage.CompletionTokens,
			TotalTokens:      up.Usage.PromptTokens + up.Usage.CompletionTokens,
			CachedTokens:     up.Usage.cachedTokens(),
		},
	}, nil
}

func convertChoice(c ChoiceUp) ChatChoice {
	return ChatChoice{
		Index: c.Index,
		Message: Message{
			Role:             "assistant",
			Content:          c.Message.Content,
			ToolCalls:        c.Message.ToolCalls,
			ReasoningContent: c.Message.ReasoningContent,
		},
		FinishReason: c.FinishReason,
	}
}

// ToolChatClient is a client that can pass through tools / tool_calls (implemented by both the
// OpenAI-compatible and the Anthropic-protocol upstream clients).
type ToolChatClient interface {
	ChatWithTools(ctx context.Context, model string, req *ChatRequest, apiKey string) (*ChatResponse, error)
}

// ChatWithTools forwards chat requests carrying tools (used by the Responses bridge and function calling).
func (c *OpenAIChatClient) ChatWithTools(ctx context.Context, model string, req *ChatRequest, apiKey string) (*ChatResponse, error) {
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
			// DeepSeek and other reasoning providers want their own thinking echoed back on assistant
			// turns; dropping it makes multi-turn tool loops lose the chain of thought (and, with
			// deepseek-reasoner, fail the request outright).
			item["reasoning_content"] = m.ReasoningContent
		}
		if len(m.ToolCalls) > 0 {
			tcs := make([]map[string]any, 0, len(m.ToolCalls))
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
	}
	if len(req.Tools) > 0 {
		payload["tools"] = json.RawMessage(req.Tools)
	}
	if len(req.ToolChoice) > 0 {
		payload["tool_choice"] = json.RawMessage(req.ToolChoice)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequest("POST", c.BaseURL+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("User-Agent", "xylem-gateway/1.0")
	applyHeaders(hreq, req.Headers)
	if apiKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+apiKey)
		hreq.Header.Del("X-Api-Key")
	}
	ensureSessionHeader(hreq)
	hreq = hreq.WithContext(ctx)
	resp, err := c.Client.Do(hreq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, upstreamError(resp)
	}
	up := &ChatResponseUpstream{}
	if err := decodeUpstream(resp.Body, up); err != nil {
		return nil, err
	}
	if len(up.Choices) == 0 {
		return nil, errors.New("upstream returned no choices")
	}
	return &ChatResponse{
		ID:      up.ID,
		Model:   up.Model,
		Choices: []ChatChoice{convertChoice(up.Choices[0])},
		Usage: Usage{
			PromptTokens:     up.Usage.PromptTokens,
			CompletionTokens: up.Usage.CompletionTokens,
			TotalTokens:      up.Usage.PromptTokens + up.Usage.CompletionTokens,
			CachedTokens:     up.Usage.cachedTokens(),
		},
	}, nil
}

type AnthropicChatClient struct {
	BaseURL string
	Client  *http.Client
}

func NewAnthropicChatClient(baseURL string, timeoutMs int) *AnthropicChatClient {
	return &AnthropicChatClient{
		BaseURL: baseURL,
		Client:  &http.Client{Timeout: time.Duration(timeoutMs) * time.Millisecond},
	}
}

func NewProviderClient(apiType, baseURL string, timeoutMs int) ProviderClient {
	if apiType == "anthropic" {
		return NewAnthropicChatClient(baseURL, timeoutMs)
	}
	return NewOpenAIChatClient(baseURL, timeoutMs)
}

// Stream calls the upstream with stream=true and parses the SSE it answers
// with. It is the streaming extension of ProviderClient: the caller checks
// for it with a type assertion and falls back to Chat when it is absent.
func (c *OpenAIChatClient) Stream(ctx context.Context, req *ChatRequest, apiKey string, fn func(Chunk) error) error {
	err := streamOpenAI(ctx, c, req, req.Model, apiKey, fn)
	if errors.Is(err, errStreamDone) {
		return nil
	}
	return err
}

// Stream calls the upstream with stream=true and parses the Anthropic event
// stream it answers with.
func (c *AnthropicChatClient) Stream(ctx context.Context, req *ChatRequest, apiKey string, fn func(Chunk) error) error {
	return streamAnthropic(ctx, c, req, apiKey, fn)
}

type AnthropicResponseUpstream struct {
	ID         string         `json:"id"`
	Model      string         `json:"model"`
	Content    []ContentBlock `json:"content"`
	StopReason string         `json:"stop_reason"`
	Usage      UsageUp        `json:"usage"`
}

type ContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"` // thinking: provider signature, must be echoed back verbatim
	ID        string          `json:"id"`        // tool_use
	Name      string          `json:"name"`      // tool_use
	Input     json.RawMessage `json:"input"`     // tool_use
}

func (c *AnthropicChatClient) Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers map[string]string, apiKey string) (*ChatResponse, error) {
	return c.chat(ctx, &ChatRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
		Headers:     headers,
	}, apiKey)
}

// ChatWithTools forwards tools / tool_calls to an Anthropic-protocol upstream: the OpenAI-shaped
// `tools` we carry internally are remapped to Anthropic `{name, description, input_schema}`, assistant
// tool_calls become `tool_use` blocks and tool results become `tool_result` blocks (both required for
// a multi-turn loop to survive the hop).
func (c *AnthropicChatClient) ChatWithTools(ctx context.Context, model string, req *ChatRequest, apiKey string) (*ChatResponse, error) {
	return c.chat(ctx, req, apiKey)
}

func (c *AnthropicChatClient) chat(ctx context.Context, req *ChatRequest, apiKey string) (*ChatResponse, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	system, msgs, srcLast := anthropicToolMessages(req.Messages)
	payload := map[string]any{
		"model":       req.Model,
		"max_tokens":  maxTokens,
		"temperature": req.Temperature,
		"messages":    msgs,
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
	// The client's cache markers travel to the upstream here; without this hop the
	// prefix is billed in full on every turn (see docs/design/prompt-caching.md).
	applyAnthropicCache(payload, req, srcLast)
	up, err := c.post(ctx, payload, req.Headers, apiKey)
	if err != nil {
		return nil, err
	}
	return anthropicChatResponse(up)
}

// post sends a /messages payload and decodes the reply (headers, auth and version handling shared by
// the plain and tool-carrying paths).
func (c *AnthropicChatClient) post(ctx context.Context, payload map[string]any, headers map[string]string, apiKey string) (*AnthropicResponseUpstream, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", c.BaseURL+"/messages", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "xylem-gateway/1.0")
	applyHeaders(req, headers)
	// core of platform forwarding: the provider account key overrides the platform key sent by the client
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
		req.Header.Del("Authorization")
	}
	if req.Header.Get("Anthropic-Version") == "" {
		req.Header.Set("Anthropic-Version", "2023-06-01")
	}
	ensureSessionHeader(req)
	req = req.WithContext(ctx)
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, upstreamError(resp)
	}
	up := &AnthropicResponseUpstream{}
	if err := decodeUpstream(resp.Body, up); err != nil {
		return nil, err
	}
	return up, nil
}

func anthropicChatResponse(up *AnthropicResponseUpstream) (*ChatResponse, error) {
	content := joinText(up.Content)
	reasoning := joinThinking(up.Content)
	calls := joinToolUse(up.Content)
	// a reasoning model can spend the whole budget thinking, and a tool turn has no text at all:
	// text, thinking and tool calls are each a valid reply, only a truly empty one is an error
	if content == "" && reasoning == "" && len(calls) == 0 {
		return nil, errors.New("upstream returned no content")
	}
	return &ChatResponse{
		ID:    up.ID,
		Model: up.Model,
		Choices: []ChatChoice{{
			Index: 0,
			Message: Message{
				Role:               "assistant",
				Content:            content,
				ToolCalls:          calls,
				ReasoningContent:   reasoning,
				ReasoningSignature: joinSignature(up.Content),
			},
			FinishReason: openAIFinishReason(up.StopReason),
		}},
		Usage: Usage{
			PromptTokens:     up.Usage.promptTokens(),
			CompletionTokens: up.Usage.OutputTokens,
			TotalTokens:      up.Usage.promptTokens() + up.Usage.OutputTokens,
			CachedTokens:     up.Usage.cachedTokens(),
			CacheWriteTokens: up.Usage.CacheCreationInputTokens,
		},
	}, nil
}

// anthropicToolMessages converts the internal (OpenAI-shaped) history into Anthropic messages: system
// turns are hoisted to the top-level `system`, tool results become `tool_result` blocks, and
// consecutive same-role turns are merged because Anthropic wants strictly alternating roles.
//
// The third return value maps every emitted turn to the index of the last internal message folded
// into it, which is how a cache breakpoint ("up to the end of message N") is placed on the right
// turn after that merging.
func anthropicToolMessages(messages []Message) (string, []map[string]any, []int) {
	type run struct {
		role   string
		blocks []map[string]any
		src    int // index of the last internal message folded into this turn
	}
	var sys []string
	runs := make([]run, 0, len(messages))
	add := func(role string, blocks []map[string]any, src int) {
		if len(blocks) == 0 {
			return
		}
		if n := len(runs); n > 0 && runs[n-1].role == role {
			runs[n-1].blocks = append(runs[n-1].blocks, blocks...)
			runs[n-1].src = src
			return
		}
		runs = append(runs, run{role: role, blocks: blocks, src: src})
	}
	for idx, m := range messages {
		switch m.Role {
		case "system":
			if m.Content != "" {
				sys = append(sys, m.Content)
			}
		case "assistant":
			var blocks []map[string]any
			// a thinking block needs its signature to be accepted back; without one the provider never
			// issued it, so it is dropped rather than forged
			if m.ReasoningContent != "" && m.ReasoningSignature != "" {
				blocks = append(blocks, map[string]any{
					"type": "thinking", "thinking": m.ReasoningContent, "signature": m.ReasoningSignature,
				})
			}
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				input := strings.TrimSpace(tc.Function.Arguments)
				if input == "" || input == "null" {
					input = "{}"
				}
				blocks = append(blocks, map[string]any{
					"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": json.RawMessage(input),
				})
			}
			add("assistant", blocks, idx)
		case "tool":
			add("user", []map[string]any{{
				"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content,
			}}, idx)
		default: // user
			if m.Content != "" {
				add("user", []map[string]any{{"type": "text", "text": m.Content}}, idx)
			}
		}
	}
	// Anthropic requires every tool_result to sit at the head of its user turn.
	for i := range runs {
		if runs[i].role != "user" {
			continue
		}
		first := make([]map[string]any, 0, len(runs[i].blocks))
		for _, b := range runs[i].blocks {
			if b["type"] == "tool_result" {
				first = append(first, b)
			}
		}
		for _, b := range runs[i].blocks {
			if b["type"] != "tool_result" {
				first = append(first, b)
			}
		}
		runs[i].blocks = first
	}
	msgs := make([]map[string]any, 0, len(runs))
	srcLast := make([]int, 0, len(runs))
	for _, r := range runs {
		msgs = append(msgs, map[string]any{"role": r.role, "content": r.blocks})
		srcLast = append(srcLast, r.src)
	}
	return strings.Join(sys, "\n\n"), msgs, srcLast
}

// anthropicTools remaps OpenAI function schemas to Anthropic tool definitions.
func anthropicTools(raw json.RawMessage) []map[string]any {
	var defs []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &defs); err != nil {
		return nil
	}
	out := make([]map[string]any, 0, len(defs))
	for _, d := range defs {
		if d.Function.Name == "" {
			continue
		}
		schema := strings.TrimSpace(string(d.Function.Parameters))
		if schema == "" || schema == "null" {
			schema = `{"type":"object","properties":{}}`
		}
		tool := map[string]any{"name": d.Function.Name, "input_schema": json.RawMessage(schema)}
		if d.Function.Description != "" {
			tool["description"] = d.Function.Description
		}
		out = append(out, tool)
	}
	return out
}

// anthropicToolChoice maps OpenAI tool_choice (`auto` / `required` / `none` / a named function) back
// to the Anthropic shape.
func anthropicToolChoice(raw json.RawMessage) map[string]any {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch s {
		case "auto":
			return map[string]any{"type": "auto"}
		case "required", "any":
			return map[string]any{"type": "any"}
		case "none":
			return map[string]any{"type": "none"}
		}
		return nil
	}
	var obj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil || obj.Function.Name == "" {
		return nil
	}
	return map[string]any{"type": "tool", "name": obj.Function.Name}
}

// openAIFinishReason maps Anthropic stop_reason onto the finish_reason clients expect.
func openAIFinishReason(stop string) string {
	switch stop {
	case "", "end_turn", "stop_sequence", "pause_turn":
		return "stop"
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default:
		return stop
	}
}

// joinToolUse pulls tool_use blocks out as tool calls whose arguments stay JSON text.
func joinToolUse(blocks []ContentBlock) []ToolCall {
	var out []ToolCall
	for _, b := range blocks {
		if b.Type != "tool_use" {
			continue
		}
		args := strings.TrimSpace(string(b.Input))
		if args == "" || args == "null" {
			args = "{}"
		}
		out = append(out, ToolCall{
			ID:       b.ID,
			Type:     "function",
			Function: ToolCallFunction{Name: b.Name, Arguments: args},
		})
	}
	return out
}

// joinSignature returns the signature of the first signed thinking block, the one to echo back.
func joinSignature(blocks []ContentBlock) string {
	for _, b := range blocks {
		if b.Type == "thinking" && b.Signature != "" {
			return b.Signature
		}
	}
	return ""
}

func joinText(blocks []ContentBlock) string {
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == "text" || b.Type == "textarea" {
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}

// joinThinking collects thinking blocks (extended thinking) separately from the visible text.
func joinThinking(blocks []ContentBlock) string {
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == "thinking" {
			sb.WriteString(b.Thinking)
		}
	}
	return sb.String()
}

// upstreamError builds an UpstreamError carrying the upstream HTTP status and,
// when available, a snippet of the response body (capped to avoid unbounded reads).
func upstreamError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &UpstreamError{StatusCode: resp.StatusCode, Message: msg, Header: resp.Header.Clone()}
}

// applyHeaders applies caller pass-through headers to the outbound request (whitelisted in ExtractAuthHeaders).
func applyHeaders(req *http.Request, headers map[string]string) {
	for k, v := range headers {
		req.Header.Set(k, v)
	}
}

// ensureSessionHeader fills in a session header for upstream: opencode Go returns 400 without x-opencode-session.
// keep an inbound session header (agent-native session) when present, otherwise the gateway generates one.
func ensureSessionHeader(req *http.Request) {
	if req.Header.Get("X-Opencode-Session") != "" ||
		req.Header.Get("X-Claude-Code-Session-Id") != "" ||
		req.Header.Get("X-Claude-Session-Id") != "" {
		return
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err == nil {
		req.Header.Set("X-Opencode-Session", hex.EncodeToString(b))
	}
}
