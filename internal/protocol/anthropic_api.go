package protocol

// Outbound Anthropic-compatible protocol layer: clients call in Anthropic Messages API format
// POST /v1/messages; the gateway converts to internal core.ChatRequest, routes to a provider, and converts back
// to Anthropic format. Clients need not care about the provider's actual protocol.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/eomecon/xylem/internal/core"
	"strings"
)

// AnthropicIncomingRequest is the request format of the Anthropic-compatible entry point
// (fields cover the common subset of the Anthropic Messages API).
type AnthropicIncomingRequest struct {
	Model       string                     `json:"model"`
	MaxTokens   int                        `json:"max_tokens"`
	Temperature float64                    `json:"temperature"`
	System      json.RawMessage            `json:"system"` // string or [{type,text},...]
	Messages    []AnthropicIncomingMessage `json:"messages"`
	Tools       []AnthropicTool            `json:"tools"`
	ToolChoice  json.RawMessage            `json:"tool_choice"`
	// Stream asks for an SSE stream. Claude Code always sends it; the gateway
	// used to ignore it and answer with one body, which the client accepted
	// but without the point of streaming.
	Stream bool `json:"stream"`
}

// AnthropicTool is one entry of the Anthropic `tools` array. Server-side tool types (web_search and
// friends) carry no input_schema and are skipped: only function tools can be forwarded upstream.
type AnthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type AnthropicIncomingMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"` // string or [{type,text},...]
}

