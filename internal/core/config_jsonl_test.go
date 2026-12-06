package core

import "testing"

const sampleJSONL = `{"type":"meta","api_key":"***","language":"zh"}
{"type":"routing","preference_order":["a"],"fallback_chain":["a"],"strategy":"priority","preference":"balanced"}
{"type":"provider","name":"a","api_type":"openai","base_url":"https://a/v1","api_key":"***","timeout_ms":1000}
{"type":"account","provider":"a","name":"primary","api_key":"***","weight":2}
{"type":"model","provider":"a","name":"m1","display":"M1","quality":0.8,"cost":0.01,"latency_ms":300,"max_context":64000}
{"type":"model","provider":"a","name":"m2","enabled":false}
`

func TestParseJSONL(t *testing.T) {
	cf, err := parseConfigData([]byte(sampleJSONL))
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if cf.APIKey != "***" || cf.Language != "zh" {
		t.Fatalf("meta not parsed: %+v", cf)
	}
	if len(cf.Providers) != 1 {
		t.Fatalf("want 1 provider, got %d", len(cf.Providers))
	}
	p := cf.Providers[0]
	if p.Name != "a" || p.TimeoutMs != 1000 || len(p.Accounts) != 1 || len(p.Models) != 2 {
		t.Fatalf("provider not parsed: %+v", p)
	}
	if p.Accounts[0].Weight != 2 || p.Models[1].Enabled == nil || *p.Models[1].Enabled {
		t.Fatalf("account/model flags not parsed: %+v", p)
	}
}

func TestParseLegacyJSONStillWorks(t *testing.T) {
	legacy := `{"api_key":"k","providers":[{"name":"a","api_type":"openai","base_url":"https://a/v1","models":[{"name":"m"}]}]}`
	cf, err := parseConfigData([]byte(legacy))
	if err != nil {
		t.Fatalf("legacy parse failed: %v", err)
	}
	if cf.APIKey != "k" || len(cf.Providers) != 1 || len(cf.Providers[0].Models) != 1 {
		t.Fatalf("legacy config not parsed: %+v", cf)
	}
}
