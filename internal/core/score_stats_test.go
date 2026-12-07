package core

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 评分必须可复核：每一项相加应等于总分，选中的模型带内/带外与质量带一致。
func TestScoreBreakdownIsAuditable(t *testing.T) {
	cfg := `{"providers":[
	  {"name":"p","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"models":[
	    {"name":"cheap","display":"Cheap","quality":0.55,"cost":0.001,"latency_ms":900,"max_context":200000},
	    {"name":"strong","display":"Strong","quality":0.70,"cost":0.5,"latency_ms":100,"max_context":200000}
	  ]}
	]}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	p := reg.Providers["p"]

	ranked := reg.rankModels(p, 100, IntentChat)
	if len(ranked) != 2 || ranked[0].Name != "cheap" {
		t.Fatalf("chat ranking should put cheap first, got %+v", ranked)
	}
	for _, m := range ranked {
		b := m.Breakdown
		if b.Intent != string(IntentChat) {
			t.Fatalf("%s: intent not recorded: %+v", m.Name, b)
		}
		sum := b.BandBase + b.CostTerm + b.LatencyTerm - b.HealthPenalty
		if math.Abs(sum-b.Score) > 1e-9 {
			t.Fatalf("%s: terms %v do not add up to score %v", m.Name, sum, b.Score)
		}
		if !b.InBand {
			t.Fatalf("%s: both chat candidates are inside the 55%% band: %+v", m.Name, b)
		}
	}

	// code 的质量带只有 15%：cheap 出带，band_base 必须变成 -10+quality
	ranked = reg.rankModels(p, 100, IntentCode)
	if ranked[0].Name != "strong" {
		t.Fatalf("code ranking should put strong first, got %+v", ranked)
	}
	var cheap, strong ScoreBreakdown
	for _, m := range ranked {
		switch m.Name {
		case "cheap":
			cheap = m.Breakdown
		case "strong":
			strong = m.Breakdown
		}
	}
	if cheap.InBand || math.Abs(cheap.BandBase-(-10+0.55)) > 1e-9 {
		t.Fatalf("cheap should be out of band with base -9.45: %+v", cheap)
	}
	if !strong.InBand || strong.BandBase != 0 || strong.Score <= cheap.Score {
		t.Fatalf("strong should win inside the band: strong=%+v cheap=%+v", strong, cheap)
	}
}

// 意图聚合要把每个比率的分子都留下：tokens、缓存、错误、平均分。
func TestStatsIntentNumerators(t *testing.T) {
	p := filepath.Join(t.TempDir(), "stats.jsonl")
	t.Setenv("XYLEM_STATS", p)
	resetStatsForTest()

	score := ScoreBreakdown{Intent: "chat", Score: 0.75, InBand: true, CostTerm: 0.75}
	RecordRequest(&ChatRequest{Model: "auto", Intent: "chat"},
		&ChatResponse{Model: "m", Route: &RouteDecision{Provider: "p", Model: "m", Score: score},
			Usage: Usage{PromptTokens: 100, CompletionTokens: 10, CachedTokens: 80}}, nil, 2*time.Millisecond)
	RecordRequest(&ChatRequest{Model: "auto", Intent: "chat"}, nil, errors.New("boom"), time.Millisecond)

	snap := GetStats()
	st, ok := snap.IntentStats["chat"]
	if !ok {
		t.Fatalf("intent_stats missing chat: %+v", snap.IntentStats)
	}
	if st.Requests != 2 || st.Errors != 1 {
		t.Fatalf("requests/errors wrong: %+v", st)
	}
	if st.TokensIn != 100 || st.TokensOut != 10 || st.CachedIn != 80 {
		t.Fatalf("token numerators wrong: %+v", st)
	}
	if st.ScoreSamples != 1 || math.Abs(st.AvgScore-0.75) > 1e-9 {
		t.Fatalf("avg score wrong: %+v", st)
	}
	if snap.ByIntent["chat"] != 2 {
		t.Fatalf("by_intent should stay compatible: %+v", snap.ByIntent)
	}
	if len(snap.Recent) != 2 || snap.Recent[1].Score == nil || snap.Recent[1].Score.Score != 0.75 {
		t.Fatalf("ledger should carry the winning score: %+v", snap.Recent)
	}

	// 落盘 JSON 里也要有分数，重放后仍能算平均分
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"intent_stats"`) || !strings.Contains(string(raw), `"avg_score"`) {
		t.Fatalf("snapshot JSON missing intent_stats: %s", raw)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"score":`) || !strings.Contains(string(data), `"cost_term":0.75`) {
		t.Fatalf("stats line missing score breakdown: %s", data)
	}

	resetStatsMemoryForTest()
	snap = GetStats()
	if got := snap.IntentStats["chat"]; got.Requests != 2 || math.Abs(got.AvgScore-0.75) > 1e-9 {
		t.Fatalf("reload lost intent numerators: %+v", got)
	}
}
