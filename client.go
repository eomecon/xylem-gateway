package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

type ProviderClient interface {
	Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers ...map[string]string) (*ChatResponse, error)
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
	Role    string `json:"role"`
	Content string `json:"content"`
}

type UsageUp struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
}

type OpenAIChatClient struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

func NewOpenAIChatClient(baseURL string, timeoutMs int, apiKey string) *OpenAIChatClient {
	return &OpenAIChatClient{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Client:  &http.Client{Timeout: time.Duration(timeoutMs) * time.Millisecond},
	}
}

func (c *OpenAIChatClient) Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers ...map[string]string) (*ChatResponse, error) {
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
	applyHeaders(req, headers)
	if c.APIKey != "" && req.Header.Get("Authorization") == "" && req.Header.Get("X-Api-Key") == "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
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
		Message:      Message{Role: "assistant", Content: c.Message.Content},
		FinishReason: c.FinishReason,
	}
}

type AnthropicChatClient struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

func NewAnthropicChatClient(baseURL string, timeoutMs int, apiKey string) *AnthropicChatClient {
	return &AnthropicChatClient{
		BaseURL: baseURL,
		APIKey:  apiKey,
		Client:  &http.Client{Timeout: time.Duration(timeoutMs) * time.Millisecond},
	}
}

func NewProviderClient(apiType, baseURL string, timeoutMs int, apiKey string) ProviderClient {
	if apiType == "anthropic" {
		return NewAnthropicChatClient(baseURL, timeoutMs, apiKey)
	}
	return NewOpenAIChatClient(baseURL, timeoutMs, apiKey)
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

func (c *AnthropicChatClient) Chat(ctx context.Context, model string, messages []Message, maxTokens int, temperature float64, headers ...map[string]string) (*ChatResponse, error) {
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
	applyHeaders(req, headers)
	if c.APIKey != "" && req.Header.Get("X-Api-Key") == "" && req.Header.Get("Authorization") == "" {
		req.Header.Set("X-Api-Key", c.APIKey)
	}
	if req.Header.Get("Anthropic-Version") == "" {
		req.Header.Set("Anthropic-Version", "2023-06-01")
	}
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
func applyHeaders(req *http.Request, headers []map[string]string) {
	for _, h := range headers {
		for k, v := range h {
			req.Header.Set(k, v)
		}
	}
}
