package core

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Knowledge query: the read side of the trajectory ledger.
//
// trajectory-store.md records what the agent did and what fixed it; this file
// answers the question an agent cannot ask itself — "this exact error happened
// before, how was it fixed?". The design (docs/design/knowledge-query.md) keeps
// the matching purely lexical (string CONTAINS, no model call): it costs no
// tokens and covers the common "same compiler/bundler error" case.
//
// Two data paths, one answer shape:
//   - the SurrealDB projection (step_event / solved_by), attached by app/serve.go
//     when storage.surrealdb is on — internal/store owns the SurrealQL.
//   - the trajectory WAL file, which is the source of truth and the only data a
//     file-only gateway has. Reading it costs one file read per injected
//     request, so injection is gated behind knowledge.enabled.

// KnowledgeQuery is one "how was this fixed before" question.
type KnowledgeQuery struct {
	// RepoHash narrows the search to one project fingerprint. Empty means
	// "the gateway's own repo" for injection, and "any repo" for the HTTP API.
	RepoHash string
	// ErrorPattern is the stderr fragment to match (design: CONTAINS).
	ErrorPattern string
	// ToolName optionally restricts the search to one tool (Bash / Edit ...).
	ToolName string
	// Limit caps the number of matches. 0 means the documented default (5).
	Limit int
}

// KnowledgeMatch is one historical fix, in the shape the endpoint and the
// injected hint both use.
type KnowledgeMatch struct {
	Command       string            `json:"command"`
	StderrSummary string            `json:"stderr_summary"`
	FixTrajectory *TrajectoryRecord `json:"fix_trajectory,omitempty"`
	Confidence    float64           `json:"confidence"`
	ResolvedAt    time.Time         `json:"resolved_at"`
}

// KnowledgeSource answers knowledge queries from the database projection. It is
// implemented by internal/store (which is why it is an interface here: core must
// not import store). Without one, queries read the WAL file.
type KnowledgeSource interface {
	QueryKnowledge(ctx context.Context, q KnowledgeQuery) ([]KnowledgeMatch, error)
}

var knowledgeSource KnowledgeSource

// AttachKnowledgeSource wires the database-backed query path. A database-less
// deployment keeps the file path, so nothing here is required for the feature
// to work.
func AttachKnowledgeSource(src KnowledgeSource) { knowledgeSource = src }

// KnowledgeConfig is the config.json "knowledge" section. Pointer fields keep
// "omitted" distinguishable from "false", because the documented default for
// enabled is true while the zero value of bool is false.
type KnowledgeConfig struct {
	Enabled       *bool   `json:"enabled,omitempty"`
	MinConfidence float64 `json:"min_confidence,omitempty"`
	MaxInjects    int     `json:"max_injects,omitempty"`
	CrossRepo     *bool   `json:"cross_repo,omitempty"`
}

const (
	defaultKnowledgeMinConfidence = 0.5
	defaultKnowledgeMaxInjects    = 3
	defaultKnowledgeQueryLimit    = 5
	// maxPatternChars is the design's "first 200 characters" cap on the error
	// pattern: enough for the error type plus its location, short enough that
	// two occurrences of the same bug normalize to the same string.
	maxPatternChars = 200
)

// DefaultKnowledgeConfig is the documented default (design, section 四).
func DefaultKnowledgeConfig() KnowledgeConfig {
	on := true
	return KnowledgeConfig{Enabled: &on, MinConfidence: defaultKnowledgeMinConfidence, MaxInjects: defaultKnowledgeMaxInjects}
}

// IsEnabled resolves the总开关 (nil = the documented default, on).
func (c KnowledgeConfig) IsEnabled() bool { return c.Enabled == nil || *c.Enabled }

// CrossRepoAllowed reports whether a fix recorded with an empty repo_hash (a
// generic, cross-repository repair such as a network-level `pnpm install`
// workaround) may match.
func (c KnowledgeConfig) CrossRepoAllowed() bool { return c.CrossRepo != nil && *c.CrossRepo }

// MinConfidenceOrDefault resolves min_confidence (0 = documented default).
func (c KnowledgeConfig) MinConfidenceOrDefault() float64 {
	if c.MinConfidence <= 0 {
		return defaultKnowledgeMinConfidence
	}
	return c.MinConfidence
}

