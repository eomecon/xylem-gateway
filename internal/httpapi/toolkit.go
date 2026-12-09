package httpapi

import (
	"context"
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
	"time"

	"github.com/eomecon/xylem-gateway/internal/core"
	"github.com/eomecon/xylem-gateway/internal/skillfile"
)

// toolkitDir resolves where the toolkit is read from. Order: $XYLEM_TOOLKIT_DIR,
// the writable copy under the config dir, the repo checkout, then the image's
// bundled template (/opt/xylem-toolkit) so a fresh container has skills without
// cloning anything. When none exist yet it returns the writable landing spot, so
// import and sync always have somewhere to write.
func toolkitDir() string {
	if d := strings.TrimSpace(os.Getenv("XYLEM_TOOLKIT_DIR")); d != "" {
		return d
	}
	writable := filepath.Join(core.ConfigDir(), "toolkit-src")
	if dirExists(writable) {
		return writable
	}
	if dirExists("toolkit") {
		return "toolkit"
	}
	if dirExists("/opt/xylem-toolkit") {
		return "/opt/xylem-toolkit"
	}
	return writable
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

type toolkitCatalog struct {
	Version string              `json:"version"`
	Skills  []toolkitCatalogRow `json:"skills"`
	// Path is the directory the catalog was read from. The console shows it so an
	// operator can tell "no skills" from "looking in the wrong place".
	Path string `json:"path,omitempty"`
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

// loadCatalog returns the skill index.
//
// The database is authoritative once it holds rows: files are the import source
// and a mirror, not the serving layer. A first boot (or a fresh database) seeds
// itself from the checkout so an existing install keeps its skills, and a
// database outage falls back to reading files exactly as before.
func loadCatalog() (*toolkitCatalog, string, error) {
	if ts := core.ToolkitPersistence(); ts != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if skills, err := ts.LoadToolkitSkills(ctx, false); err == nil {
			if len(skills) > 0 {
				cat := catalogFromSkills(skills, "surrealdb")
				return cat, etagForCatalog(cat), nil
			}
			if cat, err := seedCatalog(ctx, ts); err == nil && cat != nil {
				return cat, etagForCatalog(cat), nil
			}
		}
	}
	return loadCatalogFromFiles()
}

// loadCatalogFromFiles is the pre-database path, kept for deployments without a
// database and as the fallback when the database call fails.
func loadCatalogFromFiles() (*toolkitCatalog, string, error) {
	root := toolkitDir()
	cat, _, err := readToolkitDir(root)
	if err != nil {
		return nil, "", err
	}

	etag := etagForCatalog(cat)
	catalogMu.Lock()
	defer catalogMu.Unlock()
	if catalogCache != nil && catalogETag == etag {
		return catalogCache, etag, nil
	}
	catalogCache = cat
	catalogETag = etag
	return cat, etag, nil
}

// readToolkitDir loads a toolkit directory in either layout: one *.xskill per
// skill (current), or catalog.json plus <name>/SKILL.md (an older checkout, or a
// repository that has not migrated yet). It returns the catalog and the rows
// together so seeding does not have to re-read the directory.
func readToolkitDir(root string) (*toolkitCatalog, []core.ToolkitSkill, error) {
	if skills, err := skillfile.LoadDir(root); err == nil && len(skills) > 0 {
		cat := &toolkitCatalog{Version: "xylem-skill/1", Path: root}
		rows := make([]core.ToolkitSkill, 0, len(skills))
		for _, s := range skills {
			body, err := s.Select() // whole skill, as clean markdown
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", s.Meta.Name, err)
			}
			path := s.Meta.Name + skillfile.Ext
			// The hash covers what an agent is served (the body), not the
			// container: that is the only value both the database path and the
			// file path can reproduce, so catalog, ETag and verification all
			// agree no matter which one answered.
			sum := sha256.Sum256([]byte(body))
			sha := hex.EncodeToString(sum[:])
			cat.Skills = append(cat.Skills, toolkitCatalogRow{
				Name:        s.Meta.Name,
				Path:        path,
				Description: s.Meta.Summary,
				Triggers:    s.Meta.Triggers,
				Tier:        s.Meta.Tier,
				Domain:      s.Meta.Domain,
				Actions:     s.Meta.Actions,
				Scope:       s.Meta.Scope,
				Tags:        s.Meta.Tags,
				SHA256:      sha,
				Status:      s.Meta.Status,
			})
			rows = append(rows, core.ToolkitSkill{
				Name:        s.Meta.Name,
				Path:        path,
				Description: s.Meta.Summary,
				Triggers:    s.Meta.Triggers,
				Tier:        s.Meta.Tier,
				Domain:      s.Meta.Domain,
				Actions:     s.Meta.Actions,
				Scope:       s.Meta.Scope,
				Tags:        s.Meta.Tags,
				SHA256:      sha,
				Status:      s.Meta.Status,
				Body:        body,
			})
		}
		return cat, rows, nil
	}

	raw, err := os.ReadFile(filepath.Join(root, "catalog.json"))
	if err != nil {
		return nil, nil, err
	}
	var cat toolkitCatalog
	if err := json.Unmarshal(raw, &cat); err != nil {
		return nil, nil, fmt.Errorf("catalog.json is not valid JSON: %w", err)
	}
	cat.Path = root
	rows := make([]core.ToolkitSkill, 0, len(cat.Skills))
	for _, s := range cat.Skills {
		body, err := os.ReadFile(filepath.Join(root, s.Path))
		if err != nil {
			// A catalog entry without its file must not abort the whole load.
			continue
		}
		rows = append(rows, core.ToolkitSkill{
			Name:        s.Name,
			Path:        s.Path,
			Description: s.Description,
			Triggers:    s.Triggers,
			Tier:        s.Tier,
			Domain:      s.Domain,
			Actions:     s.Actions,
			Scope:       s.Scope,
			Tags:        s.Tags,
			SHA256:      s.SHA256,
			Status:      s.Status,
			Body:        string(body),
		})
	}
	return &cat, rows, nil
}

