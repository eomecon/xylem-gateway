// Package release holds the release-artifact helpers shared by the installer
// script and the self-updater: verifying a downloaded archive against the
// release's checksums.txt.
//
// Both paths must verify: an installer that trusts the download silently
// installs a tampered binary, and the self-updater replaces the running
// executable — a corrupted or swapped archive there is worse than a failed
// upgrade.
package release

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ParseChecksums parses a `sha256sum` style file: one line per asset, the
// 64-hex digest, then whitespace, then the file name. The name may be prefixed
// with "*" (binary mode) or contain a leading "./". A line that does not carry
// a digest is skipped rather than failing the whole file: release tools append
// extra annotations there.
func ParseChecksums(data []byte) map[string]string {
	out := map[string]string{}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(fields[0])
		if len(digest) != 64 {
			continue
		}
		if _, err := hex.DecodeString(digest); err != nil {
			continue
		}
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		name = strings.TrimPrefix(name, "./")
		if name == "" {
			continue
		}
		out[filepath.Base(name)] = digest
	}
	return out
}

// FileSHA256 returns the hex SHA-256 digest of the file at path.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyFile checks the file at path against the expected digest. The expected
// digest must be the one published for the file's own name.
func VerifyFile(path, expected string) error {
	if expected == "" {
		return fmt.Errorf("no checksum published for %s", filepath.Base(path))
	}
	got, err := FileSHA256(path)
	if err != nil {
		return err
	}
	if got != strings.ToLower(expected) {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", filepath.Base(path), got, expected)
	}
	return nil
}

// VerifyAgainst checksums.txt for the file at path: it looks up the file's
// base name in the parsed checksums and verifies the digest.
//
// A missing name in checksums.txt is an error, not a pass: the release is
// expected to publish one line per asset, so an absent line means the download
// is not the artifact the release intended.
func VerifyAgainst(checksums map[string]string, path string) error {
	name := filepath.Base(path)
	expected, ok := checksums[name]
	if !ok {
		return fmt.Errorf("no checksum published for %s", name)
	}
	return VerifyFile(path, expected)
}

// VerifyBytes checks the downloaded content of the named asset against the
// parsed checksums. It is the in-memory counterpart of VerifyAgainst, for the
// paths that never write the archive to disk.
func VerifyBytes(checksums map[string]string, name string, data []byte) error {
	expected, ok := checksums[filepath.Base(name)]
	if !ok {
		return fmt.Errorf("no checksum published for %s", name)
	}
	got := sha256.Sum256(data)
	gotHex := hex.EncodeToString(got[:])
	if gotHex != strings.ToLower(expected) {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", name, gotHex, expected)
	}
	return nil
}
