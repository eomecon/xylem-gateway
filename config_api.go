package main

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"time"
)

type configFile struct {
	APIKey    string           `json:"api_key,omitempty"` // 平台鉴权 key（客户端→网关）
	Providers []ProviderConfig `json:"providers"`
	Routing   RoutingConfig    `json:"routing"`
}

type ProviderView struct {
	Name      string      `json:"name"`
	APIType   string      `json:"api_type"`
	BaseURL   string      `json:"base_url"`
	TimeoutMs int         `json:"timeout_ms"`
	Models    []ModelView `json:"models"`
}

func writeConfigAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (r *ModelRegistry) fileConfig() configFile {
	data, err := os.ReadFile(r.configPath)
	if err != nil {
		return configFile{}
	}
	var c configFile
	if err := json.Unmarshal(data, &c); err != nil {
		return configFile{}
	}
	return c
}

func (r *ModelRegistry) fileSave(cf configFile) error {
	data, err := json.Marshal(cf)
	if err != nil {
		return err
	}
	if err := writeConfigAtomic(r.configPath, data); err != nil {
		return err
	}
	r.refresh()
	return nil
}

func (r *ModelRegistry) refresh() {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := os.ReadFile(r.configPath)
	if err != nil {
		return
	}
	var c configFile
	if err := json.Unmarshal(data, &c); err != nil {
		return
	}
	r.Providers = make(map[string]*ProviderConfig, len(c.Providers))
	for _, p := range c.Providers {
		r.Providers[p.Name] = &p
	}
	r.PlatformKey = c.APIKey
	r.Routing = c.Routing
	if r.rr == nil {
		r.rr = map[string]*uint64{}
	}
	if r.rrRouting == nil {
		r.rrRouting = new(uint64)
	}
	if r.cooldown == nil {
		r.cooldown = map[string]map[string]time.Time{}
	}
	r.Clients = make(map[string]ProviderClient)
	for name, p := range r.Providers {
		r.Clients[name] = NewProviderClient(p.APIType, p.BaseURL, p.TimeoutMs)
	}
}

func GetConfig() ([]byte, error) {
	reg := currentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	reg.mu.RLock()
	cf := configToFile(reg)
	reg.mu.RUnlock()
	data, err := json.Marshal(cf)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func SaveConfig(body []byte) error {
	reg := currentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	var cf configFile
	if err := json.Unmarshal(body, &cf); err != nil {
		return err
	}
	// 掩码还原：客户端提交 "***" 表示保留磁盘上的原值
	reg.mu.RLock()
	if cf.APIKey == keyMask {
		cf.APIKey = reg.PlatformKey
	}
	for i := range cf.Providers {
		prov := &cf.Providers[i]
		old, hasOld := reg.Providers[prov.Name]
		if prov.APIKey == keyMask && hasOld {
			prov.APIKey = old.APIKey
		}
		if len(prov.Accounts) > 0 && hasOld {
			oldKeys := map[string]string{}
			for _, a := range old.Accounts {
				oldKeys[a.Name] = a.APIKey
			}
			for j := range prov.Accounts {
				if prov.Accounts[j].APIKey == keyMask {
					if k, ok := oldKeys[prov.Accounts[j].Name]; ok {
						prov.Accounts[j].APIKey = k
					}
				}
			}
		}
	}
	reg.mu.RUnlock()
	data, err := json.Marshal(cf)
	if err != nil {
		return err
	}
	if err := writeConfigAtomic(reg.configPath, data); err != nil {
		return err
	}
	reg.refresh()
	return nil
}

// keyMask 是 API key 在 API 响应中的掩码；PUT 配置时表示"保留原值"。
const keyMask = "***"

func maskKey(k string) string {
	if k == "" {
		return ""
	}
	return keyMask
}

func configToFile(reg *ModelRegistry) configFile {
	cf := configFile{APIKey: maskKey(reg.PlatformKey), Providers: []ProviderConfig{}, Routing: reg.Routing}
	for _, p := range reg.Providers {
		cp := *p
		cp.APIKey = maskKey(cp.APIKey)
		if len(cp.Accounts) > 0 {
			accs := make([]AccountConfig, len(cp.Accounts))
			for i, a := range cp.Accounts {
				a.APIKey = maskKey(a.APIKey)
				accs[i] = a
			}
			cp.Accounts = accs
		}
		cf.Providers = append(cf.Providers, cp)
	}
	return cf
}

func ListProviders() ([]ProviderView, error) {
	reg := currentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	reg.mu.RLock()
	defer reg.mu.RUnlock()
	out := []ProviderView{}
	for _, p := range reg.Providers {
		out = append(out, ProviderView{
			Name:      p.Name,
			APIType:   p.APIType,
			BaseURL:   p.BaseURL,
			TimeoutMs: p.TimeoutMs,
			Models:    []ModelView{},
		})
		for _, m := range p.Models {
			out[len(out)-1].Models = append(out[len(out)-1].Models, ModelView{
				Provider:   p.Name,
				Name:       m.Name,
				Display:    m.Display,
				Quality:    m.Quality,
				Cost:       m.Cost,
				LatencyMs:  m.LatencyMs,
				MaxContext: m.MaxContext,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].APIType < out[j].APIType
	})
	return out, nil
}

func AddProvider(p ProviderConfig) error {
	reg := currentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	if p.Name == "" {
		return &BadRequestError{"provider name is required"}
	}
	cf := reg.fileConfig()
	for _, existing := range cf.Providers {
		if existing.Name == p.Name {
			return &BadRequestError{"provider already exists: " + p.Name}
		}
	}
	cf.Providers = append(cf.Providers, p)
	return reg.fileSave(cf)
}

func DeleteProvider(name string) error {
	reg := currentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	cf := reg.fileConfig()
	filtered := make([]ProviderConfig, 0, len(cf.Providers))
	found := false
	for _, p := range cf.Providers {
		if p.Name == name {
			found = true
			continue
		}
		filtered = append(filtered, p)
	}
	if !found {
		return &NotFoundError{"provider not found: " + name}
	}
	cf.Providers = filtered
	return reg.fileSave(cf)
}

type modelAddRequest struct {
	Provider string      `json:"provider"`
	Model    ModelConfig `json:"model"`
}

func AddModel(req modelAddRequest) error {
	reg := currentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	cf := reg.fileConfig()
	idx := -1
	for i, p := range cf.Providers {
		if p.Name == req.Provider {
			idx = i
			break
		}
	}
	if idx < 0 {
		return &NotFoundError{"provider not found: " + req.Provider}
	}
	cf.Providers[idx].Models = append(cf.Providers[idx].Models, req.Model)
	return reg.fileSave(cf)
}

func DeleteModel(provider, model string) error {
	reg := currentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	cf := reg.fileConfig()
	for i, p := range cf.Providers {
		if p.Name != provider {
			continue
		}
		for j, m := range p.Models {
			if m.Name == model {
				cf.Providers[i].Models = append(cf.Providers[i].Models[:j], cf.Providers[i].Models[j+1:]...)
				return reg.fileSave(cf)
			}
		}
	}
	return &NotFoundError{"model not found: provider=" + provider + " model=" + model}
}
