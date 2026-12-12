package core

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/eomecon/xylem/internal/fsx"
)

type configFile struct {
	APIKey    string           `json:"api_key,omitempty"`  // platform auth key (client -> gateway)
	Language  string           `json:"language,omitempty"` // UI / CLI language: zh | en (empty = follow system)
	Providers []ProviderConfig `json:"providers"`
	Routing   RoutingConfig    `json:"routing"`
	Storage   StorageConfig    `json:"storage,omitempty"`
	Cache     CacheConfig      `json:"cache,omitempty"`
}

// CacheConfig is the `cache` section of config.json: how the gateway treats upstream prefix caching
// (see docs/design/prompt-caching.md). Every field is optional and the zero value means "behave as
// before this section existed": mode auto only mirrors what the client already marked.
type CacheConfig struct {
	// Mode is auto (default) | passthrough | off. See NormalizeCacheMode.
	Mode string `json:"mode,omitempty"`
	// TTL is 5m | 1h | empty (= the upstream's own default). It is the lifetime
	// asked for on the markers the gateway emits.
	TTL string `json:"ttl,omitempty"`
}

// StorageConfig 是 config.json 的 storage 段：运行时状态的可查询投影。
// 凭据不在这里 —— 配置文件会被备份、会被 GET /api/config 返回、会被贴进 issue，
// 敏感值只从环境变量（XYLEM_SURREAL_USER / XYLEM_SURREAL_PASS）读。
type StorageConfig struct {
	SurrealDB SurrealDBConfig `json:"surrealdb,omitempty"`
}

// SurrealDBConfig 是 SurrealDB 投影的连接与行为参数。Enable 默认 false：
// 升级到这个版本的机器行为完全不变，要开的人自己开。
type SurrealDBConfig struct {
	Enable          bool   `json:"enable"`
	Endpoint        string `json:"endpoint,omitempty"`
	Namespace       string `json:"namespace,omitempty"`
	Database        string `json:"database,omitempty"`
	AllowRawSQL     bool   `json:"allow_raw_sql,omitempty"`
	BatchSize       int    `json:"batch_size,omitempty"`
	FlushIntervalMs int    `json:"flush_interval_ms,omitempty"`
	RetentionDays   int    `json:"retention_days,omitempty"`
	SweepIntervalMs int    `json:"sweep_interval_ms,omitempty"`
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
	return fsx.WriteFileAtomic(path, data, 0o600)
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
	r.pushRemote(data)
	return nil
}

// StorageConfig 返回 storage 段的快照。锁内拷贝，调用方拿到的不会随保存变化。
func (r *ModelRegistry) StorageConfig() StorageConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.Storage
}

// CacheConfig 返回 cache 段的快照（同上：锁内拷贝）。
func (r *ModelRegistry) CacheConfig() CacheConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.Cache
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
	r.Storage = c.Storage
	r.Cache = c.Cache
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
	reg.pushRemote(data)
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
	cf := configFile{Language: reg.Language, Providers: []ProviderConfig{}, Routing: reg.Routing, Storage: reg.Storage, Cache: reg.Cache}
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

// UpdateProvider replaces a provider's configuration entirely. If the name
// changes (p.Name != oldName), the old entry is removed and the new one is
// inserted in its place; otherwise the existing entry is overwritten.
func UpdateProvider(oldName string, p ProviderConfig) error {
	reg := CurrentRegistry()
	if reg == nil {
		return errors.New("model registry is not configured")
	}
	if p.Name == "" {
		return &BadRequestError{Message: "provider name is required"}
	}
	cf := reg.fileConfig()
	idx := -1
	for i, existing := range cf.Providers {
		if existing.Name == oldName {
			idx = i
			break
		}
	}
	if idx < 0 {
		return &NotFoundError{"provider not found: " + oldName}
	}
	// If the name changed, make sure the new name doesn't collide with another provider.
	if p.Name != oldName {
		for i, existing := range cf.Providers {
			if i != idx && existing.Name == p.Name {
				return &BadRequestError{Message: "provider already exists: " + p.Name}
			}
		}
	}
	cf.Providers[idx] = p
	return reg.fileSave(cf)
}

// TestProviderResult is the outcome of a provider connectivity test.
type TestProviderResult struct {
	OK      bool   `json:"ok"`
	Model   string `json:"model,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// TestProvider sends a minimal request to the named provider to verify
// connectivity. It does NOT update health or cooldown statistics, so a test
// failure does not affect routing.
func TestProvider(name string) (*TestProviderResult, error) {
	reg := CurrentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	reg.mu.RLock()
	p, ok := reg.Providers[name]
	if !ok {
		reg.mu.RUnlock()
		return nil, &NotFoundError{"provider not found: " + name}
	}
	if len(p.Models) == 0 {
		reg.mu.RUnlock()
		return nil, &BadRequestError{Message: "provider has no models"}
	}
	// Pick the first enabled model.
	modelName := ""
	for _, m := range p.Models {
		if m.Enabled == nil || *m.Enabled {
			modelName = m.Name
			break
		}
	}
	if modelName == "" {
		reg.mu.RUnlock()
		return nil, &BadRequestError{Message: "provider has no enabled models"}
	}
	client := reg.Clients[name]
	accounts := p.Accounts
	apiKey := p.APIKey
	reg.mu.RUnlock()

	// Build a minimal test request.
	req := &ChatRequest{
		Model:     modelName,
		Messages:  []Message{{Role: "user", Content: "hi"}},
		MaxTokens: 5,
		Stream:    false,
	}

	// Try the primary key first, then accounts.
	var lastErr error
	keys := []string{apiKey}
	for _, acc := range accounts {
		if acc.Enabled != nil && !*acc.Enabled {
			continue
		}
		keys = append(keys, acc.APIKey)
	}
	for _, k := range keys {
		_, err := chatVia(client, modelName, req, k)
		if err == nil {
			return &TestProviderResult{OK: true, Model: modelName, Message: "connection successful"}, nil
		}
		lastErr = err
	}
	errMsg := "unknown error"
	if lastErr != nil {
		errMsg = lastErr.Error()
	}
	return &TestProviderResult{OK: false, Model: modelName, Error: errMsg}, nil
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
