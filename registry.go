package main

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

type ProviderConfig struct {
	Name      string          `json:"name"`
	APIType   string          `json:"api_type"` // "openai" or "anthropic"
	BaseURL   string          `json:"base_url"`
	APIKey    string          `json:"api_key"` // 单账号兼容字段；有 accounts 时忽略
	Accounts  []AccountConfig `json:"accounts,omitempty"`
	Enabled   *bool           `json:"enabled,omitempty"` // nil = 启用
	TimeoutMs int             `json:"timeout_ms"`
	Models    []ModelConfig   `json:"models"`
}

// AccountConfig 是同一厂商下的一个接入账号（一组独立 key）。
// 账号级路由：按权重轮询；失败（鉴权/限流/5xx/网络）自动切换下一个账号。
type AccountConfig struct {
	Name    string `json:"name"`
	APIKey  string `json:"api_key"`
	Weight  int    `json:"weight"`            // 默认 1
	Enabled *bool  `json:"enabled,omitempty"` // nil = enabled
}

type ModelConfig struct {
	Name       string  `json:"name"`
	Display    string  `json:"display"`
	Quality    float64 `json:"quality"`
	Cost       float64 `json:"cost"`
	LatencyMs  int     `json:"latency_ms"`
	MaxContext int     `json:"max_context"`
	Enabled    *bool   `json:"enabled,omitempty"` // nil = 启用
}

// isEnabled 判断可选启用标志（nil = 启用）。
func isEnabled(flag *bool) bool {
	return flag == nil || *flag
}

// boolPtr 返回布尔指针（写配置时用）。
func boolPtr(v bool) *bool { return &v }

type RoutingConfig struct {
	PreferenceOrder []string `json:"preference_order"`
	FallbackChain   []string `json:"fallback_chain"`
	// Strategy: "priority" (默认, 严格按 preference_order) 或
	// "round_robin" (多厂商轮询起点, 负载均衡)
	Strategy string `json:"strategy,omitempty"`
	// Preference: 智能选型偏好，未指定模型时生效
	// quality (默认, 质量优先) | cost (成本优先) | balanced (加权)
	Preference string `json:"preference,omitempty"`
}

// 智能选型偏好
const (
	prefQuality  = "quality"
	prefCost     = "cost"
	prefBalanced = "balanced"
)

type ModelView struct {
	Provider   string  `json:"provider"`
	Name       string  `json:"name"`
	Display    string  `json:"display"`
	Quality    float64 `json:"quality"`
	Cost       float64 `json:"cost"`
	LatencyMs  int     `json:"latency_ms"`
	MaxContext int     `json:"max_context"`
}

type ModelRegistry struct {
	mu          sync.RWMutex
	PlatformKey string // 平台鉴权 key（客户端→网关）；空表示不鉴权
	Providers   map[string]*ProviderConfig
	Clients     map[string]ProviderClient
	Routing     RoutingConfig
	configPath  string

	// 运行时路由状态（不持久化）；由 stateMu 保护
	stateMu   sync.Mutex
	rr        map[string]*uint64              // 厂商级/账号级轮询计数器
	rrRouting *uint64                         // 厂商轮询起点计数器
	cooldown  map[string]map[string]time.Time // provider -> account -> 冷却截止
}

func LoadRegistry(path string) (*ModelRegistry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	reg := &ModelRegistry{
		PlatformKey: cfg.APIKey,
		Providers:   make(map[string]*ProviderConfig, len(cfg.Providers)),
		Clients:     make(map[string]ProviderClient),
		Routing:     cfg.Routing,
		configPath:  path,
		rr:          map[string]*uint64{},
		rrRouting:   new(uint64),
		cooldown:    map[string]map[string]time.Time{},
	}
	for _, p := range cfg.Providers {
		reg.Providers[p.Name] = &p
		reg.Clients[p.Name] = NewProviderClient(p.APIType, p.BaseURL, p.TimeoutMs)
	}
	return reg, nil
}

func DefaultRegistryPath() string {
	if p := os.Getenv("AI_GATEWAY_CONFIG"); p != "" {
		return p
	}
	return "config.json"
}
