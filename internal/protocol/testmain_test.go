package protocol

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points statistics persistence at a temp file. Tests in this package drive the real HTTP
// handlers, whose requests reach core.RecordRequest — without this they append to the user's
// ~/.xylem/stats.jsonl on every `go test` run (rows with empty source/client and the fixture model).
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "xylem-protocol-test")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XYLEM_STATS", filepath.Join(dir, "stats.jsonl"))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
