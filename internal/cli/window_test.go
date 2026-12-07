package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// The table is synced data now, so tests write the same file the CLI reads.
const testTable = `{"version":2,"source":"test","models":[
  {"id":"claude-sonnet-4-6","input":1000000,"output":64000,"image":true},
  {"id":"gpt-4o","input":128000,"output":16384,"image":true}]}`

func withTable(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".xylem"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".xylem", "models.json"), []byte(testTable), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Auto is what the agent configs carry, so the window cannot stay unset: Claude Code assumes a big
// default for a name it does not recognise, and the gateway rejects a request that does not fit the
// routed model. The lower bound is the smallest window among the routable models.
func TestWindowForAutoUsesSmallestWindow(t *testing.T) {
	models := []ModelInfo{
		{Name: "claude-sonnet-4-6", MaxContext: 200000},
		{Name: "gpt-4o", MaxContext: 128000},
		{Name: "no-window", MaxContext: 0},
	}
	ctx, out, src := WindowFor("auto", models)
	if ctx != 128000 || out != 0 || src != "auto-min" {
		t.Fatalf("auto must take the smallest known window, got ctx=%d out=%d src=%s", ctx, out, src)
	}
	if ctx, _, src := WindowFor("auto", nil); ctx != 0 || src != "auto" {
		t.Fatalf("auto with no models must not pin a window, got %d/%s", ctx, src)
	}
	if ctx, _, _ := WindowFor("", models); ctx != 128000 {
		t.Fatalf("empty model must behave like auto, got %d", ctx)
	}
}

func TestWindowForPrefersCatalog(t *testing.T) {
	withTable(t)
	// The gateway catalog reports 1000000 for this model; the table agrees, but
	// the catalog is authoritative if they ever diverge.
	models := []ModelInfo{{Name: "claude-sonnet-4-6", MaxContext: 1000000}}
	ctx, out, src := WindowFor("claude-sonnet-4-6", models)
	if ctx != 1000000 || src != "catalog" {
		t.Fatalf("got ctx=%d src=%s", ctx, src)
	}
	if out != 64000 {
		t.Fatalf("output should come from the table, got %d", out)
	}
}

func TestWindowForFallsBackToTable(t *testing.T) {
	withTable(t)
	// Model not in the gateway catalog (unreachable gateway) but known to the table.
	ctx, out, src := WindowFor("gpt-4o", nil)
	if src != "table" || ctx != 128000 || out != 16384 {
		t.Fatalf("got ctx=%d out=%d src=%s", ctx, out, src)
	}
}

func TestWindowForUnknownModel(t *testing.T) {
	withTable(t)
	ctx, out, src := WindowFor("mystery-model", nil)
	if ctx != 0 || out != 0 || src != "unknown" {
		t.Fatalf("got ctx=%d out=%d src=%s", ctx, out, src)
	}
	if modelSupportsImage("mystery-model") {
		t.Fatal("unknown model must not claim image support")
	}
	if !modelSupportsImage("claude-sonnet-4-6") {
		t.Fatal("claude-sonnet-4-6 should be image-capable per the table")
	}
}

// No table at all: the window is unknown, never invented.
func TestWindowForWithoutTable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if ctx, out, src := WindowFor("gpt-4o", nil); ctx != 0 || out != 0 || src != "unknown" {
		t.Fatalf("got ctx=%d out=%d src=%s", ctx, out, src)
	}
}
