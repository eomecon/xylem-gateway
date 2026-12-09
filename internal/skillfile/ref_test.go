package skillfile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRef(t *testing.T) {
	ok := []struct {
		in   string
		want Ref
	}{
		{"code-review#language-rules--go", Ref{Skill: "code-review", Section: "language-rules--go"}},
		{"xylem-toolkit!code-review#go", Ref{Source: "xylem-toolkit", Skill: "code-review", Section: "go"}},
		{"https://git.example/r.git!s#sec", Ref{Source: "https://git.example/r.git", Skill: "s", Section: "sec"}},
	}
	for _, c := range ok {
		got, err := ParseRef(c.in)
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("%q: want %+v, got %+v", c.in, c.want, got)
		}
		if got.String() != c.in {
			t.Fatalf("%q: round-trip gave %q", c.in, got.String())
		}
	}

	bad := []string{
		"",
		"code-review",          // no section
		"#go",                  // no skill
		"code-review#",         // empty section
		"!code-review#go",      // empty source
		"Code-Review#go",       // uppercase
		"code-review#go-rule!", // trailing bang caught by id pattern
	}
	for _, in := range bad {
		if _, err := ParseRef(in); err == nil {
			t.Fatalf("%q: want error", in)
		}
	}
}

// A cross-repository include must be expressible and expandable without the
// parser knowing how to fetch anything.
func TestExpandInlinesIncludedSection(t *testing.T) {
	shared := mustParse(t, HeaderOpen+`
{"name":"shared","summary":"shared discipline","tier":"work"}
`+BodyOpen+`
:::section id=tool-discipline title="Tool discipline"
Read before you write.
:::
`)

	user := mustParse(t, HeaderOpen+`
{
  "name": "code-review",
  "summary": "review",
  "tier": "work",
  "include": ["xylem-toolkit!shared#tool-discipline", "shared#tool-discipline"]
}
`+BodyOpen+`
You review.
:::section id=main title="Main"
Look at the diff.
:::
`)

	var asked []string
	r := ResolverFunc(func(_ context.Context, source, skill string) (*Skill, error) {
		asked = append(asked, source+"|"+skill)
		return shared, nil
	})

	got, err := user.Expand(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[0] != "xylem-toolkit|shared" || asked[1] != "|shared" {
		t.Fatalf("resolver calls: %v", asked)
	}
	// Two includes of the same section collapse into one copy.
	if len(got.Sections) != 2 {
		t.Fatalf("want 2 sections after expand, got %d: %v", len(got.Sections), ids(got))
	}
	inc, ok := got.Lookup("tool-discipline")
	if !ok {
		t.Fatal("included section missing")
	}
	if !inc.Derived || !strings.HasSuffix(inc.Source, "shared#tool-discipline") {
		t.Fatalf("included section not marked derived/sourced: derived=%v source=%q", inc.Derived, inc.Source)
	}

	// Selecting through the expanded skill must deliver it.
	sel, err := got.Select("tool-discipline")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sel, "Read before you write.") {
		t.Fatal("included text not delivered by Select")
	}

	// And rendering must not write the imported copy back into the file.
	rendered, err := Render(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rendered), "Read before you write.") {
		t.Fatal("Render wrote an included section back into the file")
	}
}

func TestExpandRejectsBadReferences(t *testing.T) {
	base := `{"name":"a","summary":"s","tier":"work"`
	body := BodyOpen + "\n:::section id=x\nhi\n:::\n"
	r := ResolverFunc(func(context.Context, string, string) (*Skill, error) {
		return mustParseRaw(t, HeaderOpen+"\n"+`{"name":"o","summary":"s","tier":"work"}
`+BodyOpen+`
:::section id=x
other
:::
`), nil
	})

	cases := map[string]string{
		"self":          HeaderOpen + "\n" + base + `,"include":["a#x"]}` + "\n" + body,
		"missing":       HeaderOpen + "\n" + base + `,"include":["o#nope"]}` + "\n" + body,
		"local collide": HeaderOpen + "\n" + base + `,"include":["o#x"]}` + "\n" + body,
	}
	for name, src := range cases {
		s := mustParseRaw(t, src)
		if _, err := s.Expand(context.Background(), r); err == nil {
			t.Fatalf("%s: want error", name)
		}
	}

	s := mustParseRaw(t, HeaderOpen+"\n"+base+`,"include":["o#x"]}`+"\n"+body)
	if _, err := s.Expand(context.Background(), nil); err == nil {
		t.Fatal("want error when includes are declared but no resolver is given")
	}
}

func TestMigrateDir(t *testing.T) {
	root := t.TempDir()
	mk := func(dir, content string) {
		full := filepath.Join(root, dir)
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(full, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("alpha", "---\nname: alpha\ndescription: first skill\n---\n\n# Alpha\n\nintro\n\n## Rules\n\none\n")
	mk("beta", "---\nname: beta\ndescription: second skill\n---\n\n# Beta\n\nintro\n\n## Rules\n\ntwo\n")

	catalog := `{"version":"1.0.0","skills":[
      {"name":"alpha","path":"alpha/SKILL.md","description":"first skill","triggers":["a"],"tier":"work"},
      {"name":"beta","path":"beta/SKILL.md","description":"second skill","triggers":["b"],"tier":"light"}]}`
	if err := os.WriteFile(filepath.Join(root, "catalog.json"), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry run writes nothing.
	rep, err := MigrateDir(root, MigrateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Converted) != 2 {
		t.Fatalf("want 2 converted, got %v", rep.Converted)
	}
	if _, err := os.Stat(filepath.Join(root, "alpha"+Ext)); !os.IsNotExist(err) {
		t.Fatal("dry run wrote a file")
	}

	// Prune without write is refused.
	if _, err := MigrateDir(root, MigrateOptions{Prune: true}); err == nil {
		t.Fatal("want error for prune without write")
	}

	rep, err = MigrateDir(root, MigrateOptions{Write: true, Prune: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Converted) != 2 || len(rep.Pruned) != 3 {
		t.Fatalf("converted=%v pruned=%v", rep.Converted, rep.Pruned)
	}

	skills, err := LoadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 || skills[0].Meta.Name != "alpha" {
		t.Fatalf("LoadDir gave %d skills", len(skills))
	}
	if skills[1].Meta.Tier != "light" {
		t.Fatalf("catalog tier not carried over: %q", skills[1].Meta.Tier)
	}
	if _, err := os.Stat(filepath.Join(root, "catalog.json")); !os.IsNotExist(err) {
		t.Fatal("catalog.json not pruned")
	}
	if _, err := os.Stat(filepath.Join(root, "alpha")); !os.IsNotExist(err) {
		t.Fatal("old skill directory not pruned")
	}

	// Running again is a no-op.
	rep, err = MigrateDir(root, MigrateOptions{Write: true, Prune: true})
	if err == nil && len(rep.Converted) != 0 {
		t.Fatalf("second run converted %v", rep.Converted)
	}
}

func mustParseRaw(t *testing.T, src string) *Skill {
	t.Helper()
	s, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return s
}
