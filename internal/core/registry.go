package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/eomecon/xylem/internal/fsx"
	"github.com/eomecon/xylem/internal/modelspec"
)

type ProviderConfig struct {
	Name      string          `json:"name"`
	APIType   string          `json:"api_type"` // "openai" or "anthropic"
	BaseURL   string          `json:"base_url"`
	APIKey    string          `json:"api_key"` // single-account compatibility field; ignored when accounts is set
	Accounts  []AccountConfig `json:"accounts,omitempty"`
	Enabled   *bool           `json:"enabled,omitempty"` // nil = enabled
	TimeoutMs int             `json:"timeout_ms"`
	Models    []ModelConfig   `json:"models"`
	// DailyTokenLimit / MonthlyTokenLimit are optional, ESTIMATED allowances for the whole
	// provider (tokens in + out, summed over its models). No vendor exposes a balance API, so
	// this is counted from the gateway's own ledger, not read from the provider. 0 = no limit.
	DailyTokenLimit   int64 `json:"daily_token_limit,omitempty"`
	MonthlyTokenLimit int64 `json:"monthly_token_limit,omitempty"`
}

// AccountConfig is one account under a provider (one independent key).
// Account-level routing: weighted round-robin; on failure (auth/rate limit/5xx/network) switch to the next account.
type AccountConfig struct {
	Name    string `json:"name"`
	APIKey  string `json:"api_key"`
	Weight  int    `json:"weight"`            // default 1
	Enabled *bool  `json:"enabled,omitempty"` // nil = enabled
}

type ModelConfig struct {
	Name          string  `json:"name"`
	Display       string  `json:"display"`
	Quality       float64 `json:"quality"`
	Cost          float64 `json:"cost"`
	LatencyMs     int     `json:"latency_ms"`
	MaxContext    int     `json:"max_context"`
	MaxOutput     int     `json:"max_output,omitempty"`
	SupportsImage *bool   `json:"supports_image,omitempty"` // nil = unknown, filled from the model table
	Enabled       *bool   `json:"enabled,omitempty"`        // nil = enabled
	// DailyTokenLimit / MonthlyTokenLimit are optional, ESTIMATED allowances for this model,
	// counted from the gateway's ledger (see ProviderConfig). 0 = no limit.
	DailyTokenLimit   int64 `json:"daily_token_limit,omitempty"`
	MonthlyTokenLimit int64 `json:"monthly_token_limit,omitempty"`
}

// isEnabled evaluates an optional enabled flag (nil = enabled).
func isEnabled(flag *bool) bool {
	return flag == nil || *flag
}

// fillModelSpecs stamps missing per-model limits from the model table, so
// registering a model only needs a provider and a name: nobody has to hunt for
// the window/output/image numbers, and a new model arrives with `xylem models sync`
// instead of a rebuild. Values already in the config are never overwritten.
func fillModelSpecs(providers map[string]*ProviderConfig) {
	for _, p := range providers {
		for i := range p.Models {
			fillModelSpec(&p.Models[i])
		}
	}
}

// fillModelSpec stamps one model from the table (see fillModelSpecs).
func fillModelSpec(m *ModelConfig) {
	spec, ok := modelspec.Lookup(m.Name)
	if !ok {
		return
	}
	if m.Display == "" {
		m.Display = spec.Display
	}
	if m.MaxContext <= 0 {
		m.MaxContext = spec.Input
	}
	if m.MaxOutput <= 0 {
		m.MaxOutput = spec.Output
	}
	if m.SupportsImage == nil {
		v := spec.Image
		m.SupportsImage = &v
	}
}

// Routing weights the console does not ask for anymore; a model added by name
// alone still needs a mid quality/cost/latency, not zeros that would make it
// look free and fastest to the router.
const (
	defaultModelQuality   = 0.5
	defaultModelCost      = 0.01
	defaultModelLatencyMs = 500
)

// normalizeModel fills the routing defaults and the table values a model added
// by name alone is missing.
func normalizeModel(m *ModelConfig) {
	if m.Quality == 0 {
		m.Quality = defaultModelQuality
	}
	if m.Cost == 0 {
		m.Cost = defaultModelCost
	}
	if m.LatencyMs == 0 {
		m.LatencyMs = defaultModelLatencyMs
	}
	fillModelSpec(m)
}

// boolPtr returns a bool pointer (used when writing config).
func boolPtr(v bool) *bool { return &v }

