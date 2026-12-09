package skillfile

import (
	"fmt"
	"regexp"
	"strings"
)

// ConvertLegacy builds a skill from the format the toolkit used before v1: a
// SKILL.md with YAML frontmatter plus an entry in catalog.json. Import has to
// accept it forever, because every skill in the ecosystem is written that way,
// and a format nobody can migrate into is a format nobody uses.
//
// meta comes from the caller (the catalog entry, when there is one) and wins
// over anything found in the frontmatter, since the catalog carried the routing
// hints the body never had.
func ConvertLegacy(skillMD []byte, meta Meta) (*Skill, error) {
	text := strings.ReplaceAll(string(skillMD), "\r\n", "\n")
	front, body := splitFrontmatter(text)

	// Only two frontmatter keys are understood; the rest of SKILL.md's
	// frontmatter is display metadata we do not route on.
	for _, line := range strings.Split(front, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "name":
			if meta.Name == "" {
				meta.Name = unquoteYAML(v)
			}
		case "description":
			if meta.Summary == "" {
				meta.Summary = unquoteYAML(v)
			}
		}
	}

	head, sections := splitHeadings(body)
	return &Skill{Meta: meta, Head: head, Sections: sections}, nil
}

func splitFrontmatter(text string) (front, body string) {
	if !strings.HasPrefix(text, "---\n") {
		return "", text
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		if strings.HasSuffix(rest, "\n---") {
			return rest[:len(rest)-len("\n---")], ""
		}
		return "", text
	}
	return rest[:end], rest[end+len("\n---\n"):]
}

func unquoteYAML(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
		return v[1 : len(v)-1]
	}
	return v
}

var headingPattern = regexp.MustCompile(`^(#{2,3})\s+(.+?)\s*$`)

// splitHeadings splits a body at H2 and H3 headings (H4 and deeper belong to
// their H3), giving each section an id, an optional `when` inferred from the
// title, and its own hash.
//
// Why H3 too: code-review and repo-audit both keep "Language rules" as one
// 3.6 KB section covering Go, TypeScript and a default. Reviewing a Go change
// needed 800 bytes of that block, not 3.6 KB. Splitting at H3 turns one coarse
// section into addressable ones.
//
// Fenced code blocks are tracked so an example that happens to contain "## x"
// does not become a section — debt-harvest documents a ledger template that
// starts with "# Debt Ledger:", and blindly splitting on headings chopped it in
// half.
func splitHeadings(body string) (string, []Section) {
	var head strings.Builder
	var sections []Section

	var cur *Section
	var buf []string
	parentID := ""
	inFence := false
	used := map[string]int{}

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
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		}
		if !inFence {
			if m := headingPattern.FindStringSubmatch(line); m != nil {
				flush()
				level := len(m[1])
				title := strings.TrimSpace(m[2])
				id := uniqueID(level, parentID, title, used)
				if level == 2 {
					parentID = id
				}
				cur = &Section{ID: id, Title: title, When: whenFromTitle(title)}
				continue
			}
		}
		if cur == nil {
			head.WriteString(line)
			head.WriteString("\n")
		} else {
			buf = append(buf, line)
		}
	}
	flush()
	// A parent heading whose whole body is subheadings ends up empty ("Systematic
	// steps" before its five H3 steps). Drop those: the children carry the
	// content and already include the parent in their id, so keeping an empty
	// shell only adds a section nobody can select usefully.
	kept := sections[:0]
	for _, sec := range sections {
		if strings.TrimSpace(sec.Text) == "" {
			continue
		}
		kept = append(kept, sec)
	}
	return strings.TrimRight(head.String(), "\n"), kept
}

// whenPattern pulls file extensions out of a heading like "Go (*.go)".
// Conservative on purpose: only titles written in that "(*.ext)" form produce a
// hint, so "3. Test the hypothesis" stays unhinted.
var whenPattern = regexp.MustCompile(`\*\.([a-zA-Z0-9]+)`)

func whenFromTitle(title string) string {
	if !strings.Contains(title, "(*.") && !strings.Contains(title, "（*.") {
		return ""
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range whenPattern.FindAllStringSubmatch(title, -1) {
		ext := strings.ToLower(m[1])
		if seen[ext] {
			continue
		}
		seen[ext] = true
		out = append(out, "*."+ext)
	}
	return strings.Join(out, ", ")
}

var slugStrip = regexp.MustCompile(`[^a-z0-9]+`)

// uniqueID turns a heading into a section id, nesting H3 under its H2 and
// suffixing -2/-3 for repeats. Two sections titled "Rules" must not collide, or
// Select("rules") silently returns the first one.
func uniqueID(level int, parentID, title string, used map[string]int) string {
	base := slugify(title)
	id := base
	if level >= 3 && parentID != "" {
		id = parentID + "--" + base
	}
	used[id]++
	if n := used[id]; n > 1 {
		return fmt.Sprintf("%s-%d", id, n)
	}
	return id
}

func slugify(title string) string {
	// Drop a parenthesised suffix so "Go (*.go)" becomes "go", not "go-go".
	if i := strings.IndexAny(title, "(（"); i > 0 {
		title = title[:i]
	}
	slug := strings.Trim(slugStrip.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if slug == "" {
		slug = "section"
	}
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	return slug
}
