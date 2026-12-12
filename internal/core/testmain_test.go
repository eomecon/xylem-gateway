package core

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points the runtime state files at a temp dir so tests never touch the real
// ~/.xylem. Stats was isolated from the start; cooldown.json was not, so a test that pushed a
// provider into a hard cooldown wrote that state into the user's own gateway — and the next test
// read it back, which is how a 400 "became" a served answer.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "xylem-core-test")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XYLEM_STATS", filepath.Join(dir, "stats.jsonl"))
	_ = os.Setenv("XYLEM_COOLDOWN", filepath.Join(dir, "cooldown.json"))
	_ = os.Setenv("XYLEM_TRAJECTORY", filepath.Join(dir, "trajectory.jsonl"))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
