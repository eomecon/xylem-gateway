package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"time"
)

var registry *ModelRegistry

func InitRegistry(reg *ModelRegistry) {
	registry = reg
}

func currentRegistry() *ModelRegistry {
	if registry == nil {
		reg, err := LoadRegistry(DefaultRegistryPath())
		if err != nil {
			panic(err)
		}
		registry = reg
	}
	return registry
}

func Health() map[string]string {
	return map[string]string{"status": "ok"}
}

func ListModels() ([]ModelView, error) {
	reg := currentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	views := []ModelView{}
	for name, p := range reg.Providers {
		if !isEnabled(p.Enabled) {
			continue
		}
		for _, m := range p.Models {
			if !isEnabled(m.Enabled) {
				continue
			}
			views = append(views, ModelView{
				Provider:   name,
				Name:       m.Name,
				Display:    m.Display,
				Quality:    m.Quality,
				Cost:       m.Cost,
				LatencyMs:  m.LatencyMs,
				MaxContext: m.MaxContext,
			})
		}
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Provider != views[j].Provider {
			return views[i].Provider < views[j].Provider
		}
		return views[i].Name < views[j].Name
	})
	return views, nil
}

func HandleChat(req *ChatRequest) (*ChatResponse, error) {
	start := time.Now()
	resp, err := handleChatInner(req)
	RecordRequest(req, resp, err, time.Since(start))
	return resp, err
}

func handleChatInner(req *ChatRequest) (*ChatResponse, error) {
	reg := currentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	if req == nil || len(req.Messages) == 0 {
		return nil, &BadRequestError{"messages is required"}
	}
	return reg.HandleWithFallback(req)
}

