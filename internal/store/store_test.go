package store

import (
	"context"
	"strings"
	"testing"

	"github.com/eomecon/xylem-gateway/internal/core"
)

func TestOpenDisabledReturnsNoSink(t *testing.T) {
	cfg := Config{Enable: false}
	sink, err := Open(context.Background(), cfg, func(string, ...any) {})
	if err != nil {
		t.Fatalf("disabled config should not error: %v", err)
	}
	if sink != nil {
		t.Fatal("disabled config should return nil sink")
	}
}

func TestOpenUnreachableDegrades(t *testing.T) {
	// DB 连不上时降级：nil sink、nil error、一条警告，网关照常工作。
	var warns []string
	warnf := func(format string, args ...any) { warns = append(warns, format) }
	cfg := Config{Enable: true, Endpoint: "ws://127.0.0.1:1"}
	sink, err := Open(context.Background(), cfg, warnf)
	if err != nil {
		t.Fatalf("unreachable db should degrade, not error: %v", err)
	}
	if sink != nil {
		t.Fatal("unreachable db should return nil sink")
	}
	if len(warns) == 0 {
		t.Fatal("degradation should be logged")
	}
}

func TestOpenNonLoopbackAnonymousWarns(t *testing.T) {
	// 非 loopback + 无凭据：警告但不阻止（可能是内网受信环境），随后因不可达降级。
	var warns []string
	warnf := func(format string, args ...any) { warns = append(warns, format) }
	cfg := Config{Enable: true, Endpoint: "ws://10.0.0.99:20202"}
	sink, err := Open(context.Background(), cfg, warnf)
	if err != nil {
		t.Fatalf("connection failure is not fatal: %v", err)
	}
	if sink != nil {
		t.Fatal("unreachable endpoint should return nil sink")
	}
	found := false
	for _, w := range warns {
		if strings.Contains(w, "not loopback") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected non-loopback warning, got: %v", warns)
	}
}

func TestRecordIDDeterministic(t *testing.T) {
	l := core.RequestLog{
		Time:      "2026-12-09 10:00:00",
		Source:    "openai",
		Client:    "codex",
		Requested: "auto",
		Provider:  "p",
		Model:     "m",
		LatencyMs: 123,
	}
	a := recordID(l)
	b := recordID(l)
	if a != b {
		t.Fatalf("same content must hash to same id: %v vs %v", a, b)
	}
	c := recordID(core.RequestLog{
		Time:      l.Time,
		Source:    l.Source,
		Client:    l.Client,
		Requested: l.Requested,
		Provider:  l.Provider,
		Model:     l.Model,
		LatencyMs: l.LatencyMs + 1,
	})
	if a == c {
		t.Fatal("different latency must produce different id")
	}
}

func TestToRecordOptionalFields(t *testing.T) {
	l := core.RequestLog{
		Time:      "2026-12-09 10:00:00",
		Source:    "openai",
		Client:    "codex",
		Requested: "auto",
		Provider:  "p",
		Model:     "m",
		Status:    "ok",
		LatencyMs: 100,
		TokensIn:  10,
		TokensOut: 20,
	}
	rec, err := toRecord(l)
	if err != nil {
		t.Fatalf("toRecord: %v", err)
	}
	if _, ok := rec["error"]; ok {
		t.Fatal("empty error must be omitted, not stored as empty string")
	}
	if _, ok := rec["cached_in"]; ok {
		t.Fatal("zero cached_in must be omitted")
	}
	if _, ok := rec["intent"]; ok {
		t.Fatal("empty intent must be omitted")
	}
	if _, ok := rec["score"]; ok {
		t.Fatal("nil score must be omitted")
	}
	if _, ok := rec["time"]; !ok {
		t.Fatal("time must be present")
	}
}

func TestToRecordRejectsBadTime(t *testing.T) {
	if _, err := toRecord(core.RequestLog{Time: "garbage"}); err == nil {
		t.Fatal("bad timestamp must be rejected so the batch skips the row")
	}
}

func TestFakeSink(t *testing.T) {
	f := &Fake{}
	if err := f.Ping(context.Background()); err != nil {
		t.Fatalf("fake ping: %v", err)
	}
	logs := []core.RequestLog{{Time: "2026-12-09 10:00:00"}, {Time: "2026-12-09 10:00:01"}}
	if err := f.UpsertBatch(context.Background(), logs); err != nil {
		t.Fatalf("fake upsert: %v", err)
	}
	if len(f.Batches) != 1 || len(f.Batches[0]) != 2 {
		t.Fatalf("fake did not record batch: %v", f.Batches)
	}
	if f.PingCalls != 1 {
		t.Fatalf("ping calls: %d", f.PingCalls)
	}
	if err := f.Close(context.Background()); err != nil {
		t.Fatalf("fake close: %v", err)
	}
	if f.CloseCalls != 1 {
		t.Fatalf("close calls: %d", f.CloseCalls)
	}
}
