package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ModelInfo 对应网关 GET /v1/models 的元素。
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
		return fmt.Errorf("无法连接网关 %s：%w", g.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("网关健康检查失败 %d：%s", resp.StatusCode, strings.TrimSpace(string(body)))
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
		return nil, fmt.Errorf("读取模型失败 %d：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out []ModelInfo
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// MaxContext 返回启用模型中最大的上下文窗口，用于告诉 agent 真实窗口。
func (g *Gateway) MaxContext(models []ModelInfo) int {
	max := 0
	for _, m := range models {
		if m.MaxContext > max {
			max = m.MaxContext
		}
	}
	if max == 0 {
		max = 128000
	}
	return max
}

// ---- 网关地址 / 平台 key 解析 ----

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
	if wd, err := os.Getwd(); err == nil {
		for {
			paths = append(paths, filepath.Join(wd, "config.json"))
			parent := filepath.Dir(wd)
			if parent == wd || len(paths) > 6 {
				break
			}
			wd = parent
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".xylem", "config.json"))
	}
	return paths
}

// ResolveAPIKey 从环境变量或本地网关配置文件里找平台 key。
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
