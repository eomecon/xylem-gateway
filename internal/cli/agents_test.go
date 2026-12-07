package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// claudeApply used to hide the alias behind a native Claude model ID (ANTHROPIC_MODEL=claude-* plus
// a modelOverrides entry). It now writes the alias itself and only cleans that indirection up, so
// this test pins the migration of an existing config and the idempotency of the rewrite.
func TestClaudeApplyWritesAliasAndDropsModelOverrides(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	old := `{
  "env": {"ANTHROPIC_MODEL": "claude-sonnet-4-6", "ANTHROPIC_BASE_URL": "http://old:10178"},
  "model": "claude-sonnet-4-6",
  "modelOverrides": {"claude-sonnet-4-6": "xylem-v1", "claude-opus-4-6": "deepseek-v4.1-pro"},
  "modelPicker": {"options": [{"behavesAs": "claude-sonnet-4-6", "model": "deepseek-v4.1-flash"}]}
}`
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_SETTINGS", p)

	opts := ApplyOptions{GatewayURL: "http://127.0.0.1:10178"}
	res, err := claudeApply(opts)
	if err != nil {
		t.Fatal(err)
	}

	var d map[string]any
	if err := json.Unmarshal([]byte(res.Content), &d); err != nil {
		t.Fatalf("written config is not valid JSON: %v", err)
	}
	env, _ := d["env"].(map[string]any)
	if got, _ := env["ANTHROPIC_MODEL"].(string); got != AutoAlias {
		t.Fatalf("ANTHROPIC_MODEL = %q, want %q", got, AutoAlias)
	}
	// The alias entry is gone; unrelated overrides are someone else's business and must survive.
	ov, _ := d["modelOverrides"].(map[string]any)
	if _, ok := ov["claude-sonnet-4-6"]; ok {
		t.Fatalf("alias override must be removed, got %v", ov)
	}
	if got, _ := ov["claude-opus-4-6"].(string); got != "deepseek-v4.1-pro" {
		t.Fatalf("unrelated override must survive, got %v", ov)
	}
	// User picker rows are untouched — setup declares no behaviour for the alias.
	picker, _ := d["modelPicker"].(map[string]any)
	rows, _ := picker["options"].([]any)
	if len(rows) != 1 {
		t.Fatalf("picker rows must not be added or removed, got %v", rows)
	}

	// Second run must be a no-op: same file, no reported changes.
	again, err := claudeApply(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Changes) != 0 {
		t.Fatalf("re-apply should not change anything, got %v", again.Changes)
	}

	// Non-dry runs land on disk.
	if _, err := claudeApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178", DryRun: false}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(b, &onDisk); err != nil {
		t.Fatal(err)
	}
	denv, _ := onDisk["env"].(map[string]any)
	if got, _ := denv["ANTHROPIC_MODEL"].(string); got != AutoAlias {
		t.Fatalf("on-disk ANTHROPIC_MODEL = %q", got)
	}
}

func TestAliasDefaultsToAutoAlias(t *testing.T) {
	if got := (Agent{}).Alias(ApplyOptions{}); got != AutoAlias {
		t.Fatalf("empty model should map to %q, got %q", AutoAlias, got)
	}
	if got := (Agent{}).Alias(ApplyOptions{Model: "auto"}); got != AutoAlias {
		t.Fatalf(`"auto" should map to %q, got %q`, AutoAlias, got)
	}
	if got := (Agent{}).Alias(ApplyOptions{Model: "glm-5.3"}); got != "glm-5.3" {
		t.Fatalf("concrete model must be kept, got %q", got)
	}
}
