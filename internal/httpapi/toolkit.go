package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// toolkitDir is the on-disk root of the toolkit repository. It is resolved once at
// startup so a missing directory is a single clear error rather than a per-request one.
//
// Order: $XYLEM_TOOLKIT_DIR, then ~/.xylem/toolkit-src, then ./toolkit (repo checkout).
func toolkitDir() string {
	if d := strings.TrimSpace(os.Getenv("XYLEM_TOOLKIT_DIR")); d != "" {
		return d
	}
	if home, err := os.UserHomeDir(); err == nil {
		if d := filepath.Join(home, ".xylem", "toolkit-src"); dirExists(d) {
			return d
		}
	}
	return "toolkit"
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

type toolkitCatalog struct {
	Version string              `json:"version"`
	Skills  []toolkitCatalogRow `json:"skills"`
}

type toolkitCatalogRow struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Description string   `json:"description"`
	Triggers    []string `json:"triggers"`
	Tier        string   `json:"tier"`
	Domain      string   `json:"domain,omitempty"`
	Actions     []string `json:"actions,omitempty"`
	Scope       string   `json:"scope,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	SHA256      string   `json:"sha256"`
	Status      string   `json:"status,omitempty"`
}

var (
	catalogMu    sync.Mutex
	catalogCache *toolkitCatalog
	catalogETag  string
)

// loadCatalog reads and caches catalog.json. The ETag is the sha256 of the raw bytes,
// so any change to the file (including a skill's hash bump) invalidates the cache.
func loadCatalog() (*toolkitCatalog, string, error) {
	root := toolkitDir()
	raw, err := os.ReadFile(filepath.Join(root, "catalog.json"))
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(raw)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`

	catalogMu.Lock()
	defer catalogMu.Unlock()
	if catalogCache != nil && catalogETag == etag {
		return catalogCache, etag, nil
	}
	var cat toolkitCatalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return nil, "", fmt.Errorf("catalog.json is not valid JSON: %w", err)
	}
	catalogCache = &cat
	catalogETag = etag
	return &cat, etag, nil
}

// ToolkitCatalog GET /api/toolkit
//
// Serves the skill index with an ETag. Agents send If-None-Match to avoid re-downloading
// an unchanged catalog; 304 means "keep what you have".
func ToolkitCatalog(w http.ResponseWriter, r *http.Request) {
	cat, etag, err := loadCatalog()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache") // always revalidate, never serve stale
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, 200, cat)
}

// ToolkitSkill GET /api/toolkit/{name}
//
// Serves one skill's SKILL.md as text/markdown. The handler verifies the file's sha256
// against the catalog entry so a half-written or tampered file never reaches an agent.
func ToolkitSkill(w http.ResponseWriter, r *http.Request, name string) {
	cat, _, err := loadCatalog()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	var row *toolkitCatalogRow
	for i := range cat.Skills {
		if cat.Skills[i].Name == name {
			row = &cat.Skills[i]
			break
		}
	}
	if row == nil {
		writeJSON(w, 404, map[string]string{"error": "unknown skill: " + name})
		return
	}
	if row.Status == "deprecated" {
		w.Header().Set("Warning", `299 - "skill is deprecated and no longer routed"`)
	}

	raw, err := os.ReadFile(filepath.Join(toolkitDir(), row.Path))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); row.SHA256 != "" && got != row.SHA256 {
		writeJSON(w, 500, map[string]string{
			"error":   "skill content does not match catalog hash",
			"skill":   name,
			"want":    row.SHA256,
			"got":     got,
			"fix":     "run scripts/update-catalog-hashes.py in the toolkit repo",
		})
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("ETag", `"`+row.SHA256[:16]+`"`)
	w.WriteHeader(200)
	_, _ = w.Write(raw)
}

// ToolkitRoute POST /api/route
//
// Semantic routing is deliberately NOT implemented as a model call here. The gateway
// serves the catalog and the router skill; the agent's light model does the matching.
// This endpoint validates the request shape and returns the candidate set the router
// should consider, so a caller can do routing client-side without parsing catalog.json.
func ToolkitRoute(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input string `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}
	if strings.TrimSpace(req.Input) == "" {
		writeJSON(w, 400, map[string]string{"error": "input is required"})
		return
	}
	cat, etag, err := loadCatalog()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}

	type candidate struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Triggers    []string `json:"triggers"`
		Tier        string   `json:"tier"`
		Domain      string   `json:"domain,omitempty"`
		Actions     []string `json:"actions,omitempty"`
		Scope       string   `json:"scope,omitempty"`
	}
	out := struct {
		Input      string      `json:"input"`
		CatalogETag string     `json:"catalog_etag"`
		Router     string      `json:"router"`
		Candidates []candidate `json:"candidates"`
	}{Input: req.Input, CatalogETag: etag, Router: "router"}

	for _, s := range cat.Skills {
		if s.Status == "deprecated" {
			continue
		}
		out.Candidates = append(out.Candidates, candidate{
			Name: s.Name, Description: s.Description, Triggers: s.Triggers,
			Tier: s.Tier, Domain: s.Domain, Actions: s.Actions, Scope: s.Scope,
		})
	}
	writeJSON(w, 200, out)
}