// RoutingConfig holds optional overrides for intent-based scheduling. Provider priority is the
// order of the providers array in the config file (edited on the console's provider page), and
// failover walks that same order — there is no separate fallback chain or strategy knob any more.
type RoutingConfig struct {
	// Intent overrides the built-in per-intent weights, keyed by chat/code/reasoning/long.
	// Zero fields keep their defaults; see defaultIntentPolicy.
	Intent map[string]IntentPolicyConfig `json:"intent,omitempty"`
	// Cooldown configures the model-level cooldown behavior.
	// Zero fields keep their defaults; see CooldownConfig.
	Cooldown *CooldownConfig `json:"cooldown,omitempty"`
	// Fallback bounds how often one request may move to another upstream after a retryable
	// failure. Omitted = 2 (see defaultMaxReroutes).
	Fallback *FallbackConfig `json:"fallback,omitempty"`
	// RouterModel is reserved for a future model-based router. /api/route is
	// deterministic today (see internal/httpapi/toolkit_rank.go) and reads neither
	// this field nor RouterProvider, so setting them changes nothing yet.
	RouterModel string `json:"router_model,omitempty"`
	// RouterProvider is the provider that would serve RouterModel. See RouterModel.
	RouterProvider string `json:"router_provider,omitempty"`
}

// IntentPolicyConfig is the config-file shape of one intent's trade-off.
type IntentPolicyConfig struct {
	QualityBand   float64 `json:"quality_band,omitempty"`
	MinContext    int     `json:"min_context,omitempty"`
	CostWeight    float64 `json:"cost_weight,omitempty"`
	LatencyWeight float64 `json:"latency_weight,omitempty"`
}

type ModelView struct {
	Provider      string  `json:"provider"`
	Name          string  `json:"name"`
	Display       string  `json:"display"`
	Quality       float64 `json:"quality"`
	Cost          float64 `json:"cost"`
	LatencyMs     int     `json:"latency_ms"`
	MaxContext    int     `json:"max_context"`
	MaxOutput     int     `json:"max_output,omitempty"`
	SupportsImage *bool   `json:"supports_image,omitempty"`
}

type ModelRegistry struct {
	mu          sync.RWMutex
	PlatformKey string // platform auth key (client -> gateway); empty means no auth
	Language    string // language from config (zh / en); empty means follow system
	Providers   map[string]*ProviderConfig
	Clients     map[string]ProviderClient
	Routing     RoutingConfig
	Storage     StorageConfig    // storage.surrealdb 段；凭据不在其中，只从环境变量读
	Trajectory  TrajectoryConfig // trajectory 段：执行轨迹沉淀，默认关闭
	Knowledge   KnowledgeConfig  // knowledge 段：历史修复查询与主动注入
	remote      ConfigStore      // nil = file-only；DB 可用时 config 以它为准
	configPath  string

	// providerOrder is the priority order (and failover order) of providers, mirrored from the
	// providers array in the config file so the map below keeps its lookup shape.
	providerOrder []string

	// runtime routing state (not persisted); guarded by stateMu
	stateMu        sync.RWMutex
	rr             map[string]*uint64              // provider-level and account-level round-robin counters
	rrRouting      *uint64                         // provider start-point counter
	cooldown       map[string]map[string]time.Time // provider -> account -> cooldown deadline
	healthStats    map[string]*HealthStats         // "provider/model" -> live health metrics
	modelCooldowns map[string]*modelCooldown       // "provider/model" -> model-level cooldown state
}

// mergeProviderOrder builds the priority order: providers array order first, with a legacy
// routing.preference_order (the pre-1.1 console) hoisted in front of it when the file still has one.
func mergeProviderOrder(providers []ProviderConfig, legacy []string) []string {
	exists := make(map[string]bool, len(providers))
	for _, p := range providers {
		exists[p.Name] = true
	}
	order := make([]string, 0, len(providers))
	seen := make(map[string]bool, len(providers))
	add := func(name string) {
		if name == "" || seen[name] || !exists[name] {
			return
		}
		seen[name] = true
		order = append(order, name)
	}
	for _, name := range legacy {
		add(name)
	}
	for _, p := range providers {
		add(p.Name)
	}
	return order
}

// NewEmptyRegistry returns a writable registry with no providers, bound to path.
// A fresh install has no config file, so CurrentRegistry needs a registry whose
// configPath is set — otherwise the first "add provider" from the console fails
// with `rename .tmp: no such file or directory`.
func NewEmptyRegistry(path string) *ModelRegistry {
	return &ModelRegistry{
		Providers:      map[string]*ProviderConfig{},
		Clients:        map[string]ProviderClient{},
		configPath:     path,
		rr:             map[string]*uint64{},
		rrRouting:      new(uint64),
		cooldown:       map[string]map[string]time.Time{},
		healthStats:    map[string]*HealthStats{},
		modelCooldowns: map[string]*modelCooldown{},
	}
}

