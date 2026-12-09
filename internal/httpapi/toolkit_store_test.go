package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// fakeToolkitStore stands in for the SurrealDB sink so the handler logic (DB
// first, body only on demand, files as fallback) is testable without a server.
type fakeToolkitStore struct {
	skills  []core.ToolkitSkill
	saved   []core.ToolkitSkill
	loadErr error
}

func (f *fakeToolkitStore) SaveToolkitSkills(_ context.Context, s []core.ToolkitSkill) error {
	f.saved = append(f.saved, s...)
	f.skills = s
	return nil
}

func (f *fakeToolkitStore) LoadToolkitSkills(_ context.Context, withBody bool) ([]core.ToolkitSkill, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	out := make([]core.ToolkitSkill, len(f.skills))
	copy(out, f.skills)
	if !withBody {
		for i := range out {
			out[i].Body = ""
		}
	}
	return out, nil
}

func (f *fakeToolkitStore) LoadToolkitSkill(_ context.Context, name string) (core.ToolkitSkill, bool, error) {
	if f.loadErr != nil {
		return core.ToolkitSkill{}, false, f.loadErr
	}
	for _, s := range f.skills {
		if s.Name == name {
			return s, true, nil
		}
	}
	return core.ToolkitSkill{}, false, nil
}

// The database wins over the checkout, and the catalog must never carry bodies.
func TestToolkitCatalogServedFromDB(t *testing.T) {
	writeToolkitFixture(t) // a file on disk that the database must shadow

	store := &fakeToolkitStore{skills: []core.ToolkitSkill{{
		Name: "db-skill", Path: "db-skill/SKILL.md", Description: "from db",
		Tier: "work", SHA256: strings.Repeat("a", 64), Body: "SECRET-BODY-TEXT",
	}}}
	core.AttachToolkitStore(store)
	defer core.AttachToolkitStore(nil)

	rec := httptest.NewRecorder()
	ToolkitCatalog(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Version string           `json:"version"`
		Skills  []map[string]any `json:"skills"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Version != "db" {
		t.Fatalf("want version=db, got %q", out.Version)
	}
	if len(out.Skills) != 1 || out.Skills[0]["name"] != "db-skill" {
		t.Fatalf("want the db row, got %v", out.Skills)
	}
	if strings.Contains(rec.Body.String(), "SECRET-BODY-TEXT") {
		t.Fatal("catalog leaked a skill body; listing must stay metadata-only")
	}
}

// The body is fetched for exactly the requested skill, verified against its hash.
func TestToolkitSkillLoadsBodyOnDemand(t *testing.T) {
	body := "---\nname: db-skill\n---\n\n# hello\n"
	store := &fakeToolkitStore{skills: []core.ToolkitSkill{{
		Name: "db-skill", Tier: "work", SHA256: sha256Hex([]byte(body)), Body: body,
	}}}
	core.AttachToolkitStore(store)
	defer core.AttachToolkitStore(nil)

	rec := httptest.NewRecorder()
	ToolkitSkill(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit/db-skill", nil), "db-skill")
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != body {
		t.Fatalf("body mismatch: %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Fatalf("want markdown content type, got %q", ct)
	}
}

// A hash mismatch in the database is treated exactly like one on disk.
func TestToolkitSkillRejectsHashMismatch(t *testing.T) {
	store := &fakeToolkitStore{skills: []core.ToolkitSkill{{
		Name: "tampered", SHA256: strings.Repeat("b", 64), Body: "different content",
	}}}
	core.AttachToolkitStore(store)
	defer core.AttachToolkitStore(nil)

	rec := httptest.NewRecorder()
	ToolkitSkill(rec, httptest.NewRequest(http.MethodGet, "/api/toolkit/tampered", nil), "tampered")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("want 500 on hash mismatch, got %d", rec.Code)
	}
}

// An empty database seeds itself from the checkout, bodies included.
func TestToolkitSeedFromFiles(t *testing.T) {
	writeToolkitFixture(t)
	store := &fakeToolkitStore{}
	core.AttachToolkitStore(store)
	defer core.AttachToolkitStore(nil)

	cat, _, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Skills) != 1 || cat.Skills[0].Name != "test-skill" {
		t.Fatalf("seed should serve the file catalog, got %v", cat.Skills)
	}
	if len(store.saved) != 1 {
		t.Fatalf("want 1 seeded row, got %d", len(store.saved))
	}
	if store.saved[0].Body == "" {
		t.Fatal("seed dropped the SKILL.md body")
	}
}

// A database outage must degrade to files, not break the toolkit.
func TestToolkitFallsBackToFilesWhenDBFails(t *testing.T) {
	writeToolkitFixture(t)
	core.AttachToolkitStore(&fakeToolkitStore{loadErr: context.DeadlineExceeded})
	defer core.AttachToolkitStore(nil)

	cat, _, err := loadCatalog()
	if err != nil {
		t.Fatalf("want file fallback, got error %v", err)
	}
	if len(cat.Skills) != 1 || cat.Skills[0].Name != "test-skill" {
		t.Fatalf("want file catalog, got %v", cat.Skills)
	}
}
