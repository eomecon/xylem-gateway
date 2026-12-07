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

// ModelInfo is an element of the gateway's GET /v1/models response.
type ModelInfo struct {
	Provider   string  `json:"provider"`
	Name       string  `json:"name"`
	Display    string  `json:"display"`
	Quality    float64 `json:"quality"`
	Cost       float64 `json:"cost"`
	LatencyMs  int     `json:"latency_ms"`
	MaxContext int     `json:"max_context"`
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
		return fmt.Errorf(i18n.T("gw.connect_failed"), g.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf(i18n.T("gw.health_failed"), resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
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
	var out []ModelInfo
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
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
