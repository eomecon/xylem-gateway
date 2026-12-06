package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

type ProviderClient interface {
	// apiKey 为选中的厂商账号 key；空表示不设置上游鉴权（透传入站头）。
	Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers map[string]string, apiKey string) (*ChatResponse, error)
}

type UpstreamError struct {
	StatusCode int
	Message    string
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
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	ToolCalls []ToolCall `json:"tool_calls"`
}

type UsageUp struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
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
	// 平台转发的核心：厂商账号 key 覆盖客户端传入的平台 key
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
	if err := json.NewDecoder(resp.Body).Decode(up); err != nil {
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
		},
	}, nil
}

func convertChoice(c ChoiceUp) ChatChoice {
	return ChatChoice{
		Index:        c.Index,
		Message:      Message{Role: "assistant", Content: c.Message.Content, ToolCalls: c.Message.ToolCalls},
		FinishReason: c.FinishReason,
	}
}

// ToolChatClient 是可透传 tools / tool_calls 的客户端（目前 OpenAI 协议支持）。
type ToolChatClient interface {
	ChatWithTools(ctx context.Context, model string, req *ChatRequest, apiKey string) (*ChatResponse, error)
}

// ChatWithTools 转发带 tools 的聊天请求（Responses 桥接与 function calling 用）。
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
	if err := json.NewDecoder(resp.Body).Decode(up); err != nil {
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

type AnthropicResponseUpstream struct {
	ID         string         `json:"id"`
	Model      string         `json:"model"`
	Content    []ContentBlock `json:"content"`
	StopReason string         `json:"stop_reason"`
	Usage      UsageUp        `json:"usage"`
}

type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (c *AnthropicChatClient) Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers map[string]string, apiKey string) (*ChatResponse, error) {
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	system, msgs := anthropicMessages(messages)
	payload := map[string]any{
		"model":       model,
		"max_tokens":  maxTokens,
		"temperature": temperature,
		"messages":    msgs,
	}
	if system != "" {
		payload["system"] = system
	}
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
	// 平台转发的核心：厂商账号 key 覆盖客户端传入的平台 key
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
	if err := json.NewDecoder(resp.Body).Decode(up); err != nil {
		return nil, err
	}
	content := joinText(up.Content)
	if content == "" {
		return nil, errors.New("upstream returned no text content")
	}
	return &ChatResponse{
		ID:    up.ID,
		Model: up.Model,
		Choices: []ChatChoice{
			{Index: 0, Message: Message{Role: "assistant", Content: content}, FinishReason: up.StopReason},
		},
		Usage: Usage{
			PromptTokens:     up.Usage.InputTokens,
			CompletionTokens: up.Usage.OutputTokens,
			TotalTokens:      up.Usage.InputTokens + up.Usage.OutputTokens,
		},
	}, nil
}

func anthropicMessages(messages []Message) (system string, msgs []map[string]any) {
	out := make([]map[string]any, 0, len(messages))
	var sb strings.Builder
	for _, m := range messages {
		if m.Role == "system" {
			if sb.Len() > 0 {
				sb.WriteString("\n\n")
			}
			sb.WriteString(m.Content)
			continue
		}
		out = append(out, map[string]any{"role": m.Role, "content": m.Content})
	}
	return sb.String(), out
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

// upstreamError builds an UpstreamError carrying the upstream HTTP status and,
// when available, a snippet of the response body (capped to avoid unbounded reads).
func upstreamError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return &UpstreamError{StatusCode: resp.StatusCode, Message: msg}
}

// applyHeaders 把调用方透传的请求头应用到出站请求（白名单已在 extractAuthHeaders 过滤）。
func applyHeaders(req *http.Request, headers map[string]string) {
	for k, v := range headers {
		req.Header.Set(k, v)
	}
}

// ensureSessionHeader 为上游补会话头：opencode Go 缺少 x-opencode-session 会直接 400。
// 入站已透传会话头（agent 原生 session）时保留，否则网关生成一个。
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
