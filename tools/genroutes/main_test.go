package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The .yap shape is part of the contract with yap: filename = route, one call in
// the body, params positional. Lock it so a refactor cannot silently reshuffle it.
func TestRenderRoute(t *testing.T) {
	got := renderRoute(route{File: "get_health.yap", Handler: "GetHealth"})
	want := header + "\n" +
		`import "github.com/eomecon/xylem-gateway/internal/httpapi"` + "\n\n" +
		"httpapi.GetHealth(this.Context.ResponseWriter, this.Context.Request)\n"
	if got != want {
		t.Fatalf("no params:\n got %q\nwant %q", got, want)
	}

	got = renderRoute(route{File: "delete_api_providers_#name.yap", Handler: "DeleteProvider", Params: []string{"name"}})
	if !strings.HasSuffix(got, `httpapi.DeleteProvider(this.Context.ResponseWriter, this.Context.Request, this.Context.Param("name"))`+"\n") {
		t.Fatalf("param not passed positionally: %q", got)
	}
}

// serve_gen.xgo must start with the header immediately followed by `package main`:
// xgo fmt strips a blank line there, and a file that changes on every format is a
// permanent --check failure.
func TestRenderServe(t *testing.T) {
	got := renderServe([]route{
		{File: "get_health.yap", Handler: "GetHealth"},
		{File: "delete_api_providers_#name.yap", Handler: "DeleteProvider", Params: []string{"name"}},
	})
	if !strings.HasPrefix(got, header+"package main\n") {
		t.Fatalf("header must abut package clause: %q", got[:80])
	}
	for _, want := range []string{"\t\t&get_health{},\n", "\t\t&delete_api_providers_name{},\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "yap.XGot_AppV2_Main(app,") != 1 {
		t.Fatalf("app registered more than once:\n%s", got)
	}
}

// A manifest entry the generator cannot honour must fail before anything is
// written: a path that escapes app/, a duplicate, a reserved or non-.yap name, a
// handler that is not exported Go code, or two files claiming one handler type.
func TestValidateRejectsBadManifest(t *testing.T) {
	cases := []struct {
		name string
		in   []route
		want string
	}{
		{"escape", []route{{File: "../../evil.yap", Handler: "Evil"}}, "bare name inside app/"},
		{"absolute", []route{{File: "/tmp/evil.yap", Handler: "Evil"}}, "bare name inside app/"},
		{"dotfile", []route{{File: ".hidden.yap", Handler: "Hidden"}}, "must not start with a dot"},
		{"no suffix", []route{{File: "health", Handler: "Health"}}, "must end in .yap"},
		{"reserved", []route{{File: "main.yap", Handler: "Main"}}, "hand-written entry point"},
		{"empty file", []route{{File: "", Handler: "Health"}}, "empty \"file\""},
		{"duplicate file", []route{
			{File: "get_health.yap", Handler: "Health"},
			{File: "get_health.yap", Handler: "Other"},
		}, "duplicate \"file\""},
		{"unexported handler", []route{{File: "get_health.yap", Handler: "health"}}, "exported Go identifier"},
		{"bad handler", []route{{File: "get_health.yap", Handler: "Get-Health"}}, "exported Go identifier"},
		{"empty handler", []route{{File: "get_health.yap", Handler: ""}}, "exported Go identifier"},
		{"handler collision", []route{
			{File: "delete_api_models_#name.yap", Handler: "A"},
			{File: "delete_api_models_name.yap", Handler: "B"},
		}, "both map to handler type delete_api_models_name"},
		{"class is not an identifier", []route{{File: "1health.yap", Handler: "Health"}}, "Go type name"},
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
		{File: "get_health.yap", Handler: "Health"},
		{File: "delete_api_providers_#name.yap", Handler: "DeleteProvider", Params: []string{"name"}},
	}); err != nil {
		t.Fatalf("validate rejected the real manifest shape: %v", err)
	}
}

// A rejected manifest must not touch the filesystem — the whole point of failing
// early is that "./evil.yap" never gets a chance to land outside app/.
func TestRunRejectsBadManifestWithoutWriting(t *testing.T) {
	root := newRepo(t, `{"routes":[{"file":"../evil.yap","handler":"Evil"}]}`)
	t.Chdir(root)

	var out, errOut bytes.Buffer
	if code := run(nil, &out, &errOut); code != 1 {
		t.Fatalf("run on bad manifest: got %d, want 1 (stderr %q)", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "bare name inside app/") {
		t.Fatalf("stderr does not explain the rejection: %q", errOut.String())
	}
	if _, err := os.Stat(filepath.Join(root, "evil.yap")); !os.IsNotExist(err) {
		t.Fatalf("file escaped app/: %v", err)
	}
}

// --check must fail on drift, generate must fix it, and orphan .yap files (dropped
// from the manifest) must be removed while main.yap is left alone.
func TestRunGeneratesAndChecks(t *testing.T) {
	root := newRepo(t, `{"routes":[
		{"file":"get_health.yap","handler":"Health","desc":"health"},
		{"file":"post_api_models.yap","handler":"PostModels","desc":"models"}
	]}`)
	mustWrite(t, filepath.Join(root, "app", "main.yap"), "")
	mustWrite(t, filepath.Join(root, "app", "stale_route.yap"), "old\n")
	t.Chdir(root)

	var out, errOut bytes.Buffer
	if code := run([]string{"--check"}, &out, &errOut); code != 1 {
		t.Fatalf("check on missing files: got %d, want 1", code)
	}
	if !strings.Contains(out.String(), "不一致: get_health.yap, post_api_models.yap, serve_gen.xgo, stale_route.yap") {
		t.Fatalf("check did not name every stale entry: %q", out.String())
	}

	out.Reset()
	if code := run(nil, &out, &errOut); code != 0 {
		t.Fatalf("generate: got %d, want 0 (stderr %q)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "routes generated: 4 changed, 2 total") {
		t.Fatalf("generate summary: %q", out.String())
	}

	out.Reset()
	if code := run([]string{"--check"}, &out, &errOut); code != 0 {
		t.Fatalf("check after generate: got %d, want 0", code)
	}
	if strings.TrimSpace(out.String()) != "routes ok (2)" {
		t.Fatalf("clean check output: %q", out.String())
	}

	if _, err := os.Stat(filepath.Join(root, "app", "stale_route.yap")); !os.IsNotExist(err) {
		t.Fatalf("orphan .yap not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "main.yap")); err != nil {
		t.Fatalf("main.yap must be preserved: %v", err)
	}

	// drift in a generated file is detected
	mustWrite(t, filepath.Join(root, "app", "get_health.yap"), "// edited by hand\n")
	out.Reset()
	if code := run([]string{"--check"}, &out, &errOut); code != 1 {
		t.Fatalf("check on drift: got %d, want 1", code)
	}
	if !strings.Contains(out.String(), "get_health.yap") {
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
