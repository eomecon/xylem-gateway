package modelspec

import (
	"os"
	"path/filepath"
	"testing"
)

// A cut-down models.dev catalog: the lab's own entry plus resellers that cap
// context lower. The lab entry must win.
const upstreamFixture = `{
  "zhipuai": {"models": {
    "glm-5.3": {"id": "glm-5.3", "name": "GLM-5.3", "limit": {"context": 1000000, "output": 131072}, "modalities": {"input": ["text"]}}
  }},
  "zhipuai-cn": {"models": {
    "glm-5.3": {"id": "glm-5.3", "name": "GLM-5.3", "limit": {"context": 1048576, "output": 131072}, "modalities": {"input": ["text"]}}
  }},
  "some-reseller": {"models": {
    "glm-5.3": {"id": "glm-5.3", "name": "GLM-5.3", "limit": {"context": 200000, "output": 16384}, "modalities": {"input": ["text"]}},
    "deepseek-ai/DeepSeek-V4.1-Flash": {"id": "deepseek-ai/DeepSeek-V4.1-Flash", "name": "DeepSeek V4.1 Flash", "limit": {"context": 1000000, "output": 384000}, "modalities": {"input": ["text", "image"]}}
  }},
  "cheap-a": {"models": {
    "kimi-k3": {"id": "kimi-k3", "name": "Kimi K3", "attachment": true, "limit": {"context": 1048576, "output": 1048576}, "modalities": {"input": ["text", "image"]}},
    "deepseek-ai/DeepSeek-V4.1-Flash": {"id": "deepseek-ai/DeepSeek-V4.1-Flash", "name": "DeepSeek V4.1 Flash", "limit": {"context": 1000000, "output": 384000}, "modalities": {"input": ["text", "image"]}}
  }},
  "cheap-b": {"models": {
    "kimi-k3": {"id": "kimi-k3", "name": "Kimi K3", "attachment": true, "limit": {"context": 1048576, "output": 1048576}, "modalities": {"input": ["text", "image"]}},
    "kimi-k3:free": {"id": "kimi-k3:free", "name": "Kimi K3 (free)", "limit": {"context": 32768, "output": 8192}, "modalities": {"input": ["text"]}}
  }}
}`

func writeTemp(t *testing.T, name, raw string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSyncUpstreamPrefersLabProvider(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	src := writeTemp(t, "api.json", upstreamFixture)
	if _, n, err := Sync(src); err != nil || n != 3 {
		t.Fatalf("Sync = %d, %v; want 3 families", n, err)
	}

	// Lab entry wins over both the reseller cap and the sibling endpoint.
	spec, ok := Lookup("glm-5.3")
	if !ok || spec.Input != 1000000 || spec.Output != 131072 || spec.Image {
		t.Fatalf("glm-5.3 = %+v ok=%v", spec, ok)
	}
	if spec.Display != "GLM-5.3" {
		t.Fatalf("display = %q, want the upstream name", spec.Display)
	}

	// No lab provider: the most common listing wins, so a single outlier
	// (32768 context) cannot drag the family down.
	if spec, ok := Lookup("kimi-k3"); !ok || spec.Input != 1048576 || spec.Output != 1048576 || !spec.Image {
		t.Fatalf("kimi-k3 = %+v ok=%v", spec, ok)
	}

	// Vendor prefixes and case are stripped; image comes from modalities.
	if spec, ok := Lookup("opencode/deepseek-v4.1-flash"); !ok || spec.Input != 1000000 || spec.Output != 384000 || !spec.Image {
		t.Fatalf("deepseek-v4.1-flash = %+v ok=%v", spec, ok)
	}
}

func TestSyncAcceptsOwnTable(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	src := writeTemp(t, "table.json", `{"version":1,"models":[{"id":"synced-model","display":"Synced","input":1000,"output":200,"image":true}]}`)
	dst, n, err := Sync(src)
	if err != nil || n != 1 {
		t.Fatalf("Sync = %d, %v", n, err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("destination missing: %v", err)
	}
	if spec, ok := Lookup("synced-model"); !ok || spec.Input != 1000 || spec.Output != 200 || !spec.Image {
		t.Fatalf("synced model not usable: %+v ok=%v", spec, ok)
	}
}

func TestSyncRejectsEmptyCatalog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	src := writeTemp(t, "bad.json", `{"models":[]}`)
	if _, _, err := Sync(src); err == nil {
		t.Fatal("empty catalog should fail instead of wiping the local copy")
	}
	if _, err := os.Stat(LocalPath()); err == nil {
		t.Fatal("failed sync must not write a local table")
	}
}

// Wildcards only come from hand-written tables; the longest pattern must win.
func TestLookupPrefersLongestGlob(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	src := writeTemp(t, "table.json", `{"models":[
	  {"id":"glm-5","match":["glm-5*"],"input":200000,"output":131072},
	  {"id":"glm-5.3-flash","match":["glm-5.3-flash*"],"input":1000000,"output":131072,"image":true}]}`)
	if _, _, err := Sync(src); err != nil {
		t.Fatal(err)
	}
	if spec, ok := Lookup("glm-5.3-flash-0830"); !ok || spec.Input != 1000000 {
		t.Fatalf("longest pattern did not win: %+v ok=%v", spec, ok)
	}
	if spec, ok := Lookup("glm-5.9"); !ok || spec.Input != 200000 {
		t.Fatalf("broad pattern not used: %+v ok=%v", spec, ok)
	}
	if _, ok := Lookup("no-such-model"); ok {
		t.Fatal("unknown model should not resolve")
	}
}

// First run with nothing synced fetches once from XYLEM_MODELS_URL.
func TestEnsureLocalUsesEnvSource(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	src := writeTemp(t, "api.json", upstreamFixture)
	t.Setenv("XYLEM_MODELS_URL", src)
	n, err := EnsureLocal()
	if err != nil || n != 3 {
		t.Fatalf("EnsureLocal = %d, %v; want 3", n, err)
	}
	if _, err := EnsureLocal(); err != nil {
		t.Fatalf("second call should reuse the local table: %v", err)
	}
}

// A local table from before the sync existed is replaced, not trusted: its
// numbers were typed by hand and had no source.
func TestEnsureLocalUpgradesLegacyTable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".xylem"), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := `{"models":[{"id":"glm-5.3","input":999,"output":111}]}`
	if err := os.WriteFile(filepath.Join(home, ".xylem", "models.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	src := writeTemp(t, "api.json", upstreamFixture)
	t.Setenv("XYLEM_MODELS_URL", src)
	if n, err := EnsureLocal(); err != nil || n != 3 {
		t.Fatalf("EnsureLocal = %d, %v; want upgrade to 3", n, err)
	}
	if spec, ok := Lookup("glm-5.3"); !ok || spec.Input != 1000000 || spec.Output != 131072 {
		t.Fatalf("legacy numbers survived: %+v ok=%v", spec, ok)
	}
}
