package protocol

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// upstreamOK is a fake OpenAI upstream that answers every request.
func upstreamOK(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-1", "model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "pong"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 4, "completion_tokens": 3, "total_tokens": 7},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// initRegistry installs a registry with one OpenAI provider pointing at base.
func initRegistry(t *testing.T, base string) {
	t.Helper()
	reg, err := core.LoadRegistry(writeConfig(t, buildConfig(base)))
	if err != nil {
		t.Fatal(err)
	}
	core.InitRegistry(reg)
}

// TestHandleResponsesEndToEnd proves the Codex CLI entry answers with a
// Responses object.
func TestHandleResponsesEndToEnd(t *testing.T) {
	srv := upstreamOK(t)
	initRegistry(t, srv.URL)

	r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"gpt-4o","input":"ping"}`))
	w := httptest.NewRecorder()
	HandleResponses(w, r)

	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if out["object"] != "response" {
		t.Fatalf("want object=response, got %+v", out)
	}
	if out["status"] != "completed" {
		t.Fatalf("want status=completed, got %v", out["status"])
	}
	output := out["output"].([]any)
	if len(output) != 1 {
		t.Fatalf("want 1 output item, got %d", len(output))
	}
	item := output[0].(map[string]any)
	if item["type"] != "message" {
		t.Fatalf("want a message item, got %v", item["type"])
	}
	content := item["content"].([]any)
	part := content[0].(map[string]any)
	if part["text"] != "pong" {
		t.Fatalf("bad text: %+v", part)
	}
	usage := out["usage"].(map[string]any)
	if usage["input_tokens"] != float64(4) || usage["output_tokens"] != float64(3) {
		t.Fatalf("bad usage: %+v", usage)
	}
}

// TestHandleResponsesRejectsBadJSON proves a malformed body is a 400 in the
// OpenAI error shape.
func TestHandleResponsesRejectsBadJSON(t *testing.T) {
	srv := upstreamOK(t)
	initRegistry(t, srv.URL)

	r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":`))
	w := httptest.NewRecorder()
	HandleResponses(w, r)

	if w.Code != 400 {
		t.Fatalf("want 400, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	errObj, ok := out["error"].(map[string]any)
	if !ok {
		t.Fatalf("no error object: %s", w.Body.String())
	}
	if errObj["code"] != "bad_request" {
		t.Fatalf("want code=bad_request, got %+v", errObj)
	}
}

// TestHandleResponsesRequiresInput proves a request without input is a 400,
// not an upstream call with an empty prompt.
func TestHandleResponsesRequiresInput(t *testing.T) {
	srv := upstreamOK(t)
	initRegistry(t, srv.URL)

	r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"gpt-4o"}`))
	w := httptest.NewRecorder()
	HandleResponses(w, r)

	if w.Code != 400 {
		t.Fatalf("want 400, got %d: %s", w.Code, w.Body.String())
	}
}

// TestHandleResponsesStream proves stream:true produces the Responses event
// sequence Codex consumes.
func TestHandleResponsesStream(t *testing.T) {
	srv := upstreamOK(t)
	initRegistry(t, srv.URL)

	r := httptest.NewRequest("POST", "/v1/responses",
		strings.NewReader(`{"model":"gpt-4o","input":"ping","stream":true}`))
	w := httptest.NewRecorder()
	HandleResponses(w, r)

	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("want text/event-stream, got %q", ct)
	}
	body := w.Body.String()
	for _, want := range []string{
		"response.created",
		"response.output_item.added",
		"response.output_text.delta",
		"response.output_text.done",
		"response.completed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing event %q:\n%s", want, body)
		}
	}
}

// TestHandleResponsesUpstreamError proves an upstream failure surfaces as an
// error body, not a half-built response object.
func TestHandleResponsesUpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
	}))
	defer srv.Close()
	initRegistry(t, srv.URL)

	r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"gpt-4o","input":"ping"}`))
	w := httptest.NewRecorder()
	HandleResponses(w, r)

	if w.Code < 400 {
		t.Fatalf("want an error status, got %d: %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if _, ok := out["error"]; !ok {
		t.Fatalf("no error object: %s", w.Body.String())
	}
}

