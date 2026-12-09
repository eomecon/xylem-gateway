package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eomecon/xylem-gateway/internal/i18n"
)

// ModelInfo is one element of the gateway's GET /v1/models response. The gateway speaks the
// OpenAI shape (id/display_name/context_length) because agent CLIs probe that list to learn
// context windows; the older gateway-specific names are still decoded for pre-2.1 servers.
type ModelInfo struct {
	Provider   string  `json:"provider"`
	Name       string  `json:"name"`
	Display    string  `json:"display"`
	Quality    float64 `json:"quality"`
	Cost       float64 `json:"cost"`
	LatencyMs  int     `json:"latency_ms"`
	MaxContext int     `json:"max_context"`

	ID            string `json:"id"`
	DisplayName   string `json:"display_name"`
	ContextLength int    `json:"context_length"`
}

func (m ModelInfo) Ref() string { return m.Provider + "/" + m.Name }

type Gateway struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

func NewGateway(base, key string) *Gateway {
	return &Gateway{BaseURL: strings.TrimRight(base, "/"), APIKey: key, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (g *Gateway) request(method, path string) (*http.Request, error) {
	req, err := http.NewRequest(method, g.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "xylem-cli/0.1")
	if g.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+g.APIKey)
		req.Header.Set("X-Api-Key", g.APIKey)
	}
	return req, nil
}

func (g *Gateway) Health() error {
	req, err := g.request("GET", "/health")
	if err != nil {
		return err
	}
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return &ConnectError{BaseURL: g.BaseURL, Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf(i18n.T("gw.health_failed"), resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// ConnectError marks a transport-level failure (dial/timeout) as opposed to an
// HTTP-level rejection. The TUI uses it to offer the remote-gateway prompt:
// a 401/403 means the gateway is reachable but needs a key; a dial error means
// the gateway isn't there at all, so the user should type a different address.
type ConnectError struct {
	BaseURL string
	Err     error
}

func (e *ConnectError) Error() string {
	return fmt.Sprintf(i18n.T("gw.connect_failed"), e.BaseURL, e.Err)
}

func (e *ConnectError) Unwrap() error { return e.Err }

// NormalizeGatewayURL accepts user input like "host:10178", "http://host:10178",
// "host:10178/", or "http://host:10178/" and returns a clean base URL.
// Empty input returns the default.
func NormalizeGatewayURL(input string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return DefaultGatewayURL()
	}
	// Strip trailing slash
	s = strings.TrimRight(s, "/")
	// Add scheme if missing
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	return s
}

func (g *Gateway) Models() ([]ModelInfo, error) {
	req, err := g.request("GET", "/v1/models")
	if err != nil {
		return nil, err
	}
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf(i18n.T("gw.models_failed"), resp.StatusCode, strings.TrimSpace(string(body)))
	}
	// pre-2.1 gateway answers with a bare array; 2.1+ with the OpenAI list envelope.
	if trimmed := strings.TrimSpace(string(body)); strings.HasPrefix(trimmed, "[") {
		var legacy []ModelInfo
		if err := json.Unmarshal(body, &legacy); err != nil {
			return nil, err
		}
		return legacy, nil
	}
	var envelope struct {
		Data []ModelInfo `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	out := make([]ModelInfo, 0, len(envelope.Data))
	for _, m := range envelope.Data {
		// Smart selection is offered by the picker itself; listing the alias here would duplicate it.
		if m.Provider == "xylem-gateway" || m.ID == "auto" || m.ID == AutoAlias {
			continue
		}
		if m.Name == "" {
			m.Name = m.ID
		}
		if m.Display == "" {
			m.Display = m.DisplayName
		}
		if m.MaxContext == 0 {
			m.MaxContext = m.ContextLength
		}
		out = append(out, m)
	}
	return out, nil
}

// ---- gateway URL / platform key resolution ----

func DefaultGatewayURL() string {
	if v := strings.TrimSpace(os.Getenv("XYLEM_GATEWAY_URL")); v != "" {
		return v
	}
	return "http://127.0.0.1:10178"
}

func configCandidates() []string {
	var paths []string
	if v := strings.TrimSpace(os.Getenv("AI_GATEWAY_CONFIG")); v != "" {
		paths = append(paths, v)
	}
	// user-level config first, then the legacy in-repo config.json
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".xylem", "config.json"))
	}
	if wd, err := os.Getwd(); err == nil {
		for i := 0; i < 6; i++ {
			paths = append(paths, filepath.Join(wd, "config.json"))
			parent := filepath.Dir(wd)
			if parent == wd {
				break
			}
			wd = parent
		}
	}
	return paths
}

// ResolveAPIKey finds the platform key from env vars or the local gateway config file.
func ResolveAPIKey() (key, from string) {
	if v := strings.TrimSpace(os.Getenv("XYLEM_API_KEY")); v != "" {
		return v, "XYLEM_API_KEY"
	}
	for _, p := range configCandidates() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg struct {
			APIKey string `json:"api_key"`
		}
		if json.Unmarshal(b, &cfg) == nil && cfg.APIKey != "" {
			return cfg.APIKey, p
		}
	}
	return "", ""
}
