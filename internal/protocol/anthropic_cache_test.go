package protocol

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eomecon/xylem/internal/core"
)

// The Anthropic entry is where the cache markers used to die: anthropicBlock had no CacheControl
// field, so json.Unmarshal silently dropped every one of them and the upstream never cached
// anything. These tests pin the parse side and the two-round behaviour the design document asks
// for (docs/design/prompt-caching.md, P0).

// claudeCodeBody is the request shape Claude Code sends: system as a block array, tool
// definitions, and a cache_control marker on the last block of the stable prefix.
func claudeCodeBody(round int) string {
	system := `[{"type":"text","text":"You are Claude Code."},` +
		`{"type":"text","text":"Working directory: /repo","cache_control":{"type":"ephemeral"}}]`
	tools := `[{"name":"Bash","description":"run a command",` +
		`"input_schema":{"type":"object","properties":{"command":{"type":"string"}}}},` +
		`{"name":"Read","description":"read a file",` +
		`"input_schema":{"type":"object","properties":{"path":{"type":"string"}}},` +
		`"cache_control":{"type":"ephemeral","ttl":"5m"}}]`
	msgs := `[{"role":"user","content":[{"type":"text","text":"list the files",` +
		`"cache_control":{"type":"ephemeral"}}]}]`
	if round > 1 {
		msgs = `[{"role":"user","content":[{"type":"text","text":"list the files"}]},` +
			`{"role":"assistant","content":[{"type":"text","text":"a.go b.go"}]},` +
			`{"role":"user","content":[{"type":"text","text":"now open a.go",` +
			`"cache_control":{"type":"ephemeral"}}]}]`
	}
	return fmt.Sprintf(`{"model":"claude-sonnet","max_tokens":256,"stream":true,`+
		`"system":%s,"tools":%s,"messages":%s}`, system, tools, msgs)
}

func TestToChatRequestCollectsCacheIntent(t *testing.T) {
	var req AnthropicIncomingRequest
	if err := json.Unmarshal([]byte(claudeCodeBody(1)), &req); err != nil {
		t.Fatal(err)
	}
	chat, err := ToChatRequest(&req)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Cache == nil {
		t.Fatal("cache_control markers were dropped by the entry parse")
	}
	if !chat.Cache.System {
		t.Fatal("system marker not collected")
	}
	if !chat.Cache.Tools {
		t.Fatal("tools marker not collected")
	}
	// messages: [system, user] — the marker was on the only turn, now index 1 after the fold
	if len(chat.Cache.Breakpoints) != 1 || chat.Cache.Breakpoints[0] != 1 {
		t.Fatalf("breakpoints = %v, want [1]", chat.Cache.Breakpoints)
	}
	if chat.Cache.TTL != "5m" {
		t.Fatalf("ttl = %q, want 5m (taken from the client's marker)", chat.Cache.TTL)
	}
	// the normalisation itself must not reorder or rewrite the conversation
	if len(chat.Messages) != 2 || chat.Messages[0].Role != "system" || chat.Messages[1].Content != "list the files" {
		t.Fatalf("conversation changed: %+v", chat.Messages)
	}
	if string(chat.Tools) == "" || !strings.Contains(string(chat.Tools), `"Read"`) {
		t.Fatalf("tools changed: %s", chat.Tools)
	}
}

// TestToChatRequestRequestLevelCacheControl covers the top-level marker: it means "automatic
// caching", i.e. one breakpoint following the conversation, so it is recorded as such.
func TestToChatRequestRequestLevelCacheControl(t *testing.T) {
	body := `{"model":"claude-sonnet","max_tokens":64,"cache_control":{"type":"ephemeral"},` +
		`"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"hello"}]}`
	var req AnthropicIncomingRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	chat, err := ToChatRequest(&req)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Cache == nil || !chat.Cache.Explicit {
		t.Fatalf("request-level marker not recorded: %+v", chat.Cache)
	}
	if len(chat.Cache.Breakpoints) != 1 || chat.Cache.Breakpoints[0] != len(chat.Messages)-1 {
		t.Fatalf("breakpoints = %v, want the last message (%d)", chat.Cache.Breakpoints, len(chat.Messages)-1)
	}
}

// TestToChatRequestWithoutMarkersLeavesIntentNil keeps the common case untouched: a client that
// asks for no caching produces no intent, and only cache.mode=auto then adds anything.
func TestToChatRequestWithoutMarkersLeavesIntentNil(t *testing.T) {
	body := `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`
	var req AnthropicIncomingRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	chat, err := ToChatRequest(&req)
	if err != nil {
		t.Fatal(err)
	}
	if chat.Cache != nil {
		t.Fatalf("intent should stay nil without markers, got %+v", chat.Cache)
	}
}

// prefixCacheUpstream is a recorded fixture that behaves like Anthropic's prefix cache: the first
// time it sees a tools+system prefix it writes it (cache_creation_input_tokens), afterwards it
// reads it (cache_read_input_tokens). It also keeps every request body, so the test can prove the
// markers actually arrived instead of assuming it.
type prefixCacheUpstream struct {
	srv    *httptest.Server
	mu     sync.Mutex
	bodies []string
	seen   map[string]bool
	tokens int
}

