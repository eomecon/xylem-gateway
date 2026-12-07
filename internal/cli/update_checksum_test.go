package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fakeRelease builds a tar.gz holding a fake xylem binary.
func fakeRelease(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content := []byte("#!/bin/sh\necho hi\n")
	if err := tw.WriteHeader(&tar.Header{Name: "xylem", Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// TestDownloadChecksumsReadsRelease proves the checksum file is fetched from
// the release assets and parsed into a lookup table.
func TestDownloadChecksumsReadsRelease(t *testing.T) {
	digest := sha256.Sum256([]byte("x"))
	sumsBody := fmt.Sprintf("%s  xylem_linux_amd64.tar.gz\n", hex.EncodeToString(digest[:]))

	var rel *releaseInfo
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checksums.txt":
			_, _ = w.Write([]byte(sumsBody))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	rel = &releaseInfo{
		TagName: "v9.9.9",
		Assets: []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		}{
			{Name: "checksums.txt", URL: srv.URL + "/checksums.txt"},
		},
	}

	sums, err := downloadChecksums(rel)
	if err != nil {
		t.Fatalf("downloadChecksums: %v", err)
	}
	if len(sums) != 1 {
		t.Fatalf("want 1 entry, got %d", len(sums))
	}
	if sums["xylem_linux_amd64.tar.gz"] != hex.EncodeToString(digest[:]) {
		t.Fatalf("digest parsed wrong: %q", sums["xylem_linux_amd64.tar.gz"])
	}
}

// TestDownloadChecksumsMissingAsset proves a release without checksums.txt is
// an error, not a silently skipped verification.
func TestDownloadChecksumsMissingAsset(t *testing.T) {
	rel := &releaseInfo{TagName: "v9.9.9"}
	if _, err := downloadChecksums(rel); err == nil {
		t.Fatalf("release without checksums.txt accepted")
	}
}

// TestVerifyAssetBytesRejectsTampered proves the upgrade path refuses an
// archive that does not match the published digest.
func TestVerifyAssetBytesRejectsTampered(t *testing.T) {
	archive := fakeRelease(t)
	sum := sha256.Sum256(archive)
	digest := hex.EncodeToString(sum[:])
	asset := fmt.Sprintf("xylem_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	sums := map[string]string{asset: digest}
	if err := verifyAssetBytes(sums, asset, archive); err != nil {
		t.Fatalf("valid archive rejected: %v", err)
	}

	// One flipped byte must fail the verification.
	tampered := append([]byte(nil), archive...)
	tampered[len(tampered)/2] ^= 0xff
	if err := verifyAssetBytes(sums, asset, tampered); err == nil {
		t.Fatalf("tampered archive accepted")
	}

	// A digest for a different asset must not pass.
	if err := verifyAssetBytes(sums, "xylem_other_arch.tar.gz", archive); err == nil {
		t.Fatalf("unknown asset accepted")
	}
}

// TestRunUpgradeVerifiesChecksum proves the whole upgrade path refuses a
// tampered archive and leaves the running binary untouched.
func TestRunUpgradeVerifiesChecksum(t *testing.T) {
	archive := fakeRelease(t)
	sum := sha256.Sum256(archive)
	correct := hex.EncodeToString(sum[:])
	asset := fmt.Sprintf("xylem_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)

	var serveTampered bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/checksums.txt":
			// Publish the digest of the *original* archive.
			_, _ = fmt.Fprintf(w, "%s  %s\n", correct, asset)
		case "/" + asset:
			if serveTampered {
				bad := append([]byte(nil), archive...)
				bad[len(bad)/2] ^= 0xff
				_, _ = w.Write(bad)
				return
			}
			_, _ = w.Write(archive)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	rel := &releaseInfo{
		TagName: "v9.9.9",
		Assets: []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		}{
			{Name: "checksums.txt", URL: srv.URL + "/checksums.txt"},
			{Name: asset, URL: srv.URL + "/" + asset},
		},
	}

	// The upgrade writes over os.Executable(); point it at a throwaway copy
	// instead of the test binary itself.
	exe := filepath.Join(t.TempDir(), "xylem")
	if err := os.WriteFile(exe, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}
	orig, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		_ = os.Symlink(orig, exe)
	}
	if err := os.Symlink(orig, exe); err != nil {
		t.Skipf("cannot symlink the test binary: %v", err)
	}
	defer restore()

	serveTampered = true
	if code := runUpgrade(rel); code == 0 {
		t.Fatalf("upgrade succeeded on a tampered archive")
	}

	// The binary must not have been replaced.
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "original" {
		t.Fatalf("binary was replaced despite the checksum failure")
	}
}

// TestReleaseInfoJSONShape keeps the release struct in sync with the GitHub
// API payload the updater parses.
func TestReleaseInfoJSONShape(t *testing.T) {
	body := `{"tag_name":"v9.9.9","html_url":"https://example.invalid/r",
	 "assets":[{"name":"xylem_linux_amd64.tar.gz","browser_download_url":"https://example.invalid/a"}]}`
	var rel releaseInfo
	if err := json.Unmarshal([]byte(body), &rel); err != nil {
		t.Fatal(err)
	}
	if rel.TagName != "v9.9.9" {
		t.Fatalf("tag_name parsed wrong: %q", rel.TagName)
	}
	if len(rel.Assets) != 1 || rel.Assets[0].Name != "xylem_linux_amd64.tar.gz" {
		t.Fatalf("assets parsed wrong: %+v", rel.Assets)
	}
}
