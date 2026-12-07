package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type configFile struct {
	APIKey    string           `json:"api_key,omitempty"`  // platform auth key (client -> gateway)
	Language  string           `json:"language,omitempty"` // UI / CLI language: zh | en (empty = follow system)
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

// marshalConfig renders the config as indented JSON (two spaces) with a trailing
// newline, so hand edits and diffs stay readable.
func marshalConfig(cf configFile) ([]byte, error) {
	out, err := json.MarshalIndent(cf, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func writeConfigAtomic(path string, data []byte) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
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
	data, err := marshalConfig(cf)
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
	var legacy struct {
		Routing struct {
			PreferenceOrder []string `json:"preference_order"`
		} `json:"routing"`
	}
	_ = json.Unmarshal(data, &legacy)
	r.providerOrder = mergeProviderOrder(c.Providers, legacy.Routing.PreferenceOrder)
	r.Providers = make(map[string]*ProviderConfig, len(c.Providers))
	for _, p := range c.Providers {
		r.Providers[p.Name] = &p
	}
	r.PlatformKey = c.APIKey
	r.Language = c.Language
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
	fillModelSpecs(r.Providers)
	r.Clients = make(map[string]ProviderClient)
	for name, p := range r.Providers {
		r.Clients[name] = NewProviderClient(p.APIType, p.BaseURL, p.TimeoutMs)
	}
}

func GetConfig() ([]byte, error) {
	reg := CurrentRegistry()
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
	reg := CurrentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	var cf configFile
	if err := json.Unmarshal(body, &cf); err != nil {
		return err
	}
	// unmasking: a client submitting "***" means keep the on-disk value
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
	data, err := marshalConfig(cf)
	if err != nil {
		return err
	}
	if err := writeConfigAtomic(reg.configPath, data); err != nil {
		return err
	}
	reg.refresh()
	return nil
}

// keyMask masks an API key in API responses; in a config PUT it means "keep the existing value".
const keyMask = "***"

func maskKey(k string) string {
	if k == "" {
		return ""
	}
	return keyMask
}

func configToFile(reg *ModelRegistry) configFile {
	cf := configFile{Language: reg.Language, Providers: []ProviderConfig{}, Routing: reg.Routing}
	cf.APIKey = maskKey(reg.PlatformKey)
	// Provider priority IS the array order, so write providerOrder first; anything missing from it
	// (e.g. a provider added behind our back) is appended in name order instead of being dropped.
	names := make([]string, 0, len(reg.Providers))
	seen := make(map[string]bool, len(reg.Providers))
	for _, name := range reg.providerOrder {
		if _, ok := reg.Providers[name]; ok && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	rest := make([]string, 0, len(reg.Providers))
	for name := range reg.Providers {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	names = append(names, rest...)
	for _, name := range names {
		p := reg.Providers[name]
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
	reg := CurrentRegistry()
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
				Provider:      p.Name,
				Name:          m.Name,
				Display:       m.Display,
				Quality:       m.Quality,
				Cost:          m.Cost,
				LatencyMs:     m.LatencyMs,
				MaxContext:    m.MaxContext,
				MaxOutput:     m.MaxOutput,
				SupportsImage: m.SupportsImage,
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
	reg := CurrentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	if p.Name == "" {
		return &BadRequestError{Message: "provider name is required"}
	}
	cf := reg.fileConfig()
	for _, existing := range cf.Providers {
		if existing.Name == p.Name {
			return &BadRequestError{Message: "provider already exists: " + p.Name}
		}
	}
	cf.Providers = append(cf.Providers, p)
	return reg.fileSave(cf)
}

func DeleteProvider(name string) error {
	reg := CurrentRegistry()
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

type ModelAddRequest struct {
	Provider string      `json:"provider"`
	Model    ModelConfig `json:"model"`
}

func AddModel(req ModelAddRequest) error {
	reg := CurrentRegistry()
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
	m := req.Model
	if strings.TrimSpace(m.Name) == "" {
		return &BadRequestError{"model name is required"}
	}
	for _, existing := range cf.Providers[idx].Models {
		if existing.Name == m.Name {
			return &BadRequestError{"model already exists: " + m.Name}
		}
	}
	normalizeModel(&m)
	cf.Providers[idx].Models = append(cf.Providers[idx].Models, m)
	return reg.fileSave(cf)
}

func DeleteModel(provider, model string) error {
	reg := CurrentRegistry()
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
