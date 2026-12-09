// Package skillfile implements xylem-skill v1, the toolkit's own on-disk and
// on-the-wire skill format.
//
// A skill is one self-contained file with two parts:
//
//	--- xylem-skill v1 ---
//	{ "name": "...", "tier": "work", ... }
//	--- body ---
//	:::section id=before-write title="Before you write"
//	markdown...
//	:::
//
// Why not SKILL.md plus catalog.json: that split writes the same skill twice
// (metadata in the catalog, prose in the file), so importing a skill meant
// editing two places that silently drifts, and the API could only ever hand an
// agent a whole document. Here the metadata lives in the file, and the body is
// addressable by section: the catalog lists section ids with their byte counts,
// and a single section can be fetched, hashed and cache-validated on its own.
//
// Sections are fenced with :::section so nesting never depends on heading
// levels, attributes can ride along, and the file stays readable as plain
// markdown when the markers are ignored.
package skillfile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const (
	// HeaderOpen starts the file and carries the format version. Bumping the
	// version is how a future incompatible change announces itself.
	HeaderOpen = "--- xylem-skill v1 ---"
	// BodyOpen separates the JSON header from the markdown body.
	BodyOpen = "--- body ---"
	// sectionOpen prefixes a section fence; sectionClose ends it.
	sectionOpen  = ":::section"
	sectionClose = ":::"
)

// Meta is the machine-readable half of a skill. It holds exactly what cannot be
// recovered from the body: routing hints for the trigger scorer, display text,
// and provenance. Section byte counts and hashes are derived, never written, so
// the two halves cannot disagree.
type Meta struct {
	Name     string   `json:"name"`
	Version  string   `json:"version,omitempty"`
	Summary  string   `json:"summary"`
	Triggers []string `json:"triggers,omitempty"`
	// Tier is "light" (cheap routing/delegation work) or "work" (the real job).
	Tier     string   `json:"tier"`
	Domain   string   `json:"domain,omitempty"`
	Actions  []string `json:"actions,omitempty"`
	Scope    string   `json:"scope,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Requires []string `json:"requires,omitempty"`
	// Verify is the command that proves the skill's output is right, so a
	// reviewer does not have to guess how it was checked.
	Verify string `json:"verify,omitempty"`
	// Include pulls shared sections in from another skill file, written as
	// "other-skill#section-id". Coverage and tool-discipline paragraphs are
	// duplicated across skills today; this is where they stop being copied.
	Include []string `json:"include,omitempty"`
	Status  string   `json:"status,omitempty"`
}

// Section is one addressable chunk of the body.
type Section struct {
	ID string
	// Title is the human heading. Empty means the id is used as the heading.
	Title string
	// When narrows the section to an input, e.g. "*.go" or "go test". The
	// router and the importing agent both use it to skip sections that cannot
	// apply, which is the difference between 7 KB and 700 bytes.
	When string
	// Always marks a section that must be sent whenever the skill is used,
	// regardless of what the caller asked for.
	Always bool
	Text   string
	// SHA256 and Bytes are derived on parse; a single section changing must not
	// invalidate the cache of every other section.
	SHA256 string
	Bytes  int
	Tokens int
	// Source records where an included section came from ("repo!skill#section").
	// Empty for sections written in this file.
	Source string
	// Derived is set on sections produced by expanding Include. They belong to
	// the request, not to this file, so Render must not write them back.
	Derived bool
}

// Skill is a parsed skill file.
type Skill struct {
	Meta Meta
	// Head is the prose before the first section fence: the skill's premise.
	// It is always sent with any selection, because a section handed over
	// without its premise is how you get confident nonsense.
	Head     string
	Sections []Section
}

var (
	namePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	attrsPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9_-]*)=("([^"]*)"|[^\s]+)`)
)

