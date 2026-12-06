package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHermesCurrentParsesModelBlock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	cfg := `model:
  default: deepseek-v4.1-flash
  provider: opencode
  base_url: https://opencode.ai/zen/go/v1
  api_mode: chat_completions
kanban:
  review_dispatch: true
`
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	model, base := hermesCurrent()
	if model != "deepseek-v4.1-flash" || base != "https://opencode.ai/zen/go/v1" {
		t.Fatalf("unexpected parse: model=%q base=%q", model, base)
	}
}

func TestUpsertEnvKeepsOtherLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("A=1\nXYLEM_GATEWAY_KEY=old\nB=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := upsertEnv(path, "XYLEM_GATEWAY_KEY", "new"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	want := "A=1\nXYLEM_GATEWAY_KEY=new\nB=2\n"
	if string(got) != want {
		t.Fatalf("unexpected env file:\n%s", got)
	}

	if err := upsertEnv(path, "XYLEM_GATEWAY_KEY", "later"); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if string(got) != "A=1\nXYLEM_GATEWAY_KEY=later\nB=2\n" {
		t.Fatalf("value not replaced: %s", got)
	}
}

func TestHermesApplyDryRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HERMES_HOME", dir)
	res, err := hermesApply(ApplyOptions{GatewayURL: "http://127.0.0.1:10178", APIKey: "k", Model: "auto", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Path != filepath.Join(dir, "config.yaml") {
		t.Fatalf("unexpected path: %s", res.Path)
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); !os.IsNotExist(err) {
		t.Fatal("dry-run must not write .env")
	}
}