// MaxInjectsOrDefault resolves max_injects (0 = documented default).
func (c KnowledgeConfig) MaxInjectsOrDefault() int {
	if c.MaxInjects <= 0 {
		return defaultKnowledgeMaxInjects
	}
	return c.MaxInjects
}

// KnowledgeConfig returns the knowledge section snapshot (lock-free copy).
func (r *ModelRegistry) KnowledgeConfig() KnowledgeConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.Knowledge
}

// CurrentKnowledgeConfig returns the installed registry's knowledge section, or
// the documented default when no registry is configured (tests, first boot).
func CurrentKnowledgeConfig() KnowledgeConfig {
	reg := CurrentRegistry()
	if reg == nil {
		return DefaultKnowledgeConfig()
	}
	return reg.KnowledgeConfig()
}

// QueryKnowledge answers "how was this error fixed before" from the trajectory
// ledger. The database projection is used when attached; otherwise the WAL file
// (the source of truth) is scanned.
func QueryKnowledge(ctx context.Context, q KnowledgeQuery) ([]KnowledgeMatch, error) {
	if src := knowledgeSource; src != nil {
		return src.QueryKnowledge(ctx, q)
	}
	return queryKnowledgeFile(q)
}

// --- file path (WAL) ---------------------------------------------------------

// trajView is one trajectory rebuilt from its WAL lines, with its steps in
// their final (post-backfill) state.
type trajView struct {
	rec       TrajectoryRecord
	startedAt time.Time
	seq       int
	steps     map[string]StepEvent
}

func (v *trajView) sortedSteps() []StepEvent {
	out := make([]StepEvent, 0, len(v.steps))
	for _, st := range v.steps {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Turn != out[j].Turn {
			return out[i].Turn < out[j].Turn
		}
		return out[i].Index < out[j].Index
	})
	return out
}