// Parse reads a skill file. It is strict on purpose: an unknown metadata field
// is an error rather than a silently ignored typo, since a misspelled
// "triggers" that never routes is the kind of bug that takes a week to find.
func Parse(src []byte) (*Skill, error) {
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	if !strings.HasPrefix(text, HeaderOpen+"\n") {
		return nil, fmt.Errorf("skillfile: file does not start with %q", HeaderOpen)
	}
	rest := text[len(HeaderOpen)+1:]

	sep := "\n" + BodyOpen + "\n"
	cut := strings.Index(rest, sep)
	if cut < 0 {
		return nil, fmt.Errorf("skillfile: missing %q separator", BodyOpen)
	}
	headerJSON := strings.TrimSpace(rest[:cut])
	body := rest[cut+len(sep):]

	var m Meta
	dec := json.NewDecoder(strings.NewReader(headerJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("skillfile: header is not valid JSON: %w", err)
	}

	head, sections, err := parseBody(body)
	if err != nil {
		return nil, err
	}
	return &Skill{Meta: m, Head: head, Sections: sections}, nil
}

func parseBody(body string) (string, []Section, error) {
	var head strings.Builder
	var sections []Section
	var cur *Section
	var buf []string

	flush := func() {
		if cur == nil {
			return
		}
		cur.Text = strings.TrimRight(strings.Join(buf, "\n"), "\n")
		cur.Bytes = len(cur.Text)
		cur.Tokens = estimateTokens(cur.Text)
		cur.SHA256 = sectionHash(cur.ID, cur.Text)
		sections = append(sections, *cur)
		cur = nil
		buf = nil
	}

	for _, line := range strings.Split(body, "\n") {
		switch {
		case strings.HasPrefix(line, sectionOpen):
			if cur != nil {
				return "", nil, fmt.Errorf("skillfile: section %q opened before %q closed", line, cur.ID)
			}
			attrs, err := parseAttrs(strings.TrimPrefix(line, sectionOpen))
			if err != nil {
				return "", nil, err
			}
			id := attrs["id"]
			if id == "" {
				return "", nil, fmt.Errorf("skillfile: section fence without id: %q", line)
			}
			cur = &Section{
				ID:     id,
				Title:  attrs["title"],
				When:   attrs["when"],
				Always: attrs["always"] == "true" || attrs["always"] == "yes",
			}
		case strings.TrimRight(line, " \t") == sectionClose:
			if cur == nil {
				return "", nil, fmt.Errorf("skillfile: closing fence with no open section")
			}
			flush()
		default:
			if cur == nil {
				head.WriteString(line)
				head.WriteString("\n")
			} else {
				buf = append(buf, line)
			}
		}
	}
	if cur != nil {
		return "", nil, fmt.Errorf("skillfile: section %q is never closed", cur.ID)
	}
	return strings.TrimRight(head.String(), "\n"), sections, nil
}

func parseAttrs(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, m := range attrsPattern.FindAllStringSubmatch(s, -1) {
		val := m[3]
		if val == "" {
			val = m[2]
		}
		out[m[1]] = val
	}
	// allow a bare "always" flag
	for _, f := range strings.Fields(s) {
		if f == "always" {
			out["always"] = "true"
		}
	}
	if len(out) == 0 && strings.TrimSpace(s) != "" {
		return nil, fmt.Errorf("skillfile: unparseable section attributes: %q", strings.TrimSpace(s))
	}
	return out, nil
}

// Render writes the skill back out in canonical form.
func Render(s *Skill) ([]byte, error) {
	if err := Validate(s); err != nil {
		return nil, err
	}
	header, err := json.MarshalIndent(s.Meta, "", "  ")
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString(HeaderOpen + "\n")
	b.Write(header)
	b.WriteString("\n" + BodyOpen + "\n")
	if head := strings.TrimRight(s.Head, "\n"); head != "" {
		b.WriteString(head + "\n\n")
	}
	written := 0
	for _, sec := range s.Sections {
		// Included sections belong to the request, not to this file.
		if sec.Derived {
			continue
		}
		if written > 0 {
			b.WriteString("\n")
		}
		written++
		b.WriteString(sectionOpen)
		b.WriteString(" id=" + sec.ID)
		if sec.Title != "" {
			b.WriteString(` title="` + sec.Title + `"`)
		}
		if sec.When != "" {
			b.WriteString(` when="` + sec.When + `"`)
		}
		if sec.Always {
			b.WriteString(" always")
		}
		b.WriteString("\n")
		b.WriteString(strings.TrimRight(sec.Text, "\n"))
		b.WriteString("\n" + sectionClose + "\n")
	}
	return []byte(b.String()), nil
}

// Validate enforces the invariants a skill must hold to be routable and
// addressable. It returns the first violation rather than a list, because each
// one is a hard failure for an import.
func Validate(s *Skill) error {
	if s == nil {
		return fmt.Errorf("skillfile: nil skill")
	}
	if !namePattern.MatchString(s.Meta.Name) {
		return fmt.Errorf("skillfile: name %q must be lowercase ascii/digits/hyphens", s.Meta.Name)
	}
	switch s.Meta.Tier {
	case "light", "work":
	case "":
		return fmt.Errorf("skillfile: %s: tier is required (light|work)", s.Meta.Name)
	default:
		return fmt.Errorf("skillfile: %s: tier %q must be light or work", s.Meta.Name, s.Meta.Tier)
	}
	if strings.TrimSpace(s.Meta.Summary) == "" {
		return fmt.Errorf("skillfile: %s: summary is required", s.Meta.Name)
	}
	if len(s.Sections) == 0 && strings.TrimSpace(s.Head) == "" {
		return fmt.Errorf("skillfile: %s: no content", s.Meta.Name)
	}
	seen := map[string]bool{}
	for _, sec := range s.Sections {
		if !namePattern.MatchString(sec.ID) {
			return fmt.Errorf("skillfile: %s: section id %q must be lowercase ascii/digits/hyphens", s.Meta.Name, sec.ID)
		}
		if seen[sec.ID] {
			return fmt.Errorf("skillfile: %s: duplicate section id %q", s.Meta.Name, sec.ID)
		}
		seen[sec.ID] = true
		if strings.TrimSpace(sec.Text) == "" {
			return fmt.Errorf("skillfile: %s: section %q is empty", s.Meta.Name, sec.ID)
		}
	}
	return nil
}

// Lookup returns one section by id.
func (s *Skill) Lookup(id string) (Section, bool) {
	for _, sec := range s.Sections {
		if sec.ID == id {
			return sec, true
		}
	}
	return Section{}, false
}

// Select assembles what an agent gets for one use: the premise, every
// always-on section, then whatever was asked for, in body order. Unknown ids
// are an error so a caller cannot silently receive half a skill after a typo.
//
// This is the whole point of the format: asking for the Go language rules of a
// 7 KB review skill should cost the Go rules, not the document.
func (s *Skill) Select(ids ...string) (string, error) {
	want := map[string]bool{}
	for _, id := range ids {
		if _, ok := s.Lookup(id); !ok {
			return "", fmt.Errorf("skillfile: %s has no section %q", s.Meta.Name, id)
		}
		want[id] = true
	}
	var b strings.Builder
	if head := strings.TrimSpace(s.Head); head != "" {
		b.WriteString(head + "\n")
	}
	for _, sec := range s.Sections {
		if len(want) > 0 && !want[sec.ID] && !sec.Always {
			continue
		}
		title := sec.Title
		if title == "" {
			title = sec.ID
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("## " + title + "\n\n")
		b.WriteString(strings.TrimSpace(sec.Text) + "\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n", nil
}

// Catalog returns metadata only, with each section described by id, byte count
// and hash. It is what a listing endpoint serves so a caller can decide which
// sections to pull without downloading them.
func (s *Skill) Catalog() CatalogEntry {
	e := CatalogEntry{
		Name:     s.Meta.Name,
		Version:  s.Meta.Version,
		Summary:  s.Meta.Summary,
		Tier:     s.Meta.Tier,
		Domain:   s.Meta.Domain,
		Triggers: s.Meta.Triggers,
		Actions:  s.Meta.Actions,
		Tags:     s.Meta.Tags,
		Scope:    s.Meta.Scope,
		Head:     len(s.Head),
	}
	for _, sec := range s.Sections {
		e.Sections = append(e.Sections, SectionRef{
			ID: sec.ID, Title: sec.Title, When: sec.When,
			Always: sec.Always, Bytes: sec.Bytes, SHA256: sec.SHA256,
		})
	}
	return e
}

// CatalogEntry is one skill as a listing shows it: no prose.
type CatalogEntry struct {
	Name     string       `json:"name"`
	Version  string       `json:"version,omitempty"`
	Summary  string       `json:"summary"`
	Tier     string       `json:"tier"`
	Domain   string       `json:"domain,omitempty"`
	Triggers []string     `json:"triggers,omitempty"`
	Actions  []string     `json:"actions,omitempty"`
	Tags     []string     `json:"tags,omitempty"`
	Scope    string       `json:"scope,omitempty"`
	Head     int          `json:"head_bytes"`
	Sections []SectionRef `json:"sections"`
}

// SectionRef describes a section without carrying it.
type SectionRef struct {
	ID     string `json:"id"`
	Title  string `json:"title,omitempty"`
	When   string `json:"when,omitempty"`
	Always bool   `json:"always,omitempty"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

func sectionHash(id, text string) string {
	h := sha256.New()
	h.Write([]byte(id))
	h.Write([]byte{0})
	h.Write([]byte(text))
	return hex.EncodeToString(h.Sum(nil))
}

// estimateTokens is a 4-chars-per-token approximation. Good enough to decide
// "this section is worth sending"; exact tokenizers are per-model and would make
// the format depend on one of them.
func estimateTokens(s string) int {
	if s == "" {
		return 0
	}
	return (len(s) + 3) / 4
}
