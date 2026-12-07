package sse

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriterFramesMatchOpenAIShape(t *testing.T) {
	rec := httptest.NewRecorder()
	w, ok := New(rec)
	if !ok {
		t.Fatal("ResponseRecorder should expose http.Flusher")
	}
	w.Send(map[string]any{"choices": []any{}})
	w.SendEvent("response.created", map[string]any{"type": "response.created"})
	w.Done()

	if got := rec.Header().Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q", got)
	}
	body := rec.Body.String()
	wantData := "data: {\"choices\":[]}\n\n"
	wantEvent := "event: response.created\ndata: {\"type\":\"response.created\"}\n\n"
	wantDone := "data: [DONE]\n\n"
	for _, want := range []string{wantData, wantEvent, wantDone} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q\nbody:\n%s", want, body)
		}
	}
	if !strings.HasSuffix(body, wantDone) {
		t.Fatalf("stream must end with the OpenAI terminator, body:\n%s", body)
	}
}

func TestNewRefusesNonFlushingWriter(t *testing.T) {
	if _, ok := New(nonFlusher{}); ok {
		t.Fatal("a writer without http.Flusher must be rejected so the caller can fall back")
	}
}

type nonFlusher struct{ h http.Header }

func (n nonFlusher) Header() http.Header {
	if n.h == nil {
		n.h = http.Header{}
	}
	return n.h
}
func (nonFlusher) Write(p []byte) (int, error) { return len(p), nil }
func (nonFlusher) WriteHeader(int)             {}
