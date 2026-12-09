package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeToolkitFixture creates a minimal toolkit directory in t.TempDir() and points
// the handler at it via XYLEM_TOOLKIT_DIR. The cleanup restores the previous value.
func writeToolkitFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	skill := "---\nname: test-skill\ndescription: a test\n---\n\n# body\n"
	if err := os.MkdirAll(filepath.Join(root, "test-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "test-skill", "SKILL.md"), []byte(skill), 0o644); err != nil {
		t.Fatal(err)
	}

	cat := map[string]any{
		"version": "1.0.0",
		"skills": []map[string]any{
			{
				"name": "test-skill", "path": "test-skill/SKILL.md",
				"description": "a test", "triggers": []string{"a", "b", "c"},
				"tier": "work", "domain": "coding", "actions": []string{"write"},
				"scope":  "task",
				"sha256": sha256Hex([]byte(skill)),
			},
		},
	}
	raw, _ := json.Marshal(cat)
	if err := os.WriteFile(filepath.Join(root, "catalog.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("XYLEM_TOOLKIT_DIR", root)
	resetCatalogCache()
	return root
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func resetCatalogCache() {
	catalogMu.Lock()
	defer catalogMu.Unlock()
	catalogCache = nil
	catalogETag = ""
}

func TestToolkitCatalog_ETagAnd304(t *testing.T) {
	writeToolkitFixture(t)

	rec := httptest.NewRecorder()
	ToolkitCatalog(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit", nil))
	if rec.Code != 200 {
		t.Fatalf("first request: want 200, got %d body=%s", rec.Code, rec.Body)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("first request: missing ETag header")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache", cc)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/toolkit", nil)
	req2.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	ToolkitCatalog(rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("second request with If-None-Match: want 304, got %d", rec2.Code)
	}
}

func TestToolkitSkill_ServesContentAnd404(t *testing.T) {
	writeToolkitFixture(t)

	rec := httptest.NewRecorder()
	ToolkitSkill(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit/test-skill", nil), "test-skill")
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d body=%s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/markdown; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if rec.Body.String() == "" {
		t.Fatal("empty skill body")
	}

	rec404 := httptest.NewRecorder()
	ToolkitSkill(rec404, httptest.NewRequest(http.MethodGet, "/api/toolkit/nope", nil), "nope")
	if rec404.Code != 404 {
		t.Fatalf("unknown skill: want 404, got %d", rec404.Code)
	}
}

func TestToolkitSkill_HashMismatchIs500(t *testing.T) {
	root := writeToolkitFixture(t)
	// Corrupt the skill file after the catalog was written with the correct hash.
	if err := os.WriteFile(filepath.Join(root, "test-skill", "SKILL.md"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	resetCatalogCache() // force re-read of catalog (hash in catalog is now stale vs disk)

	rec := httptest.NewRecorder()
	ToolkitSkill(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit/test-skill", nil), "test-skill")
	if rec.Code != 500 {
		t.Fatalf("tampered skill: want 500, got %d body=%s", rec.Code, rec.Body)
	}
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["error"] == "" {
		t.Fatal("expected error field in 500 body")
	}
}

func TestToolkitRoute_ReturnsCandidates(t *testing.T) {
	writeToolkitFixture(t)

	req := httptest.NewRequest(http.MethodPost, "/api/route",
		strings.NewReader(`{"input":"review this PR"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ToolkitRoute(rec, req)
	if rec.Code != 200 {
		t.Fatalf("want 200, got %d body=%s", rec.Code, rec.Body)
	}

	var out struct {
		Input      string `json:"input"`
		Router     string `json:"router"`
		Candidates []struct {
			Name string `json:"name"`
			Tier string `json:"tier"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Input != "review this PR" {
		t.Fatalf("input echo = %q", out.Input)
	}
	if out.Router != "router" {
		t.Fatalf("router = %q", out.Router)
	}
	if len(out.Candidates) != 1 || out.Candidates[0].Name != "test-skill" {
		t.Fatalf("candidates = %+v", out.Candidates)
	}
}

func TestToolkitRoute_EmptyInputIs400(t *testing.T) {
	writeToolkitFixture(t)
	req := httptest.NewRequest(http.MethodPost, "/api/route",
		strings.NewReader(`{"input":"  "}`))
	rec := httptest.NewRecorder()
	ToolkitRoute(rec, req)
	if rec.Code != 400 {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}
