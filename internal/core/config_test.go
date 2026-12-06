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

func TestDefaultRegistryPathRespectsEnv(t *testing.T) {
	t.Setenv("AI_GATEWAY_CONFIG", "/tmp/custom.json")
	if got := DefaultRegistryPath(); got != "/tmp/custom.json" {
		t.Fatalf("env override ignored: %s", got)
	}
}