func (r *ModelRegistry) HandleWithFallback(req *ChatRequest) (*ChatResponse, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	candidates, err := r.Select(req, estimateContextLength(req))
	if err != nil {
		return nil, err
	}
	// 厂商尝试顺序: 指定厂商时只走该厂商；否则首选厂商（最佳模型）→ fallback 链（去重）
	providerFilter, _ := r.parseModelRef(req)
	order := []string{providerFilter}
	if providerFilter == "" {
		order = []string{candidates[0].Provider}
		seen := map[string]bool{order[0]: true}
		for _, n := range r.Routing.FallbackChain {
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			order = append(order, n)
		}
	}
	var lastErr error
	for _, name := range order {
		p, ok := r.Providers[name]
		if !ok {
			if lastErr == nil {
				lastErr = errors.New("provider not found: " + name)
			}
			continue
		}
		cand, cerr := r.modelFor(req, name, candidates)
		if cerr != nil {
			lastErr = cerr
			continue
		}
		client := r.Clients[name]
		accounts := r.accountOrder(p)
		if len(accounts) == 0 {
			// 未配置账号：不透传平台 key，仅保留入站会话头（本地 mock 等场景）
			resp, err := chatVia(client, cand.Model, req, "")
			if err == nil {
				attachRoute(resp, cand)
				return resp, nil
			}
			lastErr = err
			continue
		}
		// 账号级故障转移：某账号失败自动切下一个
		for _, acc := range accounts {
			resp, err := chatVia(client, cand.Model, req, acc.APIKey)
			if err == nil {
				r.markAccountSuccess(name, acc)
				attachRoute(resp, cand)
				return resp, nil
			}
			r.markAccountFailure(name, acc)
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("all providers failed")
	}
	return nil, lastErr
}

// chatVia 优先使用支持 tools 透传的客户端，其次退回普通 Chat。
func chatVia(client ProviderClient, model string, req *ChatRequest, apiKey string) (*ChatResponse, error) {
	if tc, ok := client.(ToolChatClient); ok {
		return tc.ChatWithTools(context.Background(), model, req, apiKey)
	}
	return client.Chat(context.Background(), model, req.Messages, req.MaxTokens, req.Temperature, req.Headers, apiKey)
}

// attachRoute 把实际命中的厂商/模型挂到响应上，供统计与排查使用。
func attachRoute(resp *ChatResponse, cand RouteDecision) {
	if resp == nil {
		return
	}
	c := cand
	resp.Route = &c
}

// modelFor 返回指定厂商本次请求使用的模型：优先复用已选候选，
// 否则取该厂商按偏好排名第一的模型（fallback 厂商允许换模型）。
func (r *ModelRegistry) modelFor(req *ChatRequest, provider string, candidates []RouteDecision) (RouteDecision, error) {
	for _, c := range candidates {
		if c.Provider == provider {
			cand := c
			return cand, nil
		}
	}
	p, ok := r.Providers[provider]
	if !ok || len(p.Models) == 0 {
		return RouteDecision{}, errors.New("provider has no models: " + provider)
	}
	preference := r.Routing.Preference
	if preference == "" {
		preference = prefQuality
	}
	ranked := rankModels(p, estimateContextLength(req), preference)
	if len(ranked) == 0 {
		return RouteDecision{}, errors.New("provider has no suitable models: " + provider)
	}
	m := ranked[0]
	return RouteDecision{
		Provider:  p.Name,
		Model:     m.Name,
		Display:   m.Display,
		Quality:   m.Quality,
		Cost:      m.Cost,
		LatencyMs: m.LatencyMs,
	}, nil
}

type GatewayError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func ErrorResponse(err error) map[string]any {
	code := "gateway_error"
	var nf *NotFoundError
	if errors.As(err, &nf) {
		code = "not_found"
	}
	var br *BadRequestError
	if errors.As(err, &br) {
		code = "bad_request"
	}
	return map[string]any{"error": GatewayError{Code: code, Message: err.Error()}}
}

func errStatus(err error) int {
	var nf *NotFoundError
	if errors.As(err, &nf) {
		return http.StatusNotFound
	}
	var br *BadRequestError
	if errors.As(err, &br) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// BadRequestError marks a client-side input error (HTTP 400).
type BadRequestError struct{ Message string }

func (e *BadRequestError) Error() string { return e.Message }

// NotFoundError marks a missing resource (HTTP 404).
type NotFoundError struct{ Message string }

func (e *NotFoundError) Error() string { return e.Message }

func badRequest(err error) map[string]any {
	return map[string]any{"error": GatewayError{Code: "bad_request", Message: err.Error()}}
}

// Unauthorized 返回 OpenAI 风格的 401 响应体。
func Unauthorized() map[string]any {
	return map[string]any{"error": GatewayError{Code: "unauthorized", Message: "invalid api key"}}
}

func decodeBody(r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

// authHeaders 是从入站请求提取的、可透传给上游厂商的请求头白名单。
// 包含鉴权头与 agent 会话头（opencode Go 需要 x-opencode-session 做路由/缓存优化）。
var authHeaders = []string{
	"Authorization", "X-Api-Key", "Anthropic-Version", "Anthropic-Beta",
	"X-Opencode-Session", "X-Claude-Code-Session-Id", "X-Claude-Session-Id",
}

// extractAuthHeaders 从入站请求提取鉴权/版本头，供透传给上游。
// 白名单方式：只透传 agent 客户端需要的头，不透传 Cookie 等敏感无关头。
func extractAuthHeaders(r *http.Request) map[string]string {
	if r == nil {
		return nil
	}
	out := map[string]string{}
	for _, h := range authHeaders {
		if v := r.Header.Get(h); v != "" {
			out[h] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Authorize 校验客户端请求是否携带正确的平台 key。
// 未配置平台 key 时不鉴权（兼容本地开发）；配置后支持
// Authorization: Bearer <key> 与 X-Api-Key: <key> 两种写法。
func Authorize(r *http.Request) bool {
	reg := currentRegistry()
	key := reg.PlatformKey
	if key == "" {
		return true
	}
	if r == nil {
		return false
	}
	if v := r.Header.Get("X-Api-Key"); v != "" && v == key {
		return true
	}
	if v := r.Header.Get("Authorization"); v != "" {
		if v == "Bearer "+key || v == key {
			return true
		}
	}
	return false
}
