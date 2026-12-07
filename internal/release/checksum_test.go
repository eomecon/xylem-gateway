package release

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestParseChecksums(t *testing.T) {
	// The format `sha256sum` writes: digest, two spaces, file name.
	content := "" +
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  xylem_linux_amd64.tar.gz\n" +
		"5c2c2a9e1a2d3f4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f7a8b  xylem_darwin_arm64.tar.gz\n" +
		"37e04c1dc81e6919a626c1706da56b871c20768ce1c338c7827f1bde1b332df4  *xylem_windows_amd64.tar.gz\n" +
		"c5c874949eac8f938e3f3afe7568f356c9bfe98af4cefe44df0a08e47664aa82  ./xylem_linux_arm64.tar.gz\n"
	sums := ParseChecksums([]byte(content))
	if len(sums) != 4 {
		t.Fatalf("want 4 entries, got %d: %+v", len(sums), sums)
	}
	if sums["xylem_linux_amd64.tar.gz"] != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("plain entry parsed wrong: %q", sums["xylem_linux_amd64.tar.gz"])
	}
	// The binary-mode "*" prefix must be stripped.
	if _, ok := sums["xylem_windows_amd64.tar.gz"]; !ok {
		t.Fatalf("binary-mode entry not parsed: %+v", sums)
	}
	// A leading "./" must be stripped.
	if _, ok := sums["xylem_linux_arm64.tar.gz"]; !ok {
		t.Fatalf("./-prefixed entry not parsed: %+v", sums)
	}
}

func TestParseChecksumsSkipsJunk(t *testing.T) {
	content := "" +
		"# a comment\n" +
		"\n" +
		"not-a-digest  somefile.tar.gz\n" +
		"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz  badhex.tar.gz\n" +
		"short  x.tar.gz\n"
	sums := ParseChecksums([]byte(content))
	if len(sums) != 0 {
		t.Fatalf("junk lines must be skipped, got %+v", sums)
	}
}

func TestVerifyBytes(t *testing.T) {
	data := []byte("hello xylem")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	sums := map[string]string{"xylem_linux_amd64.tar.gz": digest}
	if err := VerifyBytes(sums, "xylem_linux_amd64.tar.gz", data); err != nil {
		t.Fatalf("valid archive rejected: %v", err)
	}

	// A tampered archive must fail.
	if err := VerifyBytes(sums, "xylem_linux_amd64.tar.gz", []byte("hello xylem!")); err == nil {
		t.Fatalf("tampered archive accepted")
	}

	// A name the release does not publish must fail, not pass silently.
	if err := VerifyBytes(sums, "other.tar.gz", data); err == nil {
		t.Fatalf("unknown asset accepted")
	}
}

func TestVerifyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "xylem_linux_amd64.tar.gz")
	data := []byte("archive bytes")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	if err := VerifyFile(path, digest); err != nil {
		t.Fatalf("valid file rejected: %v", err)
	}
	if err := VerifyFile(path, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
		t.Fatalf("wrong digest accepted")
	}
	if err := VerifyFile(path, ""); err == nil {
		t.Fatalf("empty expected digest accepted")
	}
}

func TestVerifyAgainst(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "xylem_linux_amd64.tar.gz")
	data := []byte("archive bytes")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])

	sums := ParseChecksums([]byte(digest + "  xylem_linux_amd64.tar.gz\n"))
	if err := VerifyAgainst(sums, path); err != nil {
		t.Fatalf("valid file rejected: %v", err)
	}

	// The checksums file names a different asset: the download must not pass.
	other := ParseChecksums([]byte(digest + "  xylem_darwin_arm64.tar.gz\n"))
	if err := VerifyAgainst(other, path); err == nil {
		t.Fatalf("asset missing from checksums accepted")
	}
}
