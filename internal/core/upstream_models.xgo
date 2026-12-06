package core

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// UpstreamModels asks a provider's own /models endpoint which model IDs it
// exposes, so the console can offer a dropdown instead of hand typing names.
// The provider key is used for auth; providers that do not implement /models
// return an error and the caller falls back to manual input.
func UpstreamModels(provider string) ([]string, error) {
	reg := CurrentRegistry()
	if reg == nil {
		return nil, errors.New("model registry is not configured")
	}
	reg.mu.RLock()
	p, ok := reg.Providers[provider]
	reg.mu.RUnlock()
	if !ok {
		return nil, &NotFoundError{Message: "provider not found: " + provider}
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		return nil, &BadRequestError{Message: "provider " + provider + " has no base_url"}
	}
	key := p.APIKey
	if key == "" && len(p.Accounts) > 0 {
		key = p.Accounts[0].APIKey
	}

	req, err := http.NewRequest("GET", base+"/models", nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Api-Key", key)
	}
	if strings.EqualFold(p.APIType, "anthropic") {
		req.Header.Set("anthropic-version", "2023-06-01")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, &BadRequestError{Message: "upstream /models returned " + resp.Status}
	}
	return parseModelIDs(body), nil
}

// parseModelIDs accepts the common shapes:
// {"data":[{"id":"m"}]} (OpenAI), {"models":[{"name":"m"}]} (Anthropic),
// or a bare ["m1","m2"].
func parseModelIDs(body []byte) []string {
	seen := map[string]struct{}{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" {
			seen[id] = struct{}{}
		}
	}

	var openai struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &openai) == nil && len(openai.Data) > 0 {
		for _, m := range openai.Data {
			add(m.ID)
		}
	}
	var anthropic struct {
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if json.Unmarshal(body, &anthropic) == nil && len(anthropic.Models) > 0 {
		for _, m := range anthropic.Models {
			add(m.ID)
			add(m.Name)
		}
	}
	var bare []string
	if json.Unmarshal(body, &bare) == nil {
		for _, id := range bare {
			add(id)
		}
	}

	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}
