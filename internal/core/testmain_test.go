package core

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points statistics persistence at a temp file so tests never touch
// the real ~/.xylem/stats.jsonl.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "xylem-core-test")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XYLEM_STATS", filepath.Join(dir, "stats.jsonl"))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
