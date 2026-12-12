package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eomecon/xylem/internal/core"
)

// halfStreamingClient delivers one chunk and then reports that the upstream
// cannot stream. That is the shape of a half-open upstream (or of a provider
// configured for streaming that answers a later call with a plain body): the
// client already has part of the answer, and the one-shot fallback still has a
// whole answer available.
//
// Chat returns a different text than Stream on purpose: if the handler replays
// the one-shot answer after having delivered a chunk, the body contains both
// texts and the client renders two answers.
type halfStreamingClient struct{}

func (halfStreamingClient) Chat(ctx context.Context, model string, messages []core.Message, maxTokens int, temperature float64, headers map[string]string, apiKey string) (*core.ChatResponse, error) {
	return &core.ChatResponse{
		ID:    "chatcmpl-replay",
		Model: model,
		Choices: []core.ChatChoice{{
			Index:        0,
			Message:      core.Message{Role: "assistant", Content: "FULL-ANSWER"},
			FinishReason: "stop",
		}},
	}, nil
}

func (halfStreamingClient) Stream(ctx context.Context, req *core.ChatRequest, apiKey string, fn func(core.Chunk) error) error {
	if err := fn(core.Chunk{ID: "chatcmpl-part", Model: req.Model, Content: "PART"}); err != nil {
		return err
	}
	return core.ErrNotStreamable
}

// initHalfStreamRegistry installs a registry whose only provider is served by
// halfStreamingClient. The base URL is never dialed: the client is replaced.
func initHalfStreamRegistry(t *testing.T) {
	t.Helper()
	// The failing attempt updates cooldown state; keep it off the real
	// ~/.xylem/cooldown.json.
	t.Setenv("XYLEM_COOLDOWN", filepath.Join(t.TempDir(), "cooldown.json"))
	initStreamRegistry(t, "http://127.0.0.1:1", "")
	reg := core.CurrentRegistry()
	if reg == nil {
		t.Fatal("no registry installed")
	}
	reg.Clients["openai-gpt"] = halfStreamingClient{}
}

// postStream drives one streaming entry and returns the full body.
func postStream(t *testing.T, handler http.HandlerFunc, path, payload string) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	defer srv.Close()
	resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _, _ := readStream(t, resp)
	return body
}

// assertNoReplay checks that the one-shot answer stayed out of the stream and
// that the stream closed exactly once.
func assertNoReplay(t *testing.T, body, terminator string) {
	t.Helper()
	if !strings.Contains(body, "PART") {
		t.Fatalf("the chunk that already reached the client is missing\n%s", body)
	}
	if strings.Contains(body, "FULL-ANSWER") {
		t.Fatalf("the whole answer was replayed after a chunk had been delivered\n%s", body)
	}
	if n := strings.Count(body, terminator); n != 1 {
		t.Fatalf("%q appears %d times, want 1\n%s", terminator, n, body)
	}
}

// TestChatCompletionsNoReplayAfterPartialStream proves the chat entry closes
// the stream instead of replaying the answer when ErrNotStreamable arrives
// after a chunk reached the client.
func TestChatCompletionsNoReplayAfterPartialStream(t *testing.T) {
	initHalfStreamRegistry(t)
	body := postStream(t, ChatCompletions, "/v1/chat/completions",
		`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	assertNoReplay(t, body, "[DONE]")
}

// TestMessagesNoReplayAfterPartialStream is the same rule for the Anthropic
// entry: message_stop once, no replayed answer.
func TestMessagesNoReplayAfterPartialStream(t *testing.T) {
	initHalfStreamRegistry(t)
	body := postStream(t, Messages, "/v1/messages",
		`{"model":"gpt-4o","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)
	assertNoReplay(t, body, "event: message_stop")
}

// TestResponsesNoReplayAfterPartialStream is the same rule for the Responses
// entry: response.completed once, no replayed answer.
func TestResponsesNoReplayAfterPartialStream(t *testing.T) {
	initHalfStreamRegistry(t)
	body := postStream(t, Responses, "/v1/responses",
		`{"model":"gpt-4o","stream":true,"input":"hi"}`)
	assertNoReplay(t, body, "event: response.completed")
}
