package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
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
			"error": "skill content does not match catalog hash",
			"skill": name,
			"want":  row.SHA256,
			"got":   got,
			"fix":   "run scripts/update-catalog-hashes.py in the toolkit repo",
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
// Semantic routing is deliberately NOT implemented as a model call here. Triggers are
// hand-written per skill in Chinese and English, so deterministic matching ranks the
// catalog predictably at ~1ms with zero token cost; see toolkit_rank.go for the rules.
//
// Selection: skills with score > 0 are returned first, score descending. If nothing
// scores, the full catalog comes back with score 0 — an agent must never end up with
// an empty candidate list just because its wording missed every trigger.
func ToolkitRoute(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input string `json:"input"`
		TopN  int    `json:"top_n,omitempty"` // optional cap; <=0 or omitted means no cap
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
		Score       float64  `json:"score"`
		Reason      []string `json:"reason,omitempty"`
	}
	out := struct {
		Input       string      `json:"input"`
		CatalogETag string      `json:"catalog_etag"`
		Router      string      `json:"router"`
		Matched     int         `json:"matched"`
		Candidates  []candidate `json:"candidates"`
	}{Input: req.Input, CatalogETag: etag, Router: "rank"}

	ranked := rankSkills(req.Input, cat)
	for _, s := range ranked {
		if s.score > 0 {
			out.Matched++
		}
	}
	// Any hit narrows the list to the hits; a total miss keeps the full catalog so the
	// agent still has something to choose from (and can decide "no skill applies").
	keep := ranked
	if out.Matched > 0 {
		keep = ranked[:out.Matched]
	}
	if req.TopN > 0 && req.TopN < len(keep) {
		keep = keep[:req.TopN]
	}
	for _, s := range keep {
		out.Candidates = append(out.Candidates, candidate{
			Name: s.row.Name, Description: s.row.Description, Triggers: s.row.Triggers,
			Tier: s.row.Tier, Domain: s.row.Domain, Actions: s.row.Actions, Scope: s.row.Scope,
			Score: s.score, Reason: s.reason,
		})
	}
	writeJSON(w, 200, out)
}

// POST /api/toolkit/import
// 导入工具包文件（catalog.json 或 SKILL.md）
func ToolkitImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 解析 multipart form（最大 10MB）
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Failed to parse form: " + err.Error()})
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "No file uploaded"})
		return
	}
	defer file.Close()

	// 读取文件内容
	content, err := io.ReadAll(file)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to read file: " + err.Error()})
		return
	}

	filename := header.Filename
	toolkitDir := toolkitDir()

	// 确保 toolkit 目录存在
	if err := os.MkdirAll(toolkitDir, 0755); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create toolkit dir: " + err.Error()})
		return
	}

	var message string

	if filename == "catalog.json" {
		// 导入 catalog.json
		destPath := filepath.Join(toolkitDir, "catalog.json")
		if err := os.WriteFile(destPath, content, 0644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to write catalog: " + err.Error()})
			return
		}
		message = "catalog.json imported"

	} else if strings.HasSuffix(filename, ".md") {
		// 导入 SKILL.md
		// 从 frontmatter 提取 name
		name := extractSkillName(content)
		if name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cannot extract skill name from frontmatter"})
			return
		}

		// 创建技能目录
		skillDir := filepath.Join(toolkitDir, name)
		if err := os.MkdirAll(skillDir, 0755); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create skill dir: " + err.Error()})
			return
		}

		// 写入 SKILL.md
		destPath := filepath.Join(skillDir, "SKILL.md")
		if err := os.WriteFile(destPath, content, 0644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to write skill: " + err.Error()})
			return
		}

		// 更新 catalog.json
		if err := updateCatalog(name, filepath.Join(name, "SKILL.md")); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to update catalog: " + err.Error()})
			return
		}

		message = fmt.Sprintf("Skill '%s' imported", name)

	} else {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Unsupported file type. Expected catalog.json or *.md"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"message": message,
	})
}

// 从 SKILL.md 的 frontmatter 提取 name
func extractSkillName(content []byte) string {
	lines := strings.Split(string(content), "\n")
	inFrontmatter := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "---" {
			if inFrontmatter {
				break
			}
			inFrontmatter = true
			continue
		}
		if inFrontmatter && strings.HasPrefix(line, "name:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "name:"))
		}
	}
	return ""
}

// 更新 catalog.json，添加新技能
func updateCatalog(name, path string) error {
	catalogPath := filepath.Join(toolkitDir(), "catalog.json")

	// 读取现有 catalog
	var catalog struct {
		Version string `json:"version"`
		Skills  []struct {
			Name        string   `json:"name"`
			Path        string   `json:"path"`
			Description string   `json:"description"`
			Triggers    []string `json:"triggers"`
			Tier        string   `json:"tier"`
			Domain      string   `json:"domain"`
			Actions     []string `json:"actions"`
			Scope       string   `json:"scope"`
			SHA256      string   `json:"sha256"`
		} `json:"skills"`
	}

	data, err := os.ReadFile(catalogPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		// catalog 不存在，创建新的
		catalog.Version = "1.0.0"
	} else {
		if err := json.Unmarshal(data, &catalog); err != nil {
			return err
		}
	}

	// 计算 SHA256
	skillPath := filepath.Join(toolkitDir(), path)
	content, err := os.ReadFile(skillPath)
	if err != nil {
		return err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(content))

	// 检查是否已存在
	for i, skill := range catalog.Skills {
		if skill.Name == name {
			// 更新现有技能
			catalog.Skills[i].Path = path
			catalog.Skills[i].SHA256 = hash
			goto write
		}
	}

	// 添加新技能
	catalog.Skills = append(catalog.Skills, struct {
		Name        string   `json:"name"`
		Path        string   `json:"path"`
		Description string   `json:"description"`
		Triggers    []string `json:"triggers"`
		Tier        string   `json:"tier"`
		Domain      string   `json:"domain"`
		Actions     []string `json:"actions"`
		Scope       string   `json:"scope"`
		SHA256      string   `json:"sha256"`
	}{
		Name:        name,
		Path:        path,
		Description: "Imported skill",
		Triggers:    []string{},
		Tier:        "work",
		Domain:      "general",
		Actions:     []string{"analyze"},
		Scope:       "task",
		SHA256:      hash,
	})

write:
	// 写回 catalog
	data, err = json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(catalogPath, data, 0644)
}

// POST /api/toolkit/sync
// 从 GitHub 同步工具包
func ToolkitSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	toolkitDir := toolkitDir()
	repoURL := "https://github.com/eomecon/xylem-toolkit.git"

	// 检查是否已存在 git 仓库
	gitDir := filepath.Join(toolkitDir, ".git")
	if _, err := os.Stat(gitDir); os.IsNotExist(err) {
		// 目录不存在或不是 git 仓库，执行 clone
		if err := os.MkdirAll(toolkitDir, 0755); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create dir: " + err.Error()})
			return
		}

		cmd := exec.Command("git", "clone", repoURL, toolkitDir)
		if output, err := cmd.CombinedOutput(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Clone failed: " + string(output)})
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"message": "Toolkit cloned from GitHub",
		})
	} else {
		// 已存在，执行 pull
		cmd := exec.Command("git", "-C", toolkitDir, "pull", "origin", "main")
		if output, err := cmd.CombinedOutput(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Pull failed: " + string(output)})
			return
		}

		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"message": "Toolkit updated from GitHub",
		})
	}
}
