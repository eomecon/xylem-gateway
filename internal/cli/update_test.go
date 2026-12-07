package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.4.0", "0.3.9", 1},
		{"v0.3.0", "0.3.0", 0},
		{"0.3.10", "0.3.9", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.2.0", "0.10.0", -1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Fatalf("compare(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
	if !newerVersion("0.3.0", "v0.4.0") {
		t.Fatal("v0.4.0 should be newer than 0.3.0")
	}
	if newerVersion("0.4.0", "v0.4.0") {
		t.Fatal("same version should not be newer")
	}
}

// TestCompareVersionsFourPart pins the four-part version scheme: the release
// versions are MAJOR.MINOR.PATCH.BUILD, so the comparison has to read a fourth
// segment and treat a missing one as 0 (2.1.0 == 2.1.0.0).
func TestCompareVersionsFourPart(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2.1.1.0", "2.1.0.0", 1},
		{"2.1.0.1", "2.1.0.0", 1},
		{"2.1.0.0", "2.1.0.0", 0},
		{"2.1.0.0", "2.1.0", 0},
		{"2.1.0", "2.1.0.0", 0},
		{"2.1.0.0", "2.1.1.0", -1},
		{"2.1.0.10", "2.1.0.9", 1},
		{"2.2.0.0", "2.1.9.9", 1},
		{"3.0.0.0", "2.9.9.9", 1},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Fatalf("compare(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
	// The build segment alone decides when the first three are equal.
	if !newerVersion("2.1.1.0", "2.1.1.1") {
		t.Fatal("2.1.1.1 should be newer than 2.1.1.0")
	}
}

func TestExtractXylem(t *testing.T) {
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
	if err := tw.WriteHeader(&tar.Header{Name: "README.md", Mode: 0o644, Size: 3, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("hi\n")); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()

	got, err := extractXylem(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("unexpected binary content: %q", got)
	}
}

func TestExtractXylemWindows(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content := []byte("MZ fake pe")
	if err := tw.WriteHeader(&tar.Header{Name: "xylem.exe", Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	tw.Write(content)
	tw.Close()
	gz.Close()

	got, err := extractXylem(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("unexpected content: %q", got)
	}
}

func TestExtractXylemMissingBinary(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "other", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	if _, err := extractXylem(bytes.NewReader(buf.Bytes())); err == nil {
		t.Fatal("expected error when the archive has no xylem binary")
	}
}
