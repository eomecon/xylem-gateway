package skillfile

import (
	"context"
	"fmt"
	"strings"
)

// Ref is one parsed include entry.
//
// Grammar: [source!]skill#section
//
//	code-review#language-rules--go                  same directory
//	xylem-toolkit!code-review#language-rules--go    another repository
//	https://git/repo.git!code-review#go             pinned by URL
//
// "!" was chosen as the source separator because it cannot appear in a skill
// name, a section id, or a git URL — so a reference is unambiguous no matter
// which part someone gets wrong.
type Ref struct {
	Source  string
	Skill   string
	Section string
}

// ParseRef validates an include entry.
func ParseRef(s string) (Ref, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Ref{}, fmt.Errorf("skillfile: empty include reference")
	}
	var r Ref
	rest := s
	if i := strings.Index(rest, "!"); i >= 0 {
		r.Source = rest[:i]
		rest = rest[i+1:]
		if r.Source == "" {
			return Ref{}, fmt.Errorf("skillfile: include %q has an empty source", s)
		}
	}
	hash := strings.LastIndex(rest, "#")
	if hash <= 0 || hash == len(rest)-1 {
		return Ref{}, fmt.Errorf("skillfile: include %q must be [source!]skill#section", s)
	}
	r.Skill = rest[:hash]
	r.Section = rest[hash+1:]
	if !namePattern.MatchString(r.Skill) {
		return Ref{}, fmt.Errorf("skillfile: include %q: skill name must be lowercase ascii/digits/hyphens", s)
	}
	if !namePattern.MatchString(r.Section) {
		return Ref{}, fmt.Errorf("skillfile: include %q: section id must be lowercase ascii/digits/hyphens", s)
	}
	return r, nil
}

// String renders the ref back in its canonical form.
func (r Ref) String() string {
	if r.Source == "" {
		return r.Skill + "#" + r.Section
	}
	return r.Source + "!" + r.Skill + "#" + r.Section
}

// Resolver loads a skill from a source. source is "" for the local directory,
// otherwise whatever the include entry named — a repository nickname, a git
// URL, a local path. The format does not care how the source is fetched; that
// is the caller's job, which is what makes cross-repository includes possible
// without the parser growing network code.
type Resolver interface {
	Resolve(ctx context.Context, source, skill string) (*Skill, error)
}

// ResolverFunc adapts a function to Resolver.
type ResolverFunc func(ctx context.Context, source, skill string) (*Skill, error)

// Resolve implements Resolver.
func (f ResolverFunc) Resolve(ctx context.Context, source, skill string) (*Skill, error) {
	return f(ctx, source, skill)
}

// Expand copies every included section into this skill, one level deep.
//
// One level is deliberate: two levels means deciding what happens on a cycle,
// whose section wins on a duplicate id, and in what order they render — three
// questions with no obviously right answer for a feature whose whole value is
// "stop copy-pasting these paragraphs". Because it is one level, a cycle is
// impossible by construction.
//
// Included sections are marked Derived so Render refuses to write them back,
// and carry Source so a stale copy is traceable to the repository it came from.
func (s *Skill) Expand(ctx context.Context, r Resolver) (*Skill, error) {
	if s == nil {
		return nil, fmt.Errorf("skillfile: nil skill")
	}
	if len(s.Meta.Include) == 0 {
		return s, nil
	}
	if r == nil {
		return nil, fmt.Errorf("skillfile: %s declares includes but no resolver was given", s.Meta.Name)
	}

	out := &Skill{Meta: s.Meta, Head: s.Head}
	out.Sections = append(out.Sections, s.Sections...)
	have := map[string]Section{}
	for _, sec := range s.Sections {
		have[sec.ID] = sec
	}

	for _, entry := range s.Meta.Include {
		ref, err := ParseRef(entry)
		if err != nil {
			return nil, err
		}
		if ref.Skill == s.Meta.Name {
			return nil, fmt.Errorf("skillfile: %s cannot include itself (%s)", s.Meta.Name, entry)
		}
		// A skill from another repository is never expanded on top of this one:
		// that is the second level, and it is excluded on purpose.
		remote, err := r.Resolve(ctx, ref.Source, ref.Skill)
		if err != nil {
			return nil, fmt.Errorf("skillfile: %s: include %q: %w", s.Meta.Name, entry, err)
		}
		sec, ok := remote.Lookup(ref.Section)
		if !ok {
			return nil, fmt.Errorf("skillfile: %s: include %q: %s has no section %q",
				s.Meta.Name, entry, ref.Skill, ref.Section)
		}
		if prev, exists := have[sec.ID]; exists {
			if prev.SHA256 == sec.SHA256 {
				continue // already provided locally; nothing to add
			}
			return nil, fmt.Errorf("skillfile: %s: included section %q collides with a local section of the same id",
				s.Meta.Name, sec.ID)
		}
		sec.Derived = true
		sec.Source = ref.String()
		have[sec.ID] = sec
		out.Sections = append(out.Sections, sec)
	}
	return out, nil
}

// IncludeRefs returns the parsed include entries.
func (s *Skill) IncludeRefs() ([]Ref, error) {
	out := make([]Ref, 0, len(s.Meta.Include))
	for _, entry := range s.Meta.Include {
		ref, err := ParseRef(entry)
		if err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, nil
}
