package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestServeUILanding proves /ui/ serves the marketing landing page from the
// embedded assets (the console now lives at /ui/console/).
func TestServeUILanding(t *testing.T) {
	r := httptest.NewRequest("GET", "/ui/", nil)
	w := httptest.NewRecorder()
	ServeUI(w, r)

	if w.Code != 200 {
		t.Fatalf("want 200, got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(strings.ToLower(body), "<html") {
		t.Fatalf("not an HTML page: %.120s", body)
	}
	// The landing page carries the hero and a link into the console.
	if !strings.Contains(body, "hero") {
		t.Fatalf("landing hero missing: %.200s", body)
	}
	if !strings.Contains(body, "/ui/console/") {
		t.Fatalf("landing does not link to the console: %.200s", body)
	}
}

// TestServeUIConsole proves the console page is served under /ui/console/ from
// the embedded assets.
func TestServeUIConsole(t *testing.T) {
	r := httptest.NewRequest("GET", "/ui/console/", nil)
	w := httptest.NewRecorder()
	ServeUI(w, r)

	if w.Code != 200 {
		t.Fatalf("want 200, got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(strings.ToLower(body), "<html") {
		t.Fatalf("not an HTML page: %.120s", body)
	}
	// The console is the whole point of the embed: the page must carry the
	// navigation the UI script drives.
	if !strings.Contains(body, "sidebar-item") {
		t.Fatalf("console markup missing: %.200s", body)
	}
}

// TestServeUIAssets proves the static assets next to the index are reachable.
func TestServeUIAssets(t *testing.T) {
	for _, path := range []string{"/ui/favicon.svg", "/ui/icon-512.png", "/ui/console/style.css", "/ui/console/app.js"} {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		ServeUI(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: want 200, got %d", path, w.Code)
		}
		if w.Body.Len() == 0 {
			t.Fatalf("%s: empty body", path)
		}
	}
}

// TestServeUIMissingAsset proves an unknown asset is a 404, not a silent 200
// with the index page (which would break the console's asset loading).
func TestServeUIMissingAsset(t *testing.T) {
	r := httptest.NewRequest("GET", "/ui/no-such-file.js", nil)
	w := httptest.NewRecorder()
	ServeUI(w, r)

	if w.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d", w.Code)
	}
}
