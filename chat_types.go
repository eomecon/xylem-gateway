package main

import "encoding/json"

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolCall 是 OpenAI Chat 格式的工具调用。
type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ToolCallFunction `json:"function"`
}

type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ChatRequest struct {
	Model       string            `json:"model"`
	Messages    []Message         `json:"messages"`
	MaxTokens   int               `json:"max_tokens"`
	Temperature float64           `json:"temperature"`
	Headers     map[string]string `json:"-"` // 入站请求透传头（Auth 等），内部使用
	Source      string            `json:"-"` // 入站协议来源（openai/anthropic/responses），用于统计
	Client      string            `json:"-"` // 客户端类型（Claude Code / Codex CLI / curl …），由 User-Agent 识别
	Tools       json.RawMessage   `json:"tools,omitempty"`
	ToolChoice  json.RawMessage   `json:"tool_choice,omitempty"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type ChatChoice struct {
	Index        int     `json:"index"`
	Message      Message `json:"message"`
	FinishReason string  `json:"finish_reason"`
}

type ChatResponse struct {
	ID        string         `json:"id"`
	Model     string         `json:"model"`
	Choices   []ChatChoice   `json:"choices"`
	Usage     Usage          `json:"usage"`
	Route     *RouteDecision `json:"-"` // 实际路由结果（厂商/模型），用于统计与排查
	LatencyMs int64          `json:"-"`
}
