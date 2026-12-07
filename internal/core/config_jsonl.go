package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Legacy JSON Lines reader.
//
// config.jsonl was a short-lived experiment: the config is a nested, reference-based
// document that is always rewritten as a whole, so JSON Lines brought no benefit.
// The parser stays only to convert an existing config.jsonl back to config.json.

type jsonlType struct {
	Type string `json:"type"`
}

type jsonlMeta struct {
	Type     string `json:"type"`
	APIKey   string `json:"api_key,omitempty"`
	Language string `json:"language,omitempty"`
}

type jsonlRouting struct {
	Type string `json:"type"`
	RoutingConfig
}

type jsonlProvider struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	APIType   string `json:"api_type,omitempty"`
	BaseURL   string `json:"base_url,omitempty"`
	APIKey    string `json:"api_key,omitempty"`
	TimeoutMs int    `json:"timeout_ms,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

type jsonlAccount struct {
	Type     string `json:"type"`
	Provider string `json:"provider"`
	Name     string `json:"name,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
	Weight   int    `json:"weight,omitempty"`
	Enabled  *bool  `json:"enabled,omitempty"`
}

type jsonlModel struct {
	Type       string  `json:"type"`
	Provider   string  `json:"provider"`
	Name       string  `json:"name"`
	Display    string  `json:"display,omitempty"`
	Quality    float64 `json:"quality,omitempty"`
	Cost       float64 `json:"cost,omitempty"`
	LatencyMs  int     `json:"latency_ms,omitempty"`
	MaxContext int     `json:"max_context,omitempty"`
	Enabled    *bool   `json:"enabled,omitempty"`
}

// parseConfigData accepts either JSON Lines (current format) or a single JSON
// object (legacy config.json), so old files keep working.
func parseConfigData(data []byte) (configFile, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return configFile{}, nil
	}
	if trimmed[0] == '{' {
		// A single object is the legacy format only when it carries config keys;
		// otherwise it is a one-line JSONL file and must be validated record by record.
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &probe); err == nil {
			if _, ok := probe["providers"]; ok {
				var cf configFile
				if err := json.Unmarshal(trimmed, &cf); err == nil {
					return cf, nil
				}
			}
			if _, ok := probe["api_key"]; ok {
				var cf configFile
				if err := json.Unmarshal(trimmed, &cf); err == nil {
					return cf, nil
				}
			}
			if _, ok := probe["routing"]; ok {
				var cf configFile
				if err := json.Unmarshal(trimmed, &cf); err == nil {
					return cf, nil
				}
			}
		}
	}
	return parseConfigJSONL(trimmed)
}

func parseConfigJSONL(data []byte) (configFile, error) {
	cf := configFile{Providers: []ProviderConfig{}}
	providers := map[string]*ProviderConfig{}
	order := []string{}

	for i, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		var head jsonlType
		if err := json.Unmarshal([]byte(line), &head); err != nil {
			return cf, fmt.Errorf("line %d: %v", i+1, err)
		}
		switch head.Type {
		case "meta":
			var m jsonlMeta
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				return cf, fmt.Errorf("line %d: %v", i+1, err)
			}
			cf.APIKey = m.APIKey
			cf.Language = m.Language
		case "routing":
			var rt jsonlRouting
			if err := json.Unmarshal([]byte(line), &rt); err != nil {
				return cf, fmt.Errorf("line %d: %v", i+1, err)
			}
			cf.Routing = rt.RoutingConfig
		case "provider":
			var p jsonlProvider
			if err := json.Unmarshal([]byte(line), &p); err != nil {
				return cf, fmt.Errorf("line %d: %v", i+1, err)
			}
			if p.Name == "" {
				return cf, fmt.Errorf("line %d: provider needs a name", i+1)
			}
			if _, ok := providers[p.Name]; !ok {
				providers[p.Name] = &ProviderConfig{Name: p.Name, Models: []ModelConfig{}}
				order = append(order, p.Name)
			}
			pc := providers[p.Name]
			pc.APIType = p.APIType
			pc.BaseURL = p.BaseURL
			pc.APIKey = p.APIKey
			pc.TimeoutMs = p.TimeoutMs
			pc.Enabled = p.Enabled
		case "account":
			var a jsonlAccount
			if err := json.Unmarshal([]byte(line), &a); err != nil {
				return cf, fmt.Errorf("line %d: %v", i+1, err)
			}
			pc, ok := providers[a.Provider]
			if !ok {
				return cf, fmt.Errorf("line %d: account for unknown provider %q", i+1, a.Provider)
			}
			pc.Accounts = append(pc.Accounts, AccountConfig{Name: a.Name, APIKey: a.APIKey, Weight: a.Weight, Enabled: a.Enabled})
		case "model":
			var m jsonlModel
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				return cf, fmt.Errorf("line %d: %v", i+1, err)
			}
			pc, ok := providers[m.Provider]
			if !ok {
				return cf, fmt.Errorf("line %d: model for unknown provider %q", i+1, m.Provider)
			}
			pc.Models = append(pc.Models, ModelConfig{
				Name: m.Name, Display: m.Display, Quality: m.Quality, Cost: m.Cost,
				LatencyMs: m.LatencyMs, MaxContext: m.MaxContext, Enabled: m.Enabled,
			})
		default:
			return cf, fmt.Errorf("line %d: unknown record type %q", i+1, head.Type)
		}
	}

	for _, name := range order {
		cf.Providers = append(cf.Providers, *providers[name])
	}
	return cf, nil
}