func newPrefixCacheUpstream(t *testing.T, prefixTokens int) *prefixCacheUpstream {
	t.Helper()
	u := &prefixCacheUpstream{seen: map[string]bool{}, tokens: prefixTokens}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			System   json.RawMessage `json:"system"`
			Tools    json.RawMessage `json:"tools"`
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &payload)
		// the cacheable prefix is tools + system, exactly like the real thing
		key := string(payload.Tools) + "\x00" + string(payload.System)
		u.mu.Lock()
		u.bodies = append(u.bodies, string(body))
		hit := u.seen[key]
		u.seen[key] = true
		tokens := u.tokens
		u.mu.Unlock()

		read, created := 0, 0
		if hit {
			read = tokens
		} else {
			created = tokens
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(event, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		}
		send("message_start", fmt.Sprintf(
			`{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet",`+
				`"usage":{"input_tokens":24,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d}}}`,
			read, created))
		send("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
		send("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`)
		send("content_block_stop", `{"type":"content_block_stop","index":0}`)
		send("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`)
		send("message_stop", `{"type":"message_stop"}`)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *prefixCacheUpstream) bodiesSeen(t *testing.T) []string {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]string, len(u.bodies))
	copy(out, u.bodies)
	return out
}

// anthropicRegistryConfig writes a config whose only provider speaks the Anthropic protocol.
func anthropicRegistryConfig(t *testing.T, baseURL string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := fmt.Sprintf(`{"providers":[{"name":"anthropic-up","api_type":"anthropic",`+
		`"base_url":"%s","timeout_ms":5000,"models":[{"name":"claude-sonnet","display":"Claude Sonnet",`+
		`"quality":0.9,"cost":0.2,"latency_ms":900,"max_context":200000}]}],`+
		`"routing":{"preference_order":["anthropic-up"]}}`, baseURL)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestTwoRoundRequestHitsUpstreamCache is the P0 acceptance case, replayed against a recorded
// fixture: two turns of the same session, the markers reach the upstream both times, and the second
// turn reports cache_read_input_tokens > 0 — through the gateway's own usage accounting, the
// client-facing stream and the ledger.
func TestTwoRoundRequestHitsUpstreamCache(t *testing.T) {
	const prefixTokens = 1024
	up := newPrefixCacheUpstream(t, prefixTokens)
	reg, err := core.LoadRegistry(anthropicRegistryConfig(t, up.srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	core.InitRegistry(reg)

	statsBefore := len(statsLines(t))

	var usages []*core.Usage
	for round := 1; round <= 2; round++ {
		var in AnthropicIncomingRequest
		if err := json.Unmarshal([]byte(claudeCodeBody(round)), &in); err != nil {
			t.Fatalf("round %d body: %v", round, err)
		}
		chat, err := ToChatRequest(&in)
		if err != nil {
			t.Fatalf("round %d convert: %v", round, err)
		}
		chat.Source, chat.Client = "anthropic", "Claude Code"
		started := time.Now()
		res, serr := core.StreamChat(chat, func(core.Chunk) error { return nil })
		core.RecordStreamRequest(chat, res, serr, time.Since(started))
		if serr != nil {
			t.Fatalf("round %d stream: %v", round, serr)
		}
		if res.Usage == nil {
			t.Fatalf("round %d: no usage recorded", round)
		}
		usages = append(usages, res.Usage)
	}

	// 1. the upstream received the markers on both turns (this is what used to be dropped)
	bodies := up.bodiesSeen(t)
	if len(bodies) != 2 {
		t.Fatalf("upstream saw %d requests, want 2", len(bodies))
	}
	for i, body := range bodies {
		if strings.Count(body, `"cache_control"`) < 3 {
			t.Fatalf("round %d reached the upstream without its markers: %s", i+1, body)
		}
		if !strings.Contains(body, `"ttl":"5m"`) {
			t.Fatalf("round %d lost the client ttl: %s", i+1, body)
		}
	}

	// 2. first turn writes the prefix, second turn reads it
	if usages[0].CachedTokens != 0 || usages[0].CacheWriteTokens != prefixTokens {
		t.Fatalf("round 1 usage = %+v, want a cache write of %d and no read", usages[0], prefixTokens)
	}
	if usages[1].CachedTokens != prefixTokens {
		t.Fatalf("round 2 usage = %+v, want cache_read_input_tokens = %d", usages[1], prefixTokens)
	}

	// 3. the client sees the hit: message_delta carries cache_read_input_tokens
	rec := httptest.NewRecorder()
	stream, ok := NewAnthropicStream(rec, "claude-sonnet")
	if !ok {
		t.Fatal("NewAnthropicStream refused a ResponseRecorder")
	}
	stream.Finish("end_turn", usages[1])
	if !strings.Contains(rec.Body.String(), fmt.Sprintf(`"cache_read_input_tokens":%d`, prefixTokens)) {
		t.Fatalf("cache hit not reported to the client:\n%s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"input_tokens":1048`) {
		t.Fatalf("input_tokens must exclude the cached part:\n%s", rec.Body.String())
	}

	// 4. the ledger tells the miss (write, no read) from the hit (read)
	lines := statsLines(t)
	if len(lines) < statsBefore+2 {
		t.Fatalf("expected 2 new ledger lines, have %d (before %d)", len(lines), statsBefore)
	}
	miss, hit := lines[len(lines)-2], lines[len(lines)-1]
	if !strings.Contains(miss, fmt.Sprintf(`"cache_write":%d`, prefixTokens)) || strings.Contains(miss, `"cached_in"`) {
		t.Fatalf("round 1 should be logged as a local miss (cache_write, no cached_in): %s", miss)
	}
	if !strings.Contains(hit, fmt.Sprintf(`"cached_in":%d`, prefixTokens)) {
		t.Fatalf("round 2 should be logged as a hit: %s", hit)
	}
}

// statsLines reads the ledger the package's TestMain points at.
func statsLines(t *testing.T) []string {
	t.Helper()
	path := os.Getenv("XYLEM_STATS")
	if path == "" {
		t.Skip("XYLEM_STATS not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}
