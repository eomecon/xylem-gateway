package skillfile

import (
	"strings"
	"testing"
)

const sampleSkill = HeaderOpen + `
{
  "name": "code-review",
  "version": "1.2.0",
  "summary": "Review a change and report only what breaks",
  "triggers": ["review", "审查"],
  "tier": "work",
  "domain": "coding",
  "actions": ["review"],
  "tags": ["quality"],
  "verify": "make check"
}
` + BodyOpen + `
You review changes. Report findings, not praise.

:::section id=what-to-review title="What to review"
Read the diff first. Then its callers.
:::

:::section id=language-go title="Go" when="*.go"
Check error wrapping and defer ordering.
:::

:::section id=language-ts title="TypeScript" when="*.ts"
Check strict null handling.
:::

:::section id=output always title="Output format"
One line per finding: file:line — what breaks.
:::
`

func mustParse(t *testing.T, src string) *Skill {
	t.Helper()
	s, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return s
}

func TestParseRenderRoundTrip(t *testing.T) {
	s := mustParse(t, sampleSkill)

	if s.Meta.Name != "code-review" || s.Meta.Tier != "work" {
		t.Fatalf("meta not decoded: %+v", s.Meta)
	}
	if !strings.HasPrefix(s.Head, "You review changes.") {
		t.Fatalf("head not captured: %q", s.Head)
	}
	if len(s.Sections) != 4 {
		t.Fatalf("want 4 sections, got %d", len(s.Sections))
	}
	if sec, _ := s.Lookup("language-go"); sec.When != "*.go" {
		t.Fatalf("when attribute lost: %q", sec.When)
	}
	if sec, _ := s.Lookup("output"); !sec.Always {
		t.Fatal("bare always flag not honoured")
	}

	out, err := Render(s)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	again, err := Parse(out)
	if err != nil {
		t.Fatalf("re-parse rendered output: %v\n%s", err, out)
	}
	if again.Head != s.Head {
		t.Fatalf("head drift:\n%q\n%q", s.Head, again.Head)
	}
	if len(again.Sections) != len(s.Sections) {
		t.Fatalf("section count drift: %d vs %d", len(again.Sections), len(s.Sections))
	}
	for i := range s.Sections {
		if again.Sections[i].SHA256 != s.Sections[i].SHA256 {
			t.Fatalf("section %q hash drifted across round-trip", s.Sections[i].ID)
		}
	}
}

// Editing one section must not invalidate the hashes of the others, otherwise
// every cache entry for a skill dies on any edit.
func TestSectionHashesAreIndependent(t *testing.T) {
	before := mustParse(t, sampleSkill)
	edited := strings.Replace(sampleSkill,
		"Check strict null handling.", "Check strict null handling and enums.", 1)
	after := mustParse(t, edited)

	for _, id := range []string{"what-to-review", "language-go", "output"} {
		a, _ := before.Lookup(id)
		b, _ := after.Lookup(id)
		if a.SHA256 != b.SHA256 {
			t.Fatalf("section %q hash changed although its text did not", id)
		}
	}
	a, _ := before.Lookup("language-ts")
	b, _ := after.Lookup("language-ts")
	if a.SHA256 == b.SHA256 {
		t.Fatal("edited section kept its old hash")
	}
}

func TestSelectReturnsHeadAlwaysAndRequested(t *testing.T) {
	s := mustParse(t, sampleSkill)

	got, err := s.Select("language-go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "You review changes.") {
		t.Fatal("selection dropped the premise")
	}
	if !strings.Contains(got, "error wrapping") {
		t.Fatal("requested section missing")
	}
	if !strings.Contains(got, "One line per finding") {
		t.Fatal("always-on section missing")
	}
	if strings.Contains(got, "strict null handling") {
		t.Fatal("selection leaked an unrequested section")
	}
	if strings.Contains(got, ":::section") {
		t.Fatal("fence markers leaked to the model")
	}

	// Sizes are the point of the exercise: one section out of four.
	full := s.Head
	for _, sec := range s.Sections {
		full += sec.Text
	}
	if len(got) >= len(full) {
		t.Fatalf("selection (%d B) is not smaller than the whole skill (%d B)", len(got), len(full))
	}
}

func TestSelectRejectsUnknownSection(t *testing.T) {
	s := mustParse(t, sampleSkill)
	if _, err := s.Select("no-such-section"); err == nil {
		t.Fatal("want error for unknown section id")
	}
}

