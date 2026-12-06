package cli

import (
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// WindowFor is what every agent config writer plans against. It must resolve the id the agent
// actually sends, and for the auto alias it must report the gateway's conservative figure — the
// largest window would let an agent build a history the model it lands on cannot hold.
func TestWindowFor(t *testing.T) {
	models := []ModelInfo{
		{Provider: "auto", Name: core.AutoModelAlias, ID: core.AutoModelAlias, MaxContext: 128000, ContextWindow: 128000},
		{Provider: "p", Name: "big", ID: "big", MaxContext: 1000000, ContextWindow: 1000000, MaxOutputTokens: 65536},
		// Older gateway / partial payload: only the OpenAI-style field is set.
		{Provider: "p", Name: "small", ID: "small", ContextWindow: 128000, MaxOutputTokens: 8192},
	}
	gw := &Gateway{}

	if window, out := gw.WindowFor(models, "auto"); window != 128000 || out != 0 {
		t.Fatalf("WindowFor(auto) = (%d,%d), want (128000,0)", window, out)
	}
	if window, out := gw.WindowFor(models, "big"); window != 1000000 || out != 65536 {
		t.Fatalf("WindowFor(big) = (%d,%d), want (1000000,65536)", window, out)
	}
	// Falls back to context_window when max_context is absent.
	if window, out := gw.WindowFor(models, "small"); window != 128000 || out != 8192 {
		t.Fatalf("WindowFor(small) = (%d,%d), want (128000,8192)", window, out)
	}
	if window, out := gw.WindowFor(models, "missing"); window != 0 || out != 0 {
		t.Fatalf("WindowFor(missing) = (%d,%d), want (0,0)", window, out)
	}
}

// An alias that is missing from the catalog must yield 0 so callers can fall back explicitly,
// rather than silently receiving the largest window.
func TestWindowForEmptyCatalog(t *testing.T) {
	if window, _ := (&Gateway{}).WindowFor(nil, "auto"); window != 0 {
		t.Fatalf("empty catalog must report 0, got %d", window)
	}
}