// preserveUnreadable copies a config file that failed to load to
// config.json.broken-<unix>, so the next successful save cannot silently replace
// providers that were in a file we could not parse.
func preserveUnreadable(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nil // nothing to preserve (already gone)
	}
	bak := fmt.Sprintf("%s.broken-%d", path, time.Now().Unix())
	if err := os.WriteFile(bak, data, 0o600); err != nil {
		return "", err
	}
	return bak, nil
}

func LoadRegistry(path string) (*ModelRegistry, error) {
	MigrateLegacyConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg configFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	// Legacy files carried provider priority in routing.preference_order; honour it once, then the
	// providers array order takes over (and the next save drops the old field).
	var legacy struct {
		Routing struct {
			PreferenceOrder []string `json:"preference_order"`
		} `json:"routing"`
	}
	_ = json.Unmarshal(data, &legacy)
	reg := &ModelRegistry{
		PlatformKey:    cfg.APIKey,
		Language:       cfg.Language,
		Providers:      make(map[string]*ProviderConfig, len(cfg.Providers)),
		Clients:        make(map[string]ProviderClient),
		Routing:        cfg.Routing,
		Storage:        cfg.Storage,
		Trajectory:     cfg.Trajectory,
		Knowledge:      cfg.Knowledge,
		configPath:     path,
		providerOrder:  mergeProviderOrder(cfg.Providers, legacy.Routing.PreferenceOrder),
		rr:             map[string]*uint64{},
		rrRouting:      new(uint64),
		cooldown:       map[string]map[string]time.Time{},
		healthStats:    map[string]*HealthStats{},
		modelCooldowns: map[string]*modelCooldown{},
	}
	for _, p := range cfg.Providers {
		reg.Providers[p.Name] = &p
		reg.Clients[p.Name] = NewProviderClient(p.APIType, p.BaseURL, p.TimeoutMs)
	}
	fillModelSpecs(reg.Providers)
	reg.loadCooldowns()
	return reg, nil
}

// ConfigDir returns the directory holding runtime state (config.json,
// stats.jsonl, cooldown.json, credentials). Mode 0700.
//
// Resolution order matters for containers: su-exec / setuid drops into a uid
// that has no passwd entry, which makes HOME "/" and would send config writes
// to the filesystem root (that is how a copy once landed in the repo's cwd).
// An explicit XYLEM_CONFIG_DIR wins, so the compose stack pins the mount path
// and never depends on HOME semantics. XYLEM_HOME is the user's explicit data
// directory (e.g. ~/.xylem-verify for isolation), so it beats UserHomeDir().
func ConfigDir() string {
	if d := strings.TrimSpace(os.Getenv("XYLEM_CONFIG_DIR")); d != "" {
		return d
	}
	if d := strings.TrimSpace(os.Getenv("XYLEM_HOME")); d != "" {
		return d
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		return filepath.Join(home, ".xylem")
	}
	return ".xylem"
}

// DefaultRegistryPath precedence: AI_GATEWAY_CONFIG > ~/.xylem/config.json.
func DefaultRegistryPath() string {
	if p := os.Getenv("AI_GATEWAY_CONFIG"); p != "" {
		return p
	}
	return filepath.Join(ConfigDir(), "config.json")
}

// StatsPath returns the JSONL file used for persisted request statistics.
func StatsPath() string {
	if p := os.Getenv("XYLEM_STATS"); p != "" {
		return p
	}
	return filepath.Join(ConfigDir(), "stats.jsonl")
}

// MigrateLegacyConfig brings older config layouts to ~/.xylem/config.json.
// Candidates, in order:
//  1. ~/.xylem/config.jsonl (short-lived JSONL experiment) - converted back to JSON
//  2. repo-root config.json (legacy location) - copied as-is
//
// Only applies to the default path and only when the target is absent; returns
// the target path ("" if nothing migrated). The source file is kept.
func MigrateLegacyConfig() string {
	dst := DefaultRegistryPath()
	if _, err := os.Stat(dst); err == nil {
		return ""
	}
	if data, err := os.ReadFile(filepath.Join(ConfigDir(), "config.jsonl")); err == nil {
		cf, perr := parseConfigJSONL(data)
		if perr == nil {
			if out, merr := marshalConfig(cf); merr == nil {
				if err := fsx.WriteFileAtomic(dst, out, 0o600); err == nil {
					return dst
				}
			}
		}
	}
	legacy := "config.json"
	data, err := os.ReadFile(legacy)
	if err != nil {
		return ""
	}
	if err := fsx.WriteFileAtomic(dst, data, 0o600); err != nil {
		return ""
	}
	return dst
}

// SetLanguage rewrites the config with the given language, keeping everything else.
func SetLanguage(path, lang string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cf configFile
	if err := json.Unmarshal(data, &cf); err != nil {
		return err
	}
	cf.Language = lang
	out, err := marshalConfig(cf)
	if err != nil {
		return err
	}
	return writeConfigAtomic(path, out)
}