// anthropicBlock is the union of the content-block shapes that appear in a turn: text, tool_use
// (assistant calling a tool), tool_result (user returning its output) and thinking (reasoning echo).
type anthropicBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`   // thinking: provider signature, must be echoed back
	ID        string          `json:"id"`          // tool_use
	Name      string          `json:"name"`        // tool_use
	Input     json.RawMessage `json:"input"`       // tool_use
	ToolUseID string          `json:"tool_use_id"` // tool_result
	Content   json.RawMessage `json:"content"`     // tool_result
	IsError   bool            `json:"is_error"`    // tool_result
}

// ToChatRequest normalizes an Anthropic request into internal core.ChatRequest:
// the system field collapses into one role=system message; content accepts a string or a block array;
// tool_use / tool_result blocks become OpenAI tool_calls / role=tool messages, and `tools` is translated
// to the OpenAI function schema. Without the last part the upstream model never learns the tools and
// writes its call as prose (e.g. DeepSeek's <|DSML|> markup), which the client renders as text.
func ToChatRequest(req *AnthropicIncomingRequest) (*core.ChatRequest, error) {
	if req == nil || len(req.Messages) == 0 {
		return nil, &core.BadRequestError{Message: "messages is required"}
	}
	sys, err := anthropicText(req.System)
	if err != nil {
		return nil, &core.BadRequestError{Message: "invalid system: " + err.Error()}
	}
	msgs := make([]core.Message, 0, len(req.Messages)+1)
	for _, m := range req.Messages {
		// clients such as Claude Code may put the system prompt in messages;
		// fold it into the top-level system text instead of erroring (the upstream Messages API has no system role).
		if m.Role == "system" {
			text, terr := anthropicText(m.Content)
			if terr != nil {
				return nil, &core.BadRequestError{Message: "invalid message content: " + terr.Error()}
			}
			if text != "" {
				if sys != "" {
					sys += "\n\n"
				}
				sys += text
			}
			continue
		}
		if m.Role != "user" && m.Role != "assistant" {
			return nil, &core.BadRequestError{Message: "invalid role: " + m.Role}
		}
		turn, terr := anthropicTurn(m)
		if terr != nil {
			return nil, &core.BadRequestError{Message: "invalid message content: " + terr.Error()}
		}
		msgs = append(msgs, turn...)
	}
	if sys != "" {
		msgs = append([]core.Message{{Role: "system", Content: sys}}, msgs...)
	}
	tools, err := anthropicTools(req.Tools)
	if err != nil {
		return nil, &core.BadRequestError{Message: "invalid tools: " + err.Error()}
	}
	return &core.ChatRequest{
		Model:       req.Model,
		Messages:    msgs,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		Tools:       tools,
		ToolChoice:  anthropicToolChoice(req.ToolChoice),
		Stream:      req.Stream,
	}, nil
}

// anthropicTurn expands one Anthropic turn into the messages OpenAI expects: a plain user/assistant
// text message, an assistant message carrying tool_calls, and one role=tool message per tool_result.
func anthropicTurn(m AnthropicIncomingMessage) ([]core.Message, error) {
	trimmed := bytes.TrimSpace(m.Content)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	// Only a JSON string takes the fast path: a block array must be walked below, otherwise
	// tool_use / tool_result blocks are silently flattened into text and the tools never reach the model.
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, errors.New("expected string content")
		}
		if s == "" {
			return nil, nil
		}
		return []core.Message{{Role: m.Role, Content: s}}, nil
	}
	if trimmed[0] != '[' {
		return nil, errors.New("expected string or content block array")
	}
	var blocks []anthropicBlock
	if err := json.Unmarshal(trimmed, &blocks); err != nil {
		return nil, errors.New("invalid content block array")
	}
	var text strings.Builder
	var reasoning strings.Builder
	var signature string
	var calls []core.ToolCall
	var results []core.Message
	for _, b := range blocks {
		switch b.Type {
		case "text", "textarea":
			text.WriteString(b.Text)
		case "thinking":
			// reasoning echo from the client: keep it so reasoning providers get their chain back
			reasoning.WriteString(b.Thinking)
			// the signature has to travel with it or an Anthropic upstream rejects the block, so the
			// client's verbatim thinking block can be replayed instead of dropped
			if b.Signature != "" {
				signature = b.Signature
			}
		case "tool_use":
			args := strings.TrimSpace(string(b.Input))
			if args == "" || args == "null" {
				args = "{}"
			}
			id := b.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", len(calls)+1)
			}
			calls = append(calls, core.ToolCall{
				ID:   id,
				Type: "function",
				Function: core.ToolCallFunction{
					Name:      b.Name,
					Arguments: args,
				},
			})
		case "tool_result":
			out, terr := anthropicText(b.Content)
			if terr != nil {
				return nil, errors.New("invalid tool_result content: " + terr.Error())
			}
			if b.IsError && out != "" {
				out = "[tool error] " + out
			}
			msg := core.Message{Role: "tool", ToolCallID: b.ToolUseID, Content: out, ToolError: b.IsError}
			results = append(results, msg)
		}
	}
	// Tool results answer the assistant turn that requested them, so they come before any text of
	// this turn (Claude Code puts both in the same user message when it batches calls).
	out := make([]core.Message, 0, len(results)+1)
	out = append(out, results...)
	if text.Len() > 0 || len(calls) > 0 {
		out = append(out, core.Message{Role: m.Role, Content: text.String(), ToolCalls: calls,
			ReasoningContent: reasoning.String(), ReasoningSignature: signature})
	}
	if len(out) == 0 && len(results) == 0 {
		return nil, nil
	}
	return out, nil
}

// anthropicTools translates Anthropic tools (input_schema) into the OpenAI function schema.
func anthropicTools(in []AnthropicTool) (json.RawMessage, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]map[string]any, 0, len(in))
	for _, t := range in {
		if t.Name == "" {
			continue // server-side tool (web_search & co): not forwardable
		}
		params := json.RawMessage(t.InputSchema)
		if len(strings.TrimSpace(string(params))) == 0 || string(params) == "null" {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		fn := map[string]any{"name": t.Name, "parameters": params}
		if t.Description != "" {
			fn["description"] = t.Description
		}
		out = append(out, map[string]any{"type": "function", "function": fn})
	}
	if len(out) == 0 {
		return nil, nil
	}
	return json.Marshal(out)
}

// anthropicToolChoice maps an Anthropic tool_choice onto the OpenAI one. Anthropic spells forced
// choice as {"type":"tool","name":X} and "any"; OpenAI wants {"type":"function",...} and "required".
func anthropicToolChoice(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var tc struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &tc) != nil {
		return nil
	}
	switch tc.Type {
	case "auto":
		return json.RawMessage(`"auto"`)
	case "any":
		return json.RawMessage(`"required"`)
	case "none":
		return json.RawMessage(`"none"`)
	case "tool":
		if tc.Name == "" {
			return nil
		}
		b, err := json.Marshal(map[string]any{"type": "function", "function": map[string]any{"name": tc.Name}})
		if err != nil {
			return nil
		}
		return b
	}
	return nil
}

// anthropicText parses the Anthropic content/system fields: accepts a plain string or
// a [{type:"text",text:...}] text-block array.
func anthropicText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var blocks []core.ContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return "", errors.New("expected string or text block array")
	}
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == "text" || b.Type == "textarea" {
			sb.WriteString(b.Text)
		}
	}
	return sb.String(), nil
}

// ToAnthropicResponse converts the internal unified response into Anthropic Messages API format.
func ToAnthropicResponse(resp *core.ChatResponse) map[string]any {
	content := []map[string]any{}
	stopReason := "end_turn"
	if len(resp.Choices) > 0 {
		c := resp.Choices[0]
		if c.Message.Content != "" {
			content = append(content, map[string]any{"type": "text", "text": c.Message.Content})
		} else if len(c.Message.ToolCalls) == 0 && c.Message.ReasoningContent != "" {
			// A reasoning model can spend the whole max_tokens budget thinking and return
			// content:"" + reasoning_content. Dropping the reasoning leaves the client with an empty
			// message, which reads as "the model said nothing"; surface it as text instead.
			// Not a `thinking` block on purpose: those carry a provider signature we cannot forge.
			content = append(content, map[string]any{"type": "text", "text": c.Message.ReasoningContent})
		}
		for _, tc := range c.Message.ToolCalls {
			input := json.RawMessage(tc.Function.Arguments)
			if !json.Valid(input) || string(input) == "null" {
				input = json.RawMessage(`{}`)
			}
			content = append(content, map[string]any{
				"type":  "tool_use",
				"id":    tc.ID,
				"name":  tc.Function.Name,
				"input": input,
			})
		}
		stopReason = anthropicStopReason(c.FinishReason)
		// some providers report finish_reason=stop while still returning tool_calls
		if len(c.Message.ToolCalls) > 0 && stopReason == "end_turn" {
			stopReason = "tool_use"
		}
	}
	return map[string]any{
		"id":    resp.ID,
		"model": resp.Model,
		// The Anthropic Messages shape carries both fields: strict SDKs check
		// them, and a response without them is not a valid Messages object.
		"type":        "message",
		"role":        "assistant",
		"content":     content,
		"stop_reason": stopReason,
		"usage": map[string]any{
			// Anthropic 语义：input_tokens 不含缓存读取部分，缓存单独报，客户端自行相加。
			"input_tokens":                nonNegative(resp.Usage.PromptTokens - resp.Usage.CachedTokens),
			"output_tokens":               resp.Usage.CompletionTokens,
			"cache_read_input_tokens":     resp.Usage.CachedTokens,
			"cache_creation_input_tokens": 0,
		},
	}
}

// nonNegative clamps a token count: an upstream that reports cached tokens larger than the prompt
// total must not produce a negative input_tokens on the Anthropic wire.
func nonNegative(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// anthropicStopReason maps OpenAI finish_reason to Anthropic stop_reason.
func anthropicStopReason(finishReason string) string {
	switch finishReason {
	case "stop", "":
		return "end_turn"
	case "length":
		return "max_tokens"
	case "tool_calls", "function_call":
		return "tool_use"
	case "content_filter":
		return "refusal"
	default:
		return finishReason
	}
}

// AnthropicStopReason maps an OpenAI finish_reason to the Anthropic
// stop_reason. Exported for the streaming path, which has to name the stop
// reason in the message_delta event.
func AnthropicStopReason(finishReason string) string {
	return anthropicStopReason(finishReason)
}

// AnthropicUnauthorized returns an Anthropic-style 401 response body.
func AnthropicUnauthorized() map[string]any {
	return map[string]any{
		"type":  "error",
		"error": map[string]any{"type": "authentication_error", "message": "invalid api key"},
	}
}

// AnthropicError renders an error in Anthropic error format.
func AnthropicError(err error) map[string]any {
	var ue *core.UpstreamError
	if errors.As(err, &ue) {
		return map[string]any{
			"type":  "error",
			"error": map[string]any{"type": "api_error", "message": err.Error()},
		}
	}
	code := "invalid_request_error"
	var nf *core.NotFoundError
	if errors.As(err, &nf) {
		code = "not_found_error"
	}
	return map[string]any{
		"type":  "error",
		"error": map[string]any{"type": code, "message": err.Error()},
	}
}