// TestAnthropicUnauthorizedShape proves the Anthropic 401 body is the
// Anthropic error shape, not the OpenAI one.
func TestAnthropicUnauthorizedShape(t *testing.T) {
	out := AnthropicUnauthorized()
	if out["type"] != "error" {
		t.Fatalf("want type=error, got %+v", out)
	}
	errObj := out["error"].(map[string]any)
	if errObj["type"] != "authentication_error" {
		t.Fatalf("want authentication_error, got %+v", errObj)
	}
	if errObj["message"] == "" {
		t.Fatalf("no message: %+v", errObj)
	}
}

// TestAnthropicErrorShapes proves the error type follows the error kind: an
// upstream failure is an api_error, a missing model is a not_found_error, and
// anything else is an invalid_request_error.
func TestAnthropicErrorShapes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"upstream", &core.UpstreamError{Message: "boom"}, "api_error"},
		{"not found", &core.NotFoundError{Message: "no such model"}, "not_found_error"},
		{"bad request", &core.BadRequestError{Message: "bad"}, "invalid_request_error"},
	}
	for _, c := range cases {
		out := AnthropicError(c.err)
		if out["type"] != "error" {
			t.Fatalf("%s: want type=error, got %+v", c.name, out)
		}
		errObj := out["error"].(map[string]any)
		if errObj["type"] != c.want {
			t.Fatalf("%s: want %s, got %v", c.name, c.want, errObj["type"])
		}
	}
}

// TestAnthropicResponseIsAMessageObject proves the Anthropic response carries
// the type and role fields the Messages API defines: a response without them
// is not a valid Messages object.
func TestAnthropicResponseIsAMessageObject(t *testing.T) {
	resp := &core.ChatResponse{
		ID:    "msg_1",
		Model: "claude-sonnet",
		Choices: []core.ChatChoice{{
			Message:      core.Message{Role: "assistant", Content: "pong"},
			FinishReason: "stop",
		}},
	}
	out := ToAnthropicResponse(resp)
	if out["type"] != "message" {
		t.Fatalf("want type=message, got %+v", out)
	}
	if out["role"] != "assistant" {
		t.Fatalf("want role=assistant, got %+v", out)
	}
}

// TestChunkString proves the SSE text splitter: empty input yields nothing,
// short text stays whole, long text is cut into chunks of n.
func TestChunkString(t *testing.T) {
	if got := chunkString("", 10); got != nil {
		t.Fatalf("empty input = %v, want nil", got)
	}
	got := chunkString("abc", 10)
	if len(got) != 1 || got[0] != "abc" {
		t.Fatalf("short text = %v", got)
	}
	got = chunkString("abcdefghijklmno", 5)
	if len(got) != 3 {
		t.Fatalf("want 3 chunks, got %d: %v", len(got), got)
	}
	if got[0] != "abcde" || got[2] != "klmno" {
		t.Fatalf("bad chunks: %v", got)
	}
	// The chunks must reassemble into the original.
	joined := strings.Join(got, "")
	if joined != "abcdefghijklmno" {
		t.Fatalf("reassembled = %q", joined)
	}
}

// TestTextOf proves the Responses content reader handles both shapes: a plain
// string and a block array.
func TestTextOf(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain string", `"hello"`, "hello"},
		{"block array", `[{"type":"input_text","text":"a"},{"type":"output_text","text":"b"}]`, "ab"},
		{"empty", ``, ""},
		{"other shape", `{"type":"x"}`, ""},
	}
	for _, c := range cases {
		if got := textOf(json.RawMessage(c.in)); got != c.want {
			t.Fatalf("%s: textOf = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestResponsesToolChoiceForwarded proves the tool choice reaches the upstream
// request: without it the model picks its own tool and the agent loop stalls.
func TestResponsesToolChoiceForwarded(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-1", "model": "gpt-4o",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "pong"}, "finish_reason": "stop"},
			},
		})
	}))
	defer srv.Close()
	initRegistry(t, srv.URL)

	r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(
		`{"model":"gpt-4o","input":"ping","tool_choice":"required",
		  "tools":[{"type":"function","name":"Bash","description":"run","parameters":{"type":"object"}}]}`))
	w := httptest.NewRecorder()
	HandleResponses(w, r)

	if w.Code != 200 {
		t.Fatalf("want 200, got %d: %s", w.Code, w.Body.String())
	}
	if body["tool_choice"] == nil {
		t.Fatalf("tool_choice not forwarded: %+v", body)
	}
	tools, ok := body["tools"].([]any)
	if !ok || len(tools) == 0 {
		t.Fatalf("tools not forwarded: %+v", body)
	}
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "Bash" {
		t.Fatalf("tool name lost: %+v", fn)
	}
}
