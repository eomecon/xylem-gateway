package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateLegacyConfig(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("AI_GATEWAY_CONFIG", "")
	t.Chdir(work)

	if got := DefaultRegistryPath(); got != filepath.Join(home, ".xylem", "config.json") {
		t.Fatalf("default path should live under ~/.xylem, got %s", got)
	}

	legacy := filepath.Join(work, "config.json")
	if err := os.WriteFile(legacy, []byte(`{"providers":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if note := MigrateLegacyConfig(); note == "" {
		t.Fatal("expected migration note")
	}
	dst := filepath.Join(home, ".xylem", "config.json")
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("config not migrated: %v", err)
	}
	if st, err := os.Stat(dst); err == nil && st.Mode().Perm() != 0o600 {
		t.Fatalf("migrated config should be 0600, got %v", st.Mode().Perm())
	}
	// Migrated content must be valid JSON.
	var cf configFile
	data, err := os.ReadFile(dst)
	if err != nil || json.Unmarshal(data, &cf) != nil {
		t.Fatalf("migrated file should be valid JSON, got %q (err %v)", data, err)
	}
	if note := MigrateLegacyConfig(); note != "" {
		t.Fatalf("second call should be no-op, got %q", note)
	}
}

func TestConfigToFileSortsProviders(t *testing.T) {
	reg := &ModelRegistry{Providers: map[string]*ProviderConfig{}}
	for _, name := range []string{"zeta", "alpha", "mike", "bravo"} {
		reg.Providers[name] = &ProviderConfig{Name: name, Models: []ModelConfig{{Name: name + "-model"}}}
	}
	// 连跑多次：map 遍历顺序随机，排序后每次都必须一致。
	for i := 0; i < 5; i++ {
		cf := configToFile(reg)
		got := make([]string, len(cf.Providers))
		for j, p := range cf.Providers {
			got[j] = p.Name
		}
		want := []string{"alpha", "bravo", "mike", "zeta"}
		for j := range want {
			if got[j] != want[j] {
				t.Fatalf("run %d: providers not sorted: got %v want %v", i, got, want)
			}
		}
	}
}

func TestDefaultRegistryPathRespectsEnv(t *testing.T) {
	t.Setenv("AI_GATEWAY_CONFIG", "/tmp/custom.json")
	if got := DefaultRegistryPath(); got != "/tmp/custom.json" {
		t.Fatalf("env override ignored: %s", got)
	}
}
