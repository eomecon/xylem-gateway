package main

import (
	"encoding/json"
	"os"
	"sync"
)

type ProviderConfig struct {
	Name      string        `json:"name"`
	APIType   string        `json:"api_type"` // "openai" or "anthropic"
	BaseURL   string        `json:"base_url"`
	APIKey    string        `json:"api_key"` // 可选；请求上游时作为默认鉴权（入站 key 优先）
	TimeoutMs int           `json:"timeout_ms"`
	Models    []ModelConfig `json:"models"`
}

type ModelConfig struct {
	Name       string  `json:"name"`
	Display    string  `json:"display"`
	Quality    float64 `json:"quality"`
	Cost       float64 `json:"cost"`
	LatencyMs  int     `json:"latency_ms"`
	MaxContext int     `json:"max_context"`
}

type RoutingConfig struct {
	PreferenceOrder []string `json:"preference_order"`
	FallbackChain   []string `json:"fallback_chain"`
}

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
	}
	for _, p := range cfg.Providers {
		reg.Providers[p.Name] = &p
		reg.Clients[p.Name] = NewProviderClient(p.APIType, p.BaseURL, p.TimeoutMs, p.APIKey)
	}
	return reg, nil
}

func DefaultRegistryPath() string {
	if p := os.Getenv("AI_GATEWAY_CONFIG"); p != "" {
		return p
	}
	return "config.json"
}
