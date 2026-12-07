package core

import (
	"strings"
	"testing"
)

func TestClassifyIntent(t *testing.T) {
	long := strings.Repeat("长", intentLongMinBytes/3+10) // 每个汉字 3 字节，确保超过阈值
	cases := []struct {
		name string
		req  *ChatRequest
		want Intent
	}{
		{"empty request", &ChatRequest{}, IntentChat},
		{"plain greeting", &ChatRequest{Messages: []Message{{Role: "user", Content: "你好"}}}, IntentChat},
		{"tools present", &ChatRequest{
			Tools:    []byte(`[{"type":"function"}]`),
			Messages: []Message{{Role: "user", Content: "hi"}},
		}, IntentCode},
		{"english code talk", &ChatRequest{Messages: []Message{{Role: "user", Content: "fix this bug, the stack trace shows an error"}}}, IntentCode},
		{"chinese code talk", &ChatRequest{Messages: []Message{{Role: "user", Content: "帮我写个函数处理 json，顺便重构一下"}}}, IntentCode},
		{"analysis", &ChatRequest{Messages: []Message{{Role: "user", Content: "解释一下这个方案的权衡和优缺点"}}}, IntentReasoning},
		{"english analysis", &ChatRequest{Messages: []Message{{Role: "user", Content: "analyze the tradeoff and explain the pros and cons"}}}, IntentReasoning},
		{"long document", &ChatRequest{Messages: []Message{{Role: "user", Content: long}}}, IntentLong},
		// 只有最后一条用户消息参与判断：系统提示里的代码词汇不该把闲聊判成 code
		{"history does not leak", &ChatRequest{Messages: []Message{
			{Role: "system", Content: "you are a coding agent, fix bugs"},
			{Role: "user", Content: "今天天气怎么样"},
		}}, IntentChat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyIntent(tc.req); got != tc.want {
				t.Fatalf("classifyIntent = %s, want %s", got, tc.want)
			}
		})
	}
}

// 同一组候选，不同意图给出不同选择：chat 偏向便宜，code/reasoning 偏向质量。
func TestIntentSelectionWeights(t *testing.T) {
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

	// chat：质量带 55%，两个模型都在带内，便宜者胜
	cands, err := reg.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "你好"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "cheap" {
		t.Fatalf("chat intent should pick the cheap in-band model, got %+v", cands)
	}
	if cands[0].Model != "cheap" || cands[0].Provider != "p" {
		t.Fatalf("unexpected top candidate: %+v", cands[0])
	}

	// code：质量带只有 15%，cheap 被挤出带外，强模型胜
	req := &ChatRequest{Model: "auto", Tools: []byte(`[{"type":"function"}]`), Messages: []Message{{Role: "user", Content: "run the tests"}}}
	cands, err = reg.Select(req, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "strong" {
		t.Fatalf("code intent should pay for quality, got %+v", cands)
	}
	if req.Intent != string(IntentCode) {
		t.Fatalf("intent should be recorded on the request, got %q", req.Intent)
	}

	// reasoning：质量带 10%，同样偏向强模型
	cands, err = reg.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "分析这个方案的优缺点"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "strong" {
		t.Fatalf("reasoning intent should pay for quality, got %+v", cands)
	}
}

// 配置可以按意图覆盖权重，未写的字段保留默认。
func TestIntentPolicyOverride(t *testing.T) {
	cfg := `{"providers":[
	  {"name":"p","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"models":[
	    {"name":"cheap","display":"Cheap","quality":0.55,"cost":0.001,"latency_ms":900,"max_context":200000},
	    {"name":"strong","display":"Strong","quality":0.70,"cost":0.5,"latency_ms":100,"max_context":200000}
	  ]}
	],"routing":{"intent":{"chat":{"quality_band":0.05}}}}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	// chat 的质量带被收紧到 5%：cheap 出带，改选 strong
	cands, err := reg.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: "你好"}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "strong" {
		t.Fatalf("quality_band override should exclude the cheap model, got %+v", cands)
	}
	// 没有覆盖的字段保持默认：code 仍是 15%/0.6/0.4
	p := reg.intentPolicy(IntentCode)
	if p.QualityBand != 0.15 || p.CostWeight != 0.6 || p.LatencyWeight != 0.4 {
		t.Fatalf("unrelated defaults changed: %+v", p)
	}
}

// long 意图要求窗口足够大；窗口不足的候选会排到带外而不是被删掉。
func TestLongIntentRequiresWindow(t *testing.T) {
	cfg := `{"providers":[
	  {"name":"p","api_type":"openai","base_url":"http://127.0.0.1:1","timeout_ms":1000,"models":[
	    {"name":"small","display":"Small","quality":0.95,"cost":0.001,"latency_ms":100,"max_context":32000},
	    {"name":"big","display":"Big","quality":0.80,"cost":0.5,"latency_ms":100,"max_context":400000}
	  ]}
	]}`
	reg, err := LoadRegistry(writeConfig(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	InitRegistry(reg)
	long := strings.Repeat("长", intentLongMinBytes/3+10)
	cands, err := reg.Select(&ChatRequest{Model: "auto", Messages: []Message{{Role: "user", Content: long}}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if cands[0].Model != "big" {
		t.Fatalf("long intent must respect min_context, got %+v", cands)
	}
	if len(cands) != 2 {
		t.Fatalf("below-band candidates must stay as fallback, got %+v", cands)
	}
}
