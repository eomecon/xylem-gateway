// Package sse frames Server-Sent Events for the gateway's two streaming
// entries. Both entries share the same three duties — the text/event-stream
// headers, one marshal+write+flush per frame, and the terminator — and getting
// any of them wrong (a missing Flush is invisible in tests that read the whole
// body afterwards) breaks clients long after the change.
package sse

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Writer writes SSE frames and flushes after each one.
type Writer struct {
	w http.ResponseWriter
	f http.Flusher
}

// New writes the SSE response headers and returns a writer. When the handler
// does not expose http.Flusher (or the request is HTTP/1.0 without streaming)
// the caller gets false and must fall back to a plain JSON response: writing
// event-stream frames nobody can flush just hangs the client.
func New(w http.ResponseWriter) (*Writer, bool) {
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	return &Writer{w: w, f: f}, true
}

// Send writes a data-only frame (the OpenAI chat chunk shape).
func (s *Writer) Send(payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	s.frame(data)
}

// SendEvent writes a named frame (the OpenAI Responses event shape).
func (s *Writer) SendEvent(event string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, data)
	s.f.Flush()
}

// Done writes the OpenAI terminator. Responses streams end with an event of
// their own instead, so only the chat entry calls this.
func (s *Writer) Done() {
	fmt.Fprint(s.w, "data: [DONE]\n\n")
	s.f.Flush()
}

func (s *Writer) frame(data []byte) {
	fmt.Fprintf(s.w, "data: %s\n\n", data)
	s.f.Flush()
}
