package httpapi

import (
	"sort"
	"strings"
	"unicode"
)

// Deterministic skill ranking for /api/route.
//
// The gateway does not call a model to route. Triggers are hand-written per skill in
// both Chinese and English by the toolkit repo, so plain matching against them is
// predictable, costs nothing, and adds no latency. A model call would add hundreds of
// milliseconds to every agent turn to guess something the catalog already states.
//
// Scoring is additive and every term is reported in `reason`, so a caller can see why
// a skill ranked where it did instead of having to trust an opaque number.

const (
	scoreTrigger  = 3.0 // a trigger phrase appears in the input
	scoreName     = 2.0 // the skill name appears in the input
	scoreDomain   = 1.5 // a domain word appears in the input
	scoreAction   = 1.5 // an action word appears in the input
	scoreTag      = 1.0 // a tag appears in the input
	scoreDescWord = 0.5 // a long word from the description appears in the input
)

// scoredSkill is one candidate plus how it was scored.
type scoredSkill struct {
	row     toolkitCatalogRow
	score   float64
	reason  []string
	matched []string // trigger phrases that actually hit
}

// scoreSkill scores one catalog row against the input. It never returns a negative
// score: an unmatched skill keeps 0 and is still returned when the caller asks for a
// full listing, so a skill added to the catalog is never silently unreachable.
func scoreSkill(input string, row toolkitCatalogRow) scoredSkill {
	out := scoredSkill{row: row}

	for _, t := range row.Triggers {
		if t = strings.TrimSpace(t); t != "" && containsFold(input, t) {
			out.score += scoreTrigger
			out.matched = append(out.matched, t)
			out.reason = append(out.reason, "trigger:"+t)
		}
	}
	if containsFold(input, row.Name) {
		out.score += scoreName
		out.reason = append(out.reason, "name")
	}
	// domain / actions / scope are lowercase english words (coding, review, write);
	// they overlap with natural language far less than triggers do, so they score lower
	// and only ever supplement a trigger hit.
	if row.Domain != "" && containsWord(input, row.Domain) {
		out.score += scoreDomain
		out.reason = append(out.reason, "domain:"+row.Domain)
	}
	for _, a := range row.Actions {
		if a = strings.TrimSpace(a); a != "" && containsWord(input, a) {
			out.score += scoreAction
			out.reason = append(out.reason, "action:"+a)
		}
	}
	for _, t := range row.Tags {
		if t = strings.TrimSpace(t); t != "" && containsFold(input, t) {
			out.score += scoreTag
			out.reason = append(out.reason, "tag:"+t)
		}
	}
	for _, w := range significantWords(row.Description) {
		if containsWord(input, w) {
			out.score += scoreDescWord
			out.reason = append(out.reason, "desc:"+w)
		}
	}
	return out
}

// rankSkills scores every non-deprecated skill and sorts by score descending.
// Ties break on name so the order is stable across requests: an agent that caches
// a result by input must not see a different candidate order for the same input.
func rankSkills(input string, cat *toolkitCatalog) []scoredSkill {
	out := make([]scoredSkill, 0, len(cat.Skills))
	for _, row := range cat.Skills {
		if row.Status == "deprecated" {
			continue
		}
		out = append(out, scoreSkill(input, row))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].row.Name < out[j].row.Name
	})
	return out
}

// containsFold reports whether needle occurs in haystack, case-insensitively.
// ASCII lowering only: the Chinese trigger phrases are unaffected by case, and
// strings.ToLower would mangle non-ASCII scripts in a way nothing here needs.
func containsFold(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	return strings.Contains(lowerASCII(haystack), lowerASCII(needle))
}

// containsWord is containsFold restricted to whole-word matches for ASCII needles,
// so the action "fix" does not match inside "prefix" or "fixture". CJK needles have
// no word boundary and fall back to substring matching.
func containsWord(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	h, n := lowerASCII(haystack), lowerASCII(needle)
	if !isASCII(n) {
		return strings.Contains(h, n)
	}
	for i := 0; ; {
		j := strings.Index(h[i:], n)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(n)
		if (start == 0 || !isWordByte(h[start-1])) && (end == len(h) || !isWordByte(h[end])) {
			return true
		}
		i = start + 1
	}
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func isWordByte(c byte) bool {
	return c == '_' || c < 0x80 && (unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c)))
}

// significantWords pulls words worth matching out of a description: ASCII runs of 4+
// letters, plus any CJK run of 2+ characters. Short english words ("a", "the", "and")
// would match everything and inflate every score equally, which is the same as not
// scoring at all.
func significantWords(s string) []string {
	var out []string
	var ascii []rune
	var cjk []rune
	flushASCII := func() {
		if len(ascii) >= 4 {
			out = append(out, string(ascii))
		}
		ascii = ascii[:0]
	}
	flushCJK := func() {
		if len(cjk) >= 2 {
			out = append(out, string(cjk))
		}
		cjk = cjk[:0]
	}
	for _, r := range s {
		switch {
		case r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			flushCJK()
			ascii = append(ascii, unicode.ToLower(r))
		case r >= 0x4e00 && r <= 0x9fff:
			flushASCII()
			cjk = append(cjk, r)
		default:
			flushASCII()
			flushCJK()
		}
	}
	flushASCII()
	flushCJK()
	return out
}
