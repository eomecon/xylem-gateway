package main

import (
	"bytes"
	"go/format"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The generated shape is the contract with app/serve.go: mount(mux) plus one
// HandleFunc per manifest entry, parameters read through r.PathValue. Lock it so a
// refactor cannot silently reshuffle it.
func TestRenderMount(t *testing.T) {
	got := renderMount([]route{
		{Method: "GET", Path: "/health", Handler: "Health"},
		{Method: "DELETE", Path: "/api/providers/{name}", Handler: "DeleteProvider"},
	})
	if !strings.HasPrefix(got, header+"package main\n") {
		t.Fatalf("header must abut package clause: %q", got[:80])
	}
	for _, want := range []string{
		"\tmux.HandleFunc(\"GET /health\", httpapi.Health)\n",
		"\tmux.HandleFunc(\"DELETE /api/providers/{name}\", func(w http.ResponseWriter, r *http.Request) {\n" +
			"\t\thttpapi.DeleteProvider(w, r, r.PathValue(\"name\"))\n\t})\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	// The output must already be gofmt-clean, otherwise --check fails forever.
	if _, err := format.Source([]byte(got)); err != nil {
		t.Fatalf("generated code does not parse: %v\n%s", err, got)
	}
}

// A manifest entry the generator cannot honour must fail before anything is
// written: a bad method, a path that is not rooted, malformed or duplicate
// parameters, a handler that is not exported Go code, or a duplicate route.
func TestValidateRejectsBadManifest(t *testing.T) {
	cases := []struct {
		name string
		in   []route
		want string
	}{
		{"empty path", []route{{Method: "GET", Handler: "Health"}}, "empty \"path\""},
		{"relative path", []route{{Method: "GET", Path: "health", Handler: "Health"}}, "must start with /"},
		{"query in path", []route{{Method: "GET", Path: "/api/models?x=1", Handler: "Health"}}, "must not contain spaces, ? or #"},
		{"bad method", []route{{Method: "FETCH", Path: "/health", Handler: "Health"}}, "not a supported HTTP method"},
		{"unexported handler", []route{{Method: "GET", Path: "/health", Handler: "health"}}, "exported Go identifier"},
		{"bad handler", []route{{Method: "GET", Path: "/health", Handler: "Get-Health"}}, "exported Go identifier"},
		{"empty handler", []route{{Method: "GET", Path: "/health", Handler: ""}}, "exported Go identifier"},
		{"unbalanced brace", []route{{Method: "GET", Path: "/api/{name", Handler: "Health"}}, "unbalanced or invalid parameter"},
		{"duplicate param", []route{{Method: "GET", Path: "/a/{name}/b/{name}", Handler: "Health"}}, "repeats parameter {name}"},
		{"duplicate route", []route{
			{Method: "GET", Path: "/health", Handler: "Health"},
			{Method: "GET", Path: "/health", Handler: "Other"},
		}, "duplicates route"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validate(c.in)
			if err == nil {
				t.Fatalf("validate accepted %+v", c.in)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error %q does not mention %q", err, c.want)
			}
		})
	}

	if err := validate([]route{
		{Method: "GET", Path: "/health", Handler: "Health"},
		{Method: "DELETE", Path: "/api/providers/{name}", Handler: "DeleteProvider"},
	}); err != nil {
		t.Fatalf("validate rejected the real manifest shape: %v", err)
	}
}

// A rejected manifest must not touch the filesystem.
func TestRunRejectsBadManifestWithoutWriting(t *testing.T) {
	root := newRepo(t, `{"routes":[{"method":"GET","path":"../evil","handler":"Evil"}]}`)
	t.Chdir(root)

	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 1 {
		t.Fatalf("run on bad manifest: got %d, want 1 (stderr %q)", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "must start with /") {
		t.Fatalf("stderr does not explain the rejection: %q", errOut.String())
	}
	if _, err := os.Stat(filepath.Join(root, "app", genFile)); !os.IsNotExist(err) {
		t.Fatalf("bad manifest still wrote %s: %v", genFile, err)
	}
}

// --check must fail on missing/drifted output, generate must fix it, and a second
// check must pass.
func TestRunGeneratesAndChecks(t *testing.T) {
	root := newRepo(t, `{"routes":[
		{"method":"GET","path":"/health","handler":"Health","desc":"health"},
		{"method":"POST","path":"/api/models","handler":"PostModels","desc":"models"}
	]}`)
	t.Chdir(root)

	var out, errOut bytes.Buffer
	if code := run([]string{"--check"}, &out, &errOut); code != 1 {
		t.Fatalf("check on missing output: got %d, want 1", code)
	}
	if !strings.Contains(out.String(), "routes_gen.go") {
		t.Fatalf("check did not name the stale file: %q", out.String())
	}

	out.Reset()
	if code := run(nil, &out, &errOut); code != 0 {
		t.Fatalf("generate: got %d, want 0 (stderr %q)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "routes generated") {
		t.Fatalf("generate summary: %q", out.String())
	}

	out.Reset()
	if code := run([]string{"--check"}, &out, &errOut); code != 0 {
		t.Fatalf("check after generate: got %d, want 0 (%q)", code, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "routes ok (2)" {
		t.Fatalf("clean check output: %q", out.String())
	}

	// drift in the generated file is detected
	mustWrite(t, filepath.Join(root, "app", genFile), "// edited by hand\n")
	out.Reset()
	if code := run([]string{"--check"}, &out, &errOut); code != 1 {
		t.Fatalf("check on drift: got %d, want 1", code)
	}
	if !strings.Contains(out.String(), "routes_gen.go") {
		t.Fatalf("drift not named: %q", out.String())
	}
}

// findRoot keys off go.mod, so it works from a subdirectory and refuses to run
// outside a module instead of generating into whatever directory is at hand.
func TestFindRootUsesModuleRoot(t *testing.T) {
	root := newRepo(t, `{"routes":[]}`)
	sub := filepath.Join(root, "docs", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)

	got, err := findRoot()
	if err != nil {
		t.Fatalf("findRoot from subdirectory: %v", err)
	}
	if got != root {
		t.Fatalf("findRoot = %q, want %q", got, root)
	}

	outside := t.TempDir()
	t.Chdir(outside)
	if _, err := findRoot(); err == nil || !strings.Contains(err.Error(), "no go.mod") {
		t.Fatalf("findRoot outside a module: err = %v", err)
	}

	// a module without a route manifest is a mistake worth naming
	bare := t.TempDir()
	mustWrite(t, filepath.Join(bare, "go.mod"), "module example.com/bare\n")
	t.Chdir(bare)
	if _, err := findRoot(); err == nil || !strings.Contains(err.Error(), "has no routes/routes.json") {
		t.Fatalf("findRoot without manifest: err = %v", err)
	}
}

func TestRunRejectsUnknownFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"--nope"}, &out, &errOut); code != 2 {
		t.Fatalf("unknown flag: got %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), `unknown argument: "--nope" (see --help)`) {
		t.Fatalf("stderr: %q", errOut.String())
	}
}

// newRepo builds a minimal module: go.mod plus the route manifest.
func newRepo(t *testing.T, manifestJSON string) string {
	t.Helper()
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "go.mod"), "module example.com/xylem\n")
	mustWrite(t, filepath.Join(root, "routes", "routes.json"), manifestJSON)
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
