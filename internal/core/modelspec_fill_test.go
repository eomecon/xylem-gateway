package core

import (
	"os"
	"path/filepath"
	"testing"
)

// The table is synced data, not code: the test writes the same shape that
// `xylem models sync` produces, then checks the registry fills what is missing.
const localTable = `{"version":2,"source":"test","models":[
  {"id":"claude-sonnet-4-6","input":1000000,"output":64000,"image":true},
  {"id":"claude-haiku-4-5","input":200000,"output":64000,"image":true},
  {"id":"glm-5.3","display":"GLM-5.3","input":1000000,"output":131072,"image":false},
  {"id":"deepseek-v4.1-flash","display":"DeepSeek V4.1 Flash","input":1000000,"output":384000,"image":true}]}`

func TestLoadRegistryFillsModelSpecs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".xylem"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".xylem", "models.json"), []byte(localTable), 0o600); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "config.json")
	cfg := `{
	  "api_key": "k",
	  "providers": [{
	    "name": "p",
	    "api_type": "anthropic",
	    "base_url": "http://127.0.0.1:9",
	    "models": [
	      {"name": "claude-sonnet-4-6"},
	      {"name": "claude-haiku-4-5", "max_context": 12345},
	      {"name": "totally-unknown-model"},
	      {"name": "coding-zhipu/glm-5.3"},
	      {"name": "opencode/deepseek-v4.1-flash"}
	    ]
	  }]
	}`
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		t.Fatalf("LoadRegistry: %v", err)
	}
	models := reg.Providers["p"].Models

	// Nothing configured: every field comes from the synced table.
	if m := models[0]; m.MaxContext != 1000000 || m.MaxOutput != 64000 {
		t.Fatalf("specs not filled: %+v", m)
	} else if m.SupportsImage == nil || !*m.SupportsImage {
		t.Fatalf("image flag not filled: %+v", m)
	}

	// An explicit value wins; only the missing ones get filled.
	if m := models[1]; m.MaxContext != 12345 || m.MaxOutput != 64000 {
		t.Fatalf("explicit max_context was overwritten or output not filled: %+v", m)
	}

	// Unknown models stay untouched instead of inventing numbers.
	if m := models[2]; m.MaxContext != 0 || m.MaxOutput != 0 || m.SupportsImage != nil {
		t.Fatalf("unknown model was given values: %+v", m)
	}

	// Provider-prefixed names ("coding-zhipu/glm-5.3") resolve on the bare model.
	if m := models[3]; m.MaxContext != 1000000 || m.MaxOutput != 131072 {
		t.Fatalf("prefixed model not filled: %+v", m)
	} else if m.SupportsImage == nil || *m.SupportsImage {
		t.Fatalf("prefixed model image flag wrong: %+v", m)
	}

	// The table carries the human name too, so configs need no display field.
	if m := models[4]; m.Display != "DeepSeek V4.1 Flash" || m.MaxOutput != 384000 {
		t.Fatalf("display/limits not filled: %+v", m)
	}
}