// queryKnowledgeFile scans the trajectory WAL and returns the historical fixes
// for q's error pattern.
func queryKnowledgeFile(q KnowledgeQuery) ([]KnowledgeMatch, error) {
	records, err := ReadTrajectoryFile(TrajectoryPath())
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, nil
	}
	views := rebuildTrajectories(records)
	sortViews(views)

	cfg := CurrentKnowledgeConfig()
	limit := q.Limit
	if limit <= 0 {
		limit = defaultKnowledgeQueryLimit
	}
	repo := strings.TrimSpace(q.RepoHash)
	if repo == "" {
		repo = repoIdentity().hash
	}
	pattern := strings.ToLower(strings.TrimSpace(q.ErrorPattern))

	// Group failures by the same args_hash: the design's error-pattern rule.
	// Repeating the same failing command is what raises the confidence — a
	// bug seen five times is a pattern, not an accident.
	type groupKey struct{ repo, args string }
	groups := map[groupKey][]failHit{}
	var order []groupKey
	for _, v := range views {
		for _, st := range v.sortedSteps() {
			if st.Outcome != "failed" {
				continue
			}
			if q.ToolName != "" && !strings.EqualFold(st.ToolName, q.ToolName) {
				continue
			}
			if !knowledgeRepoMatches(cfg, repo, v.rec.RepoHash) {
				continue
			}
			if !KnowledgePatternMatches(pattern, st.StderrSummary) {
				continue
			}
			key := groupKey{repo: v.rec.RepoHash, args: st.ArgsHash}
			if _, ok := groups[key]; !ok {
				order = append(order, key)
			}
			groups[key] = append(groups[key], failHit{view: v, step: st})
		}
	}

	out := make([]KnowledgeMatch, 0, len(groups))
	for _, key := range order {
		hits := groups[key]
		first := hits[0]
		fix := findFixTrajectory(views, key.repo, key.args, first.view, first.step)
		if fix == nil {
			// No successful step with the same signature: the failure was never
			// resolved, so there is no repair path worth injecting. ("宁缺勿滥")
			continue
		}
		rec := fix.rec
		out = append(out, KnowledgeMatch{
			Command:       first.step.Command,
			StderrSummary: first.step.StderrSummary,
			FixTrajectory: &rec,
			Confidence:    knowledgeConfidence(len(hits)),
			ResolvedAt:    fix.startedAt,
		})
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return out[i].ResolvedAt.After(out[j].ResolvedAt)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// knowledgeStepKey identifies one step inside a trajectory (turn + index), the
// same key the projection uses.
func knowledgeStepKey(turn, index int) string {
	return fmt.Sprintf("%d|%d", turn, index)
}

// parseKnowledgeTime reads the WAL's local timestamp format. An unparsable
// value stays zero, which sorts as "oldest" instead of failing the query.
func parseKnowledgeTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.ParseInLocation(trajTimeLayout, s, time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

type failHit struct {
	view *trajView
	step StepEvent
}

// knowledgeReverseMatchFloor is the shortest stored stderr summary trusted for a
// reverse match (pattern CONTAINS summary). Without a floor a one-word summary
// such as "exit status 1" would match every failure that mentions it.
const knowledgeReverseMatchFloor = 12

// KnowledgePatternMatches reports whether the incoming pattern and a stored
// stderr summary describe the same failure.
//
// The design's rule is `stderr_summary CONTAINS $error_pattern`. Taken one-way
// it silently matches nothing: the injected needle is a 200-character window
// that carries more context than the stored summary (the trailing "exit status
// 1", the command's own chatter), and the stored summary is not normalized. So
// both sides are folded through extractErrorPattern first — line numbers and
// home paths become comparable — and containment is then checked in either
// direction. The reverse direction needs a reasonably long stored summary, or a
// stray word would match everything.
func KnowledgePatternMatches(pattern, stderrSummary string) bool {
	if pattern == "" {
		return true
	}
	hay := strings.ToLower(extractErrorPattern(stderrSummary))
	if hay == "" {
		return false
	}
	// The needle is normalized the same way, because a caller (the HTTP API) may
	// hand over raw stderr with its line numbers intact.
	needle := strings.ToLower(extractErrorPattern(pattern))
	if strings.Contains(hay, needle) {
		return true
	}
	return len([]rune(hay)) >= knowledgeReverseMatchFloor && strings.Contains(needle, hay)
}

// knowledgePosRe finds a folded file position ("main.go:N") inside a pattern.
var knowledgePosRe = regexp.MustCompile(`[\w./\-]*\.\w+:(?:N|\d+)`)

// KnowledgeNeedle is the coarse substring a database can search for: the first
// line of the pattern up to its file position, lowercased. It exists because
// SurrealQL cannot apply extractErrorPattern — the SQL narrows the candidates,
// KnowledgePatternMatches makes the final call.
func KnowledgeNeedle(pattern string) string {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return ""
	}
	if i := strings.IndexByte(p, '\n'); i >= 0 {
		p = strings.TrimSpace(p[:i])
	}
	if loc := knowledgePosRe.FindStringIndex(p); loc != nil && loc[0] > 0 {
		p = p[:loc[0]]
	}
	p = strings.TrimSpace(strings.TrimRight(p, ":,;.- "))
	if r := []rune(p); len(r) > 60 {
		p = strings.TrimSpace(string(r[:60]))
	}
	return strings.ToLower(p)
}

// knowledgeConfidence turns "how often this exact error was hit" into a
// confidence: one occurrence is a 0.6 lead, three reach the 0.8 bar the design
// uses to prove min_confidence filtering, five saturate at 1.0. A verified
// solved_by edge (database path) always dominates with 1.0.
func knowledgeConfidence(occurrences int) float64 {
	if occurrences < 1 {
		occurrences = 1
	}
	c := 0.5 + 0.1*float64(occurrences)
	if c > 1 {
		c = 1
	}
	return c
}

// knowledgeRepoMatches applies the repo rules: same fingerprint matches; an
// empty fingerprint (a generic repair) matches only when knowledge.cross_repo
// is on, which is exactly what that switch documents.
func knowledgeRepoMatches(cfg KnowledgeConfig, want, got string) bool {
	if want == "" {
		return true
	}
	if got == want {
		return true
	}
	return got == "" && cfg.CrossRepoAllowed()
}

// rebuildTrajectories folds the WAL lines into one view per trajectory. Steps
// from Backfills overwrite the pending placeholder, so a view holds each step in
// its final state.
func rebuildTrajectories(records []TrajectoryRecord) []*trajView {
	byID := map[string]*trajView{}
	var out []*trajView
	for _, rec := range records {
		if rec.TrajectoryID == "" {
			continue
		}
		v := byID[rec.TrajectoryID]
		if v == nil {
			v = &trajView{seq: len(out), steps: map[string]StepEvent{}}
			v.rec = rec
			v.startedAt = parseKnowledgeTime(rec.StartedAt)
			byID[rec.TrajectoryID] = v
			out = append(out, v)
		}
		if rec.SessionID != "" {
			v.rec.SessionID = rec.SessionID
		}
		if rec.RepoHash != "" {
			v.rec.RepoHash = rec.RepoHash
		}
		if rec.Model != "" {
			v.rec.Model = rec.Model
		}
		if rec.Client != "" {
			v.rec.Client = rec.Client
		}
		if rec.Status != "" {
			v.rec.Status = rec.Status
		}
		if t := parseKnowledgeTime(rec.StartedAt); !t.IsZero() && (v.startedAt.IsZero() || t.Before(v.startedAt)) {
			v.startedAt = t
		}
		for _, ts := range rec.Turns {
			v.rec.Turns = append(v.rec.Turns, ts)
		}
		for _, st := range rec.Steps {
			v.steps[knowledgeStepKey(st.Turn, st.Index)] = st
		}
		for _, st := range rec.Backfills {
			v.steps[knowledgeStepKey(st.Turn, st.Index)] = st
		}
	}
	for _, v := range out {
		// The view's meta carries the earliest start: it is the timestamp a fix
		// is dated by.
		v.rec.StartedAt = v.startedAt.Format(trajTimeLayout)
	}
	return out
}

// sortViews orders trajectories chronologically, which is what makes "later
// successful step" meaningful.
func sortViews(views []*trajView) {
	sort.SliceStable(views, func(i, j int) bool {
		if views[i].startedAt.Equal(views[j].startedAt) {
			return views[i].seq < views[j].seq
		}
		return views[i].startedAt.Before(views[j].startedAt)
	})
}

// findFixTrajectory returns the first trajectory whose successful step shares
// the failed step's repo_hash + args_hash and comes after it. This is the same
// strong rule internal/store uses to derive solved_by, so the file path and the
// database path agree on what a "fix" is.
func findFixTrajectory(views []*trajView, repoHash, argsHash string, failView *trajView, failStep StepEvent) *trajView {
	for _, v := range views {
		if v.rec.RepoHash != repoHash {
			continue
		}
		if !afterStep(v, failView, failStep) {
			continue
		}
		for _, st := range v.sortedSteps() {
			if st.Outcome == "ok" && st.ArgsHash == argsHash {
				return v
			}
		}
	}
	return nil
}

// afterStep reports whether v comes strictly after the failed step in
// (trajectory start, turn) order.
func afterStep(v, failView *trajView, failStep StepEvent) bool {
	if v.startedAt.After(failView.startedAt) {
		return true
	}
	if v.startedAt.Before(failView.startedAt) {
		return false
	}
	for _, st := range v.sortedSteps() {
		if st.Outcome == "ok" && st.Turn > failStep.Turn {
			return true
		}
	}
	return false
}

// --- error pattern extraction ------------------------------------------------

var (
	// filePosRe folds "main.go:42" / "main.go:42:7" into "main.go:N": the line
	// number is what changes between two occurrences of the same bug.
	filePosRe = regexp.MustCompile(`(\.[A-Za-z0-9_]+):\d+(?::\d+)?`)
	// lineWordRe folds "line 42" / "column 7" / "row 3".
	lineWordRe = regexp.MustCompile(`(?i)\b(line|column|col|row)\s+\d+`)
	// addrRe folds hex addresses and goroutine ids, which differ on every run.
	addrRe     = regexp.MustCompile(`0x[0-9a-fA-F]+`)
	spaceRunRe = regexp.MustCompile(`\s+`)
	// knowledgeMarker prefixes the injected system message; the console and the
	// ledger use it to tell an injected turn from a normal one.
	knowledgeMarker = "[XYLEM_KNOWLEDGE]"
)

// extractErrorPattern normalizes a stderr fragment into the string the knowledge
// query matches on: first 200 characters, home directory folded to ~, line and
// column numbers folded to N, whitespace collapsed. Two runs of the same bug
// produce the same pattern; two different bugs rarely do.
func extractErrorPattern(stderr string) string {
	if strings.TrimSpace(stderr) == "" {
		return ""
	}
	s := truncateRunes(stderr, maxPatternChars)
	s = foldHome(s)
	s = filePosRe.ReplaceAllString(s, "$1:N")
	s = lineWordRe.ReplaceAllString(s, "$1 N")
	s = addrRe.ReplaceAllString(s, "0xN")
	s = spaceRunRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// --- injection ---------------------------------------------------------------

// findLastToolResult returns the last role=tool message: the result the agent
// saw most recently, and therefore the result the next turn is reacting to.
func findLastToolResult(msgs []Message) *Message {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "tool" {
			m := msgs[i]
			return &m
		}
	}
	return nil
}

// toolResultFailed reports whether a tool result body reads as a failure, using
// the same classifier trajectory capture uses to backfill step_event.outcome.
func toolResultFailed(content string) bool {
	outcome, _ := classifyToolResult(content)
	return outcome == "failed"
}

// prependSystemMessage puts the knowledge hint in front of the conversation, so
// the model reads it before the error it is about to react to.
func prependSystemMessage(msgs []Message, hint string) []Message {
	out := make([]Message, 0, len(msgs)+1)
	out = append(out, Message{Role: "system", Content: hint})
	return append(out, msgs...)
}

// injectKnowledge runs the design's pre-flight step: look at the last tool
// result, and when it failed, prepend the historical repairs to the request. It
// returns how many matches were injected (0 = nothing changed), which lands in
// the request ledger as knowledge_injected.
//
// Every failure mode is a no-op: a knowledge lookup must never fail a request.
func injectKnowledge(req *ChatRequest) int {
	if req == nil || len(req.Messages) == 0 {
		return 0
	}
	cfg := CurrentKnowledgeConfig()
	if !cfg.IsEnabled() {
		return 0
	}
	last := findLastToolResult(req.Messages)
	if last == nil || !toolResultFailed(last.Content) {
		return 0
	}
	pattern := extractErrorPattern(last.Content)
	if pattern == "" {
		return 0
	}
	matches, err := QueryKnowledge(context.Background(), KnowledgeQuery{
		RepoHash:     repoIdentity().hash,
		ErrorPattern: pattern,
		Limit:        cfg.MaxInjectsOrDefault(),
	})
	if err != nil || len(matches) == 0 {
		return 0
	}
	minConfidence := cfg.MinConfidenceOrDefault()
	kept := make([]KnowledgeMatch, 0, len(matches))
	for _, m := range matches {
		if m.Confidence < minConfidence {
			continue
		}
		kept = append(kept, m)
	}
	if len(kept) == 0 {
		return 0
	}
	if max := cfg.MaxInjectsOrDefault(); len(kept) > max {
		kept = kept[:max]
	}
	req.Messages = prependSystemMessage(req.Messages, formatKnowledgeHint(kept))
	req.KnowledgeInjected = len(kept)
	return len(kept)
}

// formatKnowledgeHint renders the matches into the design's prompt template.
func formatKnowledgeHint(matches []KnowledgeMatch) string {
	var b strings.Builder
	b.WriteString(knowledgeMarker)
	b.WriteString(" 这个报错历史上是这样修好的：\n")
	for i, m := range matches {
		fmt.Fprintf(&b, "\n第 %d 次修复（%s，%s，置信度 %.1f）：\n", i+1, knowledgeDate(m.ResolvedAt), knowledgeModel(m.FixTrajectory), m.Confidence)
		if m.Command != "" {
			fmt.Fprintf(&b, "  命令：%s\n", m.Command)
		}
		if m.StderrSummary != "" {
			fmt.Fprintf(&b, "  报错：%s\n", oneLine(m.StderrSummary))
		}
		if fix := fixSummary(m.FixTrajectory); fix != "" {
			fmt.Fprintf(&b, "  修复：%s\n", fix)
		}
	}
	b.WriteString("\n建议：先照最可信的一条修复路径排查，别在同一个报错上原地重试。")
	return b.String()
}

func knowledgeDate(t time.Time) string {
	if t.IsZero() {
		return "时间未知"
	}
	return t.Format("2006-01-02")
}

func knowledgeModel(rec *TrajectoryRecord) string {
	if rec == nil || rec.Model == "" {
		return "模型未知"
	}
	return rec.Model
}

// fixSummary is the last assistant turn of the fixing trajectory: the sentence
// that describes what the agent changed. Turns are already compressed to 200
// characters by trajectory capture.
func fixSummary(rec *TrajectoryRecord) string {
	if rec == nil {
		return ""
	}
	for i := len(rec.Turns) - 1; i >= 0; i-- {
		if rec.Turns[i].Role == "assistant" && strings.TrimSpace(rec.Turns[i].Content) != "" {
			return oneLine(rec.Turns[i].Content)
		}
	}
	return ""
}

func oneLine(s string) string {
	return strings.TrimSpace(spaceRunRe.ReplaceAllString(s, " "))
}
