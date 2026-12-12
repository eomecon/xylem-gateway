package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// cacheProbe is a stand-in Anthropic upstream that keeps the /messages body it was sent, so a test
// can assert on the exact payload the gateway produced.
type cacheProbe struct {
	srv    *httptest.Server
	stream bool
	mu     sync.Mutex
	body   []byte
}

func newCacheProbe(t *testing.T, stream bool) *cacheProbe {
	t.Helper()
	p := &cacheProbe{stream: stream}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.body = body
		p.mu.Unlock()
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, `event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet","usage":{"input_tokens":5}}}`+"\n\n")
			io.WriteString(w, `event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`+"\n\n")
			io.WriteString(w, `event: message_stop`+"\n"+`data: {"type":"message_stop"}`+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","model":"claude-sonnet","content":[{"type":"text","text":"ok"}],`+
			`"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

// raw returns the request body as received, as text.
func (p *cacheProbe) raw(t *testing.T) string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.body) == 0 {
		t.Fatal("upstream received no body")
	}
	return string(p.body)
}

// payload returns the request body decoded.
func (p *cacheProbe) payload(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(p.raw(t)), &out); err != nil {
		t.Fatalf("decode upstream body: %v", err)
	}
	return out
}

// markOf returns the cache_control of one map, or nil.
func markOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return nil
	}
	cc, _ := m["cache_control"].(map[string]any)
	return cc
}

// lastBlockMark returns the cache_control on the last content block of one serialized turn.
func lastBlockMark(turn any) map[string]any {
	m, _ := turn.(map[string]any)
	if m == nil {
		return nil
	}
	blocks, _ := m["content"].([]any)
	if len(blocks) == 0 {
		return nil
	}
	return markOf(blocks[len(blocks)-1])
}

// claudeCodeRequest is the shape Claude Code sends: a system block array, tools, and a marker on
// the last block of some turns.
func claudeCodeRequest(mode string) *ChatRequest {
	return &ChatRequest{
		Model:     "claude-sonnet",
		MaxTokens: 64,
		CacheMode: mode,
		CacheTTL:  "5m",
		Cache: &CacheIntent{
			System:      true,
			Tools:       true,
			Breakpoints: []int{3},
			TTL:         "5m",
		},
		Messages: []Message{
			{Role: "system", Content: "you are a coding agent"},
			{Role: "user", Content: "list files"},
			{Role: "assistant", Content: "running ls"},
			{Role: "user", Content: "and now the parent"},
		},
		Tools: json.RawMessage(`[
			{"type":"function","function":{"name":"Bash","description":"run",
			 "parameters":{"type":"object","properties":{"command":{"type":"string"}}}}},
			{"type":"function","function":{"name":"Read","description":"read",
			 "parameters":{"type":"object","properties":{"path":{"type":"string"}}}}}
		]`),
	}
}

// drive runs one request through the client under test and returns the payload the upstream saw.
func driveCacheProbe(t *testing.T, req *ChatRequest, stream bool) map[string]any {
	t.Helper()
	probe := newCacheProbe(t, stream)
	client := NewAnthropicChatClient(probe.srv.URL, 5000)
	if stream {
		if err := client.Stream(context.Background(), req, "", func(Chunk) error { return nil }); err != nil {
			t.Fatalf("stream: %v", err)
		}
	} else {
		if _, err := client.ChatWithTools(context.Background(), req.Model, req, ""); err != nil {
			t.Fatalf("chat: %v", err)
		}
	}
	return probe.payload(t)
}

// TestAnthropicUpstreamReceivesClientCacheMarkers is the P0 point: a marker the client put on the
// system prefix, on the tool definitions and on a turn has to reach the upstream, unchanged in
// meaning and place. It used to be dropped at three hops in a row.
func TestAnthropicUpstreamReceivesClientCacheMarkers(t *testing.T) {
	for _, stream := range []bool{true, false} {
		name := "one-shot"
		if stream {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			got := driveCacheProbe(t, claudeCodeRequest(CacheModeAuto), stream)

			// system: as a block array whose last (only) block carries the marker
			sys, ok := got["system"].([]any)
			if !ok || len(sys) != 1 {
				t.Fatalf("system should become a block array to hold a marker, got %T %v", got["system"], got["system"])
			}
			if block := sys[0].(map[string]any); block["text"] != "you are a coding agent" {
				t.Fatalf("system text lost: %v", block)
			}
			if cc := markOf(sys[0]); cc == nil || cc["type"] != "ephemeral" || cc["ttl"] != "5m" {
				t.Fatalf("system marker missing or wrong: %v", sys[0])
			}

			// tools: marker on the last definition only
			tools, _ := got["tools"].([]any)
			if len(tools) != 2 {
				t.Fatalf("tools = %v", got["tools"])
			}
			if markOf(tools[0]) != nil {
				t.Fatalf("first tool definition must stay unmarked: %v", tools[0])
			}
			if cc := markOf(tools[1]); cc == nil || cc["type"] != "ephemeral" {
				t.Fatalf("last tool definition not marked: %v", tools[1])
			}

			// messages: order preserved, marker on the turn the client marked
			msgs, _ := got["messages"].([]any)
			if len(msgs) != 3 {
				t.Fatalf("messages = %v", msgs)
			}
			wantRoles := []string{"user", "assistant", "user"}
			for i, want := range wantRoles {
				if role := msgs[i].(map[string]any)["role"]; role != want {
					t.Fatalf("message %d role = %v, want %v (messages reordered?)", i, role, want)
				}
			}
			if lastBlockMark(msgs[0]) != nil || lastBlockMark(msgs[1]) != nil {
				t.Fatalf("unmarked turns must stay unmarked: %v / %v", msgs[0], msgs[1])
			}
			if cc := lastBlockMark(msgs[2]); cc == nil || cc["type"] != "ephemeral" {
				t.Fatalf("breakpoint not placed on the marked turn: %v", msgs[2])
			}
		})
	}
}

// TestAnthropicCacheModeOffSendsNoCacheField is the regression guard: cache.mode=off has to produce
// exactly the body the gateway sent before this feature existed.
func TestAnthropicCacheModeOffSendsNoCacheField(t *testing.T) {
	req := claudeCodeRequest(CacheModeOff)
	probe := newCacheProbe(t, true)
	client := NewAnthropicChatClient(probe.srv.URL, 5000)
	if err := client.Stream(context.Background(), req, "", func(Chunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	raw := probe.raw(t)
	if strings.Contains(raw, "cache_control") {
		t.Fatalf("mode=off must not send cache_control, body: %s", raw)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["system"].(string); !ok {
		t.Fatalf("mode=off must keep system a plain string, got %T", got["system"])
	}
}

// TestAnthropicCacheAutoInjectsRequestLevelMarker covers the documented auto behaviour when the
// client marked nothing: one request-level cache_control (Anthropic's automatic caching).
func TestAnthropicCacheAutoInjectsRequestLevelMarker(t *testing.T) {
	req := claudeCodeRequest(CacheModeAuto)
	req.Cache = nil
	got := driveCacheProbe(t, req, true)

	if cc := markOf(got); cc == nil || cc["type"] != "ephemeral" || cc["ttl"] != "5m" {
		t.Fatalf("auto mode should send a request-level marker, got %v", got["cache_control"])
	}
	if _, ok := got["system"].(string); !ok {
		t.Fatalf("request-level marker must not reshape system, got %T", got["system"])
	}
	if strings.Count(cacheJSON(t, got), "cache_control") != 1 {
		t.Fatalf("auto injection must add exactly one marker, body: %s", cacheJSON(t, got))
	}
}

// TestAnthropicCachePassthroughAddsNothing proves passthrough is predictable: no client marker,
// no marker on the wire.
func TestAnthropicCachePassthroughAddsNothing(t *testing.T) {
	req := claudeCodeRequest(CacheModePassthrough)
	req.Cache = nil
	probe := newCacheProbe(t, true)
	client := NewAnthropicChatClient(probe.srv.URL, 5000)
	if err := client.Stream(context.Background(), req, "", func(Chunk) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if raw := probe.raw(t); strings.Contains(raw, "cache_control") {
		t.Fatalf("passthrough must not invent markers: %s", raw)
	}
}

func cacheJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestAnthropicStreamUsageCarriesCacheRead proves the streaming parser reads the cache counts
// Anthropic puts next to input_tokens (they are excluded from it).
func TestAnthropicStreamUsageCarriesCacheRead(t *testing.T) {
	chunk, err := parseAnthropicChunk(sseEvent{Data: `{"type":"message_start","message":{"id":"msg_1","model":"m",` +
		`"usage":{"input_tokens":20,"cache_read_input_tokens":800,"cache_creation_input_tokens":30}}}`})
	if err != nil {
		t.Fatal(err)
	}
	if chunk.Usage == nil {
		t.Fatal("message_start usage was dropped")
	}
	if chunk.Usage.CachedTokens != 800 || chunk.Usage.CacheWriteTokens != 30 {
		t.Fatalf("cache counts lost: %+v", chunk.Usage)
	}
	// Anthropic's input_tokens excludes the cache, the internal prompt total includes it
	if chunk.Usage.PromptTokens != 850 {
		t.Fatalf("prompt total = %d, want 850 (20 in + 800 read + 30 written)", chunk.Usage.PromptTokens)
	}
}

// TestMergeUsageKeepsCacheReadFromMessageStart pins the merge rule: Anthropic reports the cache on
// message_start and the output on message_delta, so the last event must not erase the first.
func TestMergeUsageKeepsCacheReadFromMessageStart(t *testing.T) {
	start := &Usage{PromptTokens: 850, CachedTokens: 800, CacheWriteTokens: 30, TotalTokens: 850}
	delta := &Usage{PromptTokens: 0, CompletionTokens: 12, TotalTokens: 12}
	got := mergeUsage(start, delta)
	if got.CachedTokens != 800 || got.CacheWriteTokens != 30 {
		t.Fatalf("cache counts erased by the delta event: %+v", got)
	}
	if got.CompletionTokens != 12 || got.PromptTokens != 850 || got.TotalTokens != 862 {
		t.Fatalf("merge produced %+v", got)
	}
}

// TestStatsDistinguishCacheMissFromUnsupported covers the two misses the ledger has to tell apart:
// a local miss (nothing read, but the upstream wrote the prefix) and an upstream that reports no
// cache at all (nothing read, nothing written).
func TestStatsDistinguishCacheMissFromUnsupported(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", path)
	resetStatsForTest()

	req := &ChatRequest{Model: "claude-sonnet", Source: "anthropic", Client: "Claude Code"}
	RecordStreamRequest(req, &StreamResult{Model: "claude-sonnet",
		Usage: &Usage{PromptTokens: 900, CompletionTokens: 10, CacheWriteTokens: 900}},
		nil, 5*time.Millisecond)
	RecordStreamRequest(req, &StreamResult{Model: "claude-sonnet",
		Usage: &Usage{PromptTokens: 900, CompletionTokens: 10}},
		nil, 5*time.Millisecond)

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("stats file not written: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 ledger lines, got %d: %s", len(lines), data)
	}
	var miss, unsupported RequestLog
	if err := json.Unmarshal([]byte(lines[0]), &miss); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &unsupported); err != nil {
		t.Fatal(err)
	}
	if miss.CacheWrite != 900 || miss.CachedIn != 0 {
		t.Fatalf("local miss should carry cache_write=900 and no cached_in: %+v", miss)
	}
	if !strings.Contains(lines[0], `"cache_write":900`) || strings.Contains(lines[0], `"cached_in"`) {
		t.Fatalf("local miss line is not distinguishable: %s", lines[0])
	}
	if unsupported.CacheWrite != 0 || unsupported.CachedIn != 0 {
		t.Fatalf("unsupported upstream should carry neither field: %+v", unsupported)
	}
	if strings.Contains(lines[1], `"cache_write"`) || strings.Contains(lines[1], `"cached_in"`) {
		t.Fatalf("unsupported line must name no cache at all: %s", lines[1])
	}
}