// catalogFromSkills projects database rows onto the API shape. Bodies are never
// carried in the catalog — that is what keeps listing cheap.
func catalogFromSkills(skills []core.ToolkitSkill, source string) *toolkitCatalog {
	cat := &toolkitCatalog{Version: "db", Path: source, Skills: make([]toolkitCatalogRow, 0, len(skills))}
	for _, s := range skills {
		cat.Skills = append(cat.Skills, toolkitCatalogRow{
			Name:        s.Name,
			Path:        s.Path,
			Description: s.Description,
			Triggers:    s.Triggers,
			Tier:        s.Tier,
			Domain:      s.Domain,
			Actions:     s.Actions,
			Scope:       s.Scope,
			Tags:        s.Tags,
			SHA256:      s.SHA256,
			Status:      s.Status,
		})
	}
	return cat
}

// etagForCatalog derives a stable ETag from the rows themselves (name + hash),
// so any content change invalidates a client's cached catalog.
func etagForCatalog(cat *toolkitCatalog) string {
	h := sha256.New()
	for _, s := range cat.Skills {
		fmt.Fprintf(h, "%s\x00%s\x00", s.Name, s.SHA256)
	}
	return `"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}

// seedCatalog imports the checkout into the database once. It returns nil when
// there is no local toolkit, which leaves the caller on the file path.
func seedCatalog(ctx context.Context, ts core.ToolkitStore) (*toolkitCatalog, error) {
	cat, rows, err := readToolkitDir(toolkitDir())
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return cat, nil
	}
	if err := ts.SaveToolkitSkills(ctx, rows); err != nil {
		return nil, err
	}
	return cat, nil
}

// ToolkitCatalog GET /api/toolkit
//
// Serves the skill index with an ETag. Agents send If-None-Match to avoid re-downloading
// an unchanged catalog; 304 means "keep what you have".
func ToolkitCatalog(w http.ResponseWriter, r *http.Request) {
	cat, etag, err := loadCatalog()
	if err != nil {
		// "No catalog anywhere" is an empty toolkit, not a server error: the
		// console should offer an import and an agent should get an empty list.
		if os.IsNotExist(err) {
			writeJSON(w, 200, map[string]any{
				"version": "",
				"skills":  []toolkitCatalogRow{},
				"path":    toolkitDir(),
			})
			return
		}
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
// Serves one skill's SKILL.md as text/markdown. This is the on-demand read: the
// catalog carries metadata only, so the body is fetched (from the database when
// available) exactly when an agent asks for that one skill. The handler verifies
// the content's sha256 against the catalog entry so a half-written or tampered
// document never reaches an agent.
func ToolkitSkill(w http.ResponseWriter, r *http.Request, name string) {
	if ts := core.ToolkitPersistence(); ts != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if skill, ok, err := ts.LoadToolkitSkill(ctx, name); err == nil && ok {
			serveSkillBody(w, r, name, skill.Status, skill.SHA256, []byte(skill.Body))
			return
		}
	}

	cat, _, err := loadCatalogFromFiles()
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
	raw, err := os.ReadFile(filepath.Join(toolkitDir(), row.Path))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	// A .xskill file is a container; what an agent needs is the markdown inside
	// it, with the section fences rendered back as headings. The catalog hash
	// still covers the file itself, so verification stays meaningful.
	content := raw
	if strings.HasSuffix(row.Path, skillfile.Ext) {
		parsed, err := skillfile.Parse(raw)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		body, err := parsed.Select()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		content = []byte(body)
	}
	serveSkillBody(w, r, name, row.Status, row.SHA256, content)
}

// serveSkillBody is the one place a skill leaves the gateway: deprecation
// warning, hash verification, ETag and content type all live here so the
// database path and the file path cannot drift apart.
//
// The hash always covers content — the markdown an agent receives — never the
// container it was read from. That is the only value both paths can reproduce.
func serveSkillBody(w http.ResponseWriter, r *http.Request, name, status, wantSHA string, content []byte) {
	if status == "deprecated" {
		w.Header().Set("Warning", `299 - "skill is deprecated and no longer routed"`)
	}
	sum := sha256.Sum256(content)
	got := hex.EncodeToString(sum[:])
	if wantSHA != "" && got != wantSHA {
		writeJSON(w, 500, map[string]string{
			"error": "served skill content does not match its recorded hash",
			"skill": name,
			"want":  wantSHA,
			"got":   got,
			"fix":   "re-import the toolkit (POST /api/toolkit/sync) so the hash and the body are written together",
		})
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	etag := ""
	if len(wantSHA) >= 16 {
		etag = `"` + wantSHA[:16] + `"`
		w.Header().Set("ETag", etag)
	}
	// The body can be several kilobytes and an agent reloads the same skill on
	// every task; answering 304 costs nothing and the ETag is already exact.
	if etag != "" && r != nil {
		if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.WriteHeader(200)
	_, _ = w.Write(content)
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

	switch {
	case filename == "catalog.json":
		// Legacy import: kept so an old toolkit repository can still be dropped
		// in, but nothing writes this file any more.
		destPath := filepath.Join(toolkitDir, "catalog.json")
		if err := os.WriteFile(destPath, content, 0o644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to write catalog: " + err.Error()})
			return
		}
		message = "catalog.json imported"

	case strings.HasSuffix(filename, skillfile.Ext):
		parsed, err := skillfile.Parse(content)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := skillfile.Validate(parsed); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		raw, err := skillfile.Render(parsed)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		destPath := filepath.Join(toolkitDir, parsed.Meta.Name+skillfile.Ext)
		if err := os.WriteFile(destPath, raw, 0o644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to write skill: " + err.Error()})
			return
		}
		message = fmt.Sprintf("Skill '%s' imported", parsed.Meta.Name)

	case strings.HasSuffix(filename, ".md"):
		// SKILL.md is still accepted because that is what every skill in the
		// wild is written as. Convert on the way in so the directory stays one
		// format and nothing has to remember which shape a skill arrived in.
		converted, err := skillfile.ConvertLegacy(content, skillfile.Meta{Tier: "work"})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if strings.TrimSpace(converted.Meta.Name) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cannot extract skill name from frontmatter"})
			return
		}
		if err := skillfile.Validate(converted); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		raw, err := skillfile.Render(converted)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		destPath := filepath.Join(toolkitDir, converted.Meta.Name+skillfile.Ext)
		if err := os.WriteFile(destPath, raw, 0o644); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to write skill: " + err.Error()})
			return
		}
		message = fmt.Sprintf("Skill '%s' imported (converted from SKILL.md)", converted.Meta.Name)

	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "Unsupported file type. Expected *.xskill, *.md, or catalog.json",
		})
		return
	}

	// Files are the import source; the database is what gets served. Re-import so
	// the new skill shows up without a restart. Best effort: an import must
	// succeed even when the database is down, because the files stay a working
	// (if slower) serving source.
	_, _ = importToolkitDir()

	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"message": message,
	})
}

// POST /api/toolkit/sync
// 从 GitHub 同步工具包
func ToolkitSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	dir := toolkitDir()
	repoURL := "https://github.com/eomecon/xylem-toolkit.git"
	var warnings []string

	// A failed git run is recorded, not fatal: a read-only mount is a normal
	// deployment, where the checkout is refreshed outside the container and sync
	// only has to import what is already there.
	if _, err := os.Stat(filepath.Join(dir, ".git")); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create dir: " + err.Error()})
			return
		}
		cmd := exec.Command("git", "clone", repoURL, dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			warnings = append(warnings, "git clone: "+firstLine(string(out)))
		}
	} else {
		cmd := exec.Command("git", "-C", dir, "pull", "origin", "main")
		if out, err := cmd.CombinedOutput(); err != nil {
			warnings = append(warnings, "git pull: "+firstLine(string(out)))
		}
	}

	n, err := importToolkitDir()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error": "Import failed: " + err.Error(), "warnings": strings.Join(warnings, "; "),
		})
		return
	}
	if n == 0 {
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error":    "No skills found in the toolkit directory",
			"warnings": strings.Join(warnings, "; "),
		})
		return
	}

	resp := map[string]any{
		"status":  "ok",
		"message": fmt.Sprintf("Toolkit synced, %d skills imported", n),
		"skills":  n,
	}
	if len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	writeJSON(w, http.StatusOK, resp)
}

// importToolkitDir reads the directory and writes it to the database. It is the
// one path from disk to database: first boot, sync, and import all use it, so
// they cannot disagree about what the toolkit contains.
func importToolkitDir() (int, error) {
	ts := core.ToolkitPersistence()
	if ts == nil {
		return 0, nil
	}
	_, rows, err := readToolkitDir(toolkitDir())
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := ts.SaveToolkitSkills(ctx, rows); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// firstLine keeps a git error message to one readable line for a JSON response.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
