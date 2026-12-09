package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const xskillFixture = HeaderOpenForTest + `
{
  "name": "xskill-demo",
  "version": "1.0.0",
  "summary": "demo skill in the v1 container",
  "triggers": ["demo", "示例"],
  "tier": "work",
  "domain": "coding",
  "actions": ["analyze"]
}
` + BodyOpenForTest + `

From the .xskill container.

:::section id=main title="Main"
Body text here.
:::

:::section id=extra title="Extra" when="*.go"
Go-only text.
:::
`

// HeaderOpenForTest mirrors skillfile.HeaderOpen; duplicated so a format bump
// fails this fixture loudly instead of silently passing.
const (
	HeaderOpenForTest = "--- xylem-skill v1 ---"
	BodyOpenForTest   = "--- body ---"
)

func writeXskillFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "xskill-demo.xskill"), []byte(xskillFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XYLEM_TOOLKIT_DIR", dir)
	return dir
}

func TestCatalogReadsXskillDirectory(t *testing.T) {
	writeXskillFixture(t)

	rec := httptest.NewRecorder()
	ToolkitCatalog(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Version string `json:"version"`
		Skills  []struct {
			Name     string   `json:"name"`
			Summary  string   `json:"summary"`
			Triggers []string `json:"triggers"`
			Tier     string   `json:"tier"`
			SHA256   string   `json:"sha256"`
			Path     string   `json:"path"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Version != "xylem-skill/1" {
		t.Fatalf("want version xylem-skill/1, got %q", out.Version)
	}
	if len(out.Skills) != 1 {
		t.Fatalf("want 1 skill, got %d", len(out.Skills))
	}
	s := out.Skills[0]
	if s.Name != "xskill-demo" || s.Tier != "work" || len(s.Triggers) != 2 {
		t.Fatalf("metadata not carried from the header: %+v", s)
	}
	if s.Path != "xskill-demo.xskill" {
		t.Fatalf("want the .xskill filename, got %q", s.Path)
	}
	if len(s.SHA256) != 64 {
		t.Fatalf("want a file hash, got %q", s.SHA256)
	}
	// Listing must stay metadata-only.
	if strings.Contains(rec.Body.String(), "Body text here.") {
		t.Fatal("catalog leaked skill prose")
	}
}

// The single-skill endpoint must hand an agent clean markdown, not the
// container: no header JSON, no section fences.
func TestSkillEndpointRendersXskillBody(t *testing.T) {
	writeXskillFixture(t)

	rec := httptest.NewRecorder()
	ToolkitSkill(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit/xskill-demo", nil), "xskill-demo")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{"From the .xskill container.", "Body text here.", "Go-only text."} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"xylem-skill v1", ":::section", `"tier"`} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("body leaked container syntax %q:\n%s", unwanted, body)
		}
	}
	// Section titles become headings, so the agent can see structure.
	if !strings.Contains(body, "## Main") {
		t.Fatalf("section title not rendered as a heading:\n%s", body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Fatalf("content type: %q", ct)
	}

	// A repeat request with the served ETag must not resend several kilobytes.
	etag := rec.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on the skill response")
	}
	again := httptest.NewRequest(http.MethodGet, "/api/toolkit/xskill-demo", nil)
	again.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	ToolkitSkill(rec2, again, "xskill-demo")
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match: want 304, got %d", rec2.Code)
	}
	if rec2.Body.Len() != 0 {
		t.Fatalf("304 carried a body: %q", rec2.Body.String())
	}
}
