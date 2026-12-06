package main

// 对外 Anthropic 兼容协议层：客户端以 Anthropic Messages API 格式调用
// POST /v1/messages，网关转换为内部 ChatRequest 路由到厂商，响应再转回
// Anthropic 格式。客户端无需关心厂商实际协议。

import (
	"encoding/json"
	"errors"
	"strings"
)

// AnthropicIncomingRequest 是对外 Anthropic 兼容入口的请求格式
// （字段对齐 Anthropic Messages API 的常用子集）。
type AnthropicIncomingRequest struct {
	Model       string                     `json:"model"`
	MaxTokens   int                        `json:"max_tokens"`
	Temperature float64                    `json:"temperature"`
	System      json.RawMessage            `json:"system"` // string 或 [{type,text},...]
	Messages    []AnthropicIncomingMessage `json:"messages"`
}

type AnthropicIncomingMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"` // string 或 [{type,text},...]
}

// toChatRequest 把 Anthropic 格式请求标准化为内部 ChatRequest：
// system 字段折叠为一条 role=system 消息；content 兼容字符串与文本块数组。
func toChatRequest(req *AnthropicIncomingRequest) (*ChatRequest, error) {
	if req == nil || len(req.Messages) == 0 {
		return nil, &BadRequestError{"messages is required"}
	}
	msgs := make([]Message, 0, len(req.Messages)+1)
	sys, err := anthropicText(req.System)
	if err != nil {
		return nil, &BadRequestError{"invalid system: " + err.Error()}
	}
	for _, m := range req.Messages {
		content, err := anthropicText(m.Content)
		if err != nil {
			return nil, &BadRequestError{"invalid message content: " + err.Error()}
		}
		// claude code 等客户端可能把 system 提示放在 messages 里；
		// 折叠进顶层 system 文本，而不是报错（上游 Messages API 无 system role）。
		if m.Role == "system" {
			if sys != "" {
				sys += "\n\n"
			}
			sys += content
			continue
		}
		if m.Role != "user" && m.Role != "assistant" {
			return nil, &BadRequestError{"invalid role: " + m.Role}
		}
		msgs = append(msgs, Message{Role: m.Role, Content: content})
	}
	if sys != "" {
		msgs = append([]Message{{Role: "system", Content: sys}}, msgs...)
	}
	return &ChatRequest{
		Model:       req.Model,
		Messages:    msgs,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
	}, nil
}

// anthropicText 解析 Anthropic 的 content/system 字段：兼容纯字符串与
// [{type:"text",text:...}] 文本块数组。
func anthropicText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var blocks []ContentBlock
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

// toAnthropicResponse 把内部统一响应转换为 Anthropic Messages API 格式。
func toAnthropicResponse(resp *ChatResponse) map[string]any {
	content := []map[string]any{}
	stopReason := "end_turn"
	if len(resp.Choices) > 0 {
		c := resp.Choices[0]
		if c.Message.Content != "" {
			content = append(content, map[string]any{"type": "text", "text": c.Message.Content})
		}
		stopReason = anthropicStopReason(c.FinishReason)
	}
	return map[string]any{
		"id":          resp.ID,
		"model":       resp.Model,
		"content":     content,
		"stop_reason": stopReason,
		"usage": map[string]any{
			"input_tokens":  resp.Usage.PromptTokens,
			"output_tokens": resp.Usage.CompletionTokens,
		},
	}
}

// anthropicStopReason 映射 OpenAI finish_reason 到 Anthropic stop_reason。
func anthropicStopReason(finishReason string) string {
	switch finishReason {
	case "stop", "":
		return "end_turn"
	case "length":
		return "max_tokens"
	case "content_filter":
		return "refusal"
	default:
		return finishReason
	}
}

// anthropicUnauthorized 返回 Anthropic 风格的 401 响应体。
func anthropicUnauthorized() map[string]any {
	return map[string]any{
		"type":  "error",
		"error": map[string]any{"type": "authentication_error", "message": "invalid api key"},
	}
}

// anthropicError 按 Anthropic 错误格式输出。
func anthropicError(err error) map[string]any {
	var ue *UpstreamError
	if errors.As(err, &ue) {
		return map[string]any{
			"type":  "error",
			"error": map[string]any{"type": "api_error", "message": err.Error()},
		}
	}
	code := "invalid_request_error"
	var nf *NotFoundError
	if errors.As(err, &nf) {
		code = "not_found_error"
	}
	return map[string]any{
		"type":  "error",
		"error": map[string]any{"type": code, "message": err.Error()},
	}
}
