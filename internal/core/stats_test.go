package core

import (
	"testing"
	"time"
)

func TestStatsRecordAndSnapshot(t *testing.T) {
	resetStatsForTest()
	req := &ChatRequest{Model: "xylem-auto-1.1", Source: "anthropic"}
	resp := &ChatResponse{
		Model: "m1",
		Usage: Usage{PromptTokens: 10, CompletionTokens: 5},
		Route: &RouteDecision{Provider: "p", Model: "m1"},
	}
	RecordRequest(req, resp, nil, 42*time.Millisecond)
	RecordRequest(req, nil, &BadRequestError{Message: "boom"}, 3*time.Millisecond)
	RecordRejected("openai", "curl", "", "invalid api key")

	s := GetStats()
	if s.Total != 3 || s.OK != 1 || s.Err != 2 {
		t.Fatalf("unexpected counters: %+v", s)
	}
	if s.ByClient["Claude Code"] != 0 && s.ByClient["curl"] != 1 {
		t.Fatalf("unexpected client counts: %+v", s.ByClient)
	}
	if s.BySource["anthropic"] != 2 || s.BySource["openai"] != 1 {
		t.Fatalf("unexpected source counts: %+v", s.BySource)
	}
	if s.ByModel["p/m1"] != 1 {
		t.Fatalf("unexpected model counts: %+v", s.ByModel)
	}
	if len(s.Recent) != 3 {
		t.Fatalf("want 3 recent logs, got %d", len(s.Recent))
	}
	// 最新在前
	if s.Recent[0].Status != "rejected" || s.Recent[2].Status != "ok" {
		t.Fatalf("recent order wrong: %+v", s.Recent)
	}
	ok := s.Recent[2]
	if ok.Provider != "p" || ok.Model != "m1" || ok.Requested != "xylem-auto-1.1" || ok.LatencyMs != 42 {
		t.Fatalf("route info not recorded: %+v", ok)
	}
	if ok.TokensIn != 10 || ok.TokensOut != 5 {
		t.Fatalf("tokens not recorded: %+v", ok)
	}
	resetStatsForTest()
}

func TestStatsRingBufferCaps(t *testing.T) {
	resetStatsForTest()
	for i := 0; i < maxRecentLogs+25; i++ {
		RecordRejected("openai", "curl", "", "x")
	}
	s := GetStats()
	if len(s.Recent) != maxRecentLogs {
		t.Fatalf("want recent capped at %d, got %d", maxRecentLogs, len(s.Recent))
	}
	if s.Total != int64(maxRecentLogs+25) {
		t.Fatalf("total should keep counting: %d", s.Total)
	}
	resetStatsForTest()
}