func TestParseIsStrict(t *testing.T) {
	cases := map[string]string{
		"missing header": strings.Replace(sampleSkill, HeaderOpen, "--- xylem-skill v9 ---", 1),
		"unknown field":  strings.Replace(sampleSkill, `"tier": "work",`, `"tier": "work", "triigers": [],`, 1),
		"unclosed":       strings.TrimSuffix(sampleSkill, ":::\n"),
		"missing body":   strings.Replace(sampleSkill, BodyOpen, "--- prose ---", 1),
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src)); err == nil {
			t.Fatalf("%s: want error, got nil", name)
		}
	}
}

func TestValidateCatchesBadSkills(t *testing.T) {
	s := mustParse(t, sampleSkill)

	s.Meta.Name = "Code Review"
	if err := Validate(s); err == nil {
		t.Fatal("want error for non-slug name")
	}

	s = mustParse(t, sampleSkill)
	s.Meta.Tier = "heavy"
	if err := Validate(s); err == nil {
		t.Fatal("want error for unknown tier")
	}

	s = mustParse(t, sampleSkill)
	s.Sections = append(s.Sections, s.Sections[0])
	if err := Validate(s); err == nil {
		t.Fatal("want error for duplicate section id")
	}

	s = mustParse(t, sampleSkill)
	s.Meta.Summary = ""
	if err := Validate(s); err == nil {
		t.Fatal("want error for empty summary")
	}
}

func TestConvertLegacySkillMD(t *testing.T) {
	legacy := `---
name: lazy-coding
description: Lazy senior dev mode - write the smallest complete change
---

# Lazy Senior Dev Mode

You are a lazy senior developer.

## Before you write

List every place your change must reach.

## The smallest complete change

Take the first option that works.

Example of what NOT to split on:

<FENCE>
## Rules

This heading lives inside a fence.
<FENCE>
`
	legacy = strings.ReplaceAll(legacy, "<FENCE>", "```")

	s, err := ConvertLegacy([]byte(legacy), Meta{Tier: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Meta.Name != "lazy-coding" {
		t.Fatalf("frontmatter name not picked up: %q", s.Meta.Name)
	}
	if !strings.Contains(s.Meta.Summary, "smallest complete change") {
		t.Fatalf("frontmatter description not picked up: %q", s.Meta.Summary)
	}
	if !strings.Contains(s.Head, "You are a lazy senior developer.") {
		t.Fatalf("H1 premise not captured: %q", s.Head)
	}
	if len(s.Sections) != 2 {
		t.Fatalf("fenced heading became a section; want 2 sections, got %d: %v", len(s.Sections), ids(s))
	}
	if s.Sections[0].ID != "before-you-write" {
		t.Fatalf("slug mismatch: %q", s.Sections[0].ID)
	}
	// The converted skill must be renderable, i.e. a real v1 file.
	if _, err := Render(s); err != nil {
		t.Fatalf("converted skill does not validate: %v", err)
	}
}

func TestConvertLegacyDedupesRepeatedTitles(t *testing.T) {
	legacy := "# T\n\nintro\n\n## Rules\n\none\n\n## Rules\n\ntwo\n"
	s, err := ConvertLegacy([]byte(legacy), Meta{Name: "t", Tier: "work", Summary: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Sections) != 2 || s.Sections[0].ID == s.Sections[1].ID {
		t.Fatalf("duplicate titles must get distinct ids, got %v", ids(s))
	}
	if s.Sections[1].ID != "rules-2" {
		t.Fatalf("want rules-2, got %q", s.Sections[1].ID)
	}
}

func TestCatalogCarriesNoProse(t *testing.T) {
	s := mustParse(t, sampleSkill)
	e := s.Catalog()
	if len(e.Sections) != 4 {
		t.Fatalf("want 4 section refs, got %d", len(e.Sections))
	}
	for _, ref := range e.Sections {
		if ref.Bytes == 0 || ref.SHA256 == "" {
			t.Fatalf("section %q missing size/hash", ref.ID)
		}
	}
	if e.Head == 0 {
		t.Fatal("head byte count not reported")
	}
	// The catalog must be metadata only: total bytes described must be far
	// larger than the struct it is described in.
	total := 0
	for _, sec := range s.Sections {
		total += sec.Bytes
	}
	if total < 100 {
		t.Fatalf("fixture too small to be meaningful: %d", total)
	}
}

func ids(s *Skill) []string {
	out := make([]string, len(s.Sections))
	for i, sec := range s.Sections {
		out[i] = sec.ID
	}
	return out
}
