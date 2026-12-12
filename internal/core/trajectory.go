package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Trajectory capture: the "process" ledger that sits next to the request
// ledger (stats.jsonl). stats answers "who used which model and how many
// tokens"; trajectory answers "what did the agent actually do, and what fixed
// the failed command".
//
// The design (docs/design/trajectory-store.md) makes the file the source of
// truth and SurrealDB a projection of it. This file owns the file side:
//
//   - one line per request (a "turn") appended to trajectory.jsonl
//   - a step_event per tool call, written with outcome=pending
//   - on the NEXT request, role=tool messages are matched back to the pending
//     step_event by tool_call_id, so exit_code / stderr_summary / outcome are
//     backfilled. Without this backfill a step_event never learns its result,
//     and solved_by could never be derived.
//
// Everything here is strictly side-path: it is gated behind
// trajectory.enable (default false) and a disk failure only logs a warning —
// the forwarded request is never blocked or failed.

// TrajectoryConfig is the config.json "trajectory" section. Zero value keeps
// the feature off, so an upgraded gateway behaves exactly as before until an
// operator opts in (same contract as storage.surrealdb.enable).
type TrajectoryConfig struct {
	Enable        bool     `json:"enable"`
	EnableRepos   []string `json:"enable_repos,omitempty"`
	ExcludeRepos  []string `json:"exclude_repos,omitempty"`
	RetentionDays int      `json:"retention_days,omitempty"`
}

// DefaultTrajectoryConfig is the documented default: off.
func DefaultTrajectoryConfig() TrajectoryConfig {
	return TrajectoryConfig{Enable: false}
}

// TurnSummary is one compressed turn of the message chain: role, the first
// few hundred characters, and the tool call names/hashes. Full text stays in
// the WAL file and is pruned by retention; the projection only needs this.
type TurnSummary struct {
	Turn      int               `json:"turn"`
	Role      string            `json:"role"`
	Content   string            `json:"content"`
	ToolCalls []ToolCallSummary `json:"tool_calls,omitempty"`
}

// ToolCallSummary keeps a tool call's shape without its (possibly huge)
// arguments: the name plus the normalized-argument hash.
type ToolCallSummary struct {
	Name     string `json:"name"`
	ArgsHash string `json:"args_hash"`
}

// StepEvent is one tool call and, once the result arrives in the next
// request, its outcome.
type StepEvent struct {
	TrajectoryID  string `json:"trajectory_id"`
	Turn          int    `json:"turn"`
	Index         int    `json:"index"`
	ToolCallID    string `json:"tool_call_id,omitempty"`
	ToolName      string `json:"tool_name"`
	Command       string `json:"command,omitempty"`
	ArgsHash      string `json:"args_hash"`
	ExitCode      *int   `json:"exit_code,omitempty"`
	StderrSummary string `json:"stderr_summary,omitempty"`
	Outcome       string `json:"outcome"` // ok / failed / pending
}

// TrajectoryRecord is one line of trajectory.jsonl: a single request's turn
// within a session, plus the step events it created (Steps) and the pending
// step events it backfilled (Backfills).
type TrajectoryRecord struct {
	TrajectoryID string        `json:"trajectory_id"`
	SessionID    string        `json:"session_id"`
	RepoHash     string        `json:"repo_hash"`
	Client       string        `json:"client"`
	Model        string        `json:"model"`
	Status       string        `json:"status"` // success / failed / aborted
	Turn         int           `json:"turn"`
	TotalTokens  int           `json:"total_tokens"`
	StartedAt    string        `json:"started_at"`
	EndedAt      string        `json:"ended_at,omitempty"`
	Turns        []TurnSummary `json:"turns,omitempty"`
	Steps        []StepEvent   `json:"steps,omitempty"`
	Backfills    []StepEvent   `json:"backfills,omitempty"`
}

const (
	trajTimeLayout = "2006-01-02 15:04:05"
	// maxTurnChars / maxStderrChars are the compression caps from the design.
	maxTurnChars   = 200
	maxStderrChars = 500
	// trajSessionIdle evicts sessions nobody has touched for a while.
	trajSessionIdle = 30 * time.Minute
)

var (
	exitCodeRe  = regexp.MustCompile(`(?i)(?:exit code|exit status)[:\s]*(-?\d+)`)
	secretToken = regexp.MustCompile(`sk-[A-Za-z0-9_\-]{6,}`)

	trajFileMu sync.Mutex

	trajSessions sync.Map // session_id -> *trajSession
)

// trajSession is the in-memory identity of one agent session. It survives
// across requests so the turn counter keeps climbing and pending step events
// can be matched by tool_call_id when their results arrive.
type trajSession struct {
	mu           sync.Mutex
	trajectoryID string
	sessionID    string
	startedAt    time.Time
	turn         int
	pending      map[string]StepEvent // tool_call_id -> step awaiting its result
	lastSeen     time.Time
}

// TrajectoryPath returns the JSONL file holding the trajectory WAL.
func TrajectoryPath() string {
	if p := os.Getenv("XYLEM_TRAJECTORY"); p != "" {
		return p
	}
	return filepath.Join(ConfigDir(), "trajectory.jsonl")
}

// TrajectoryEnabled reports whether trajectory capture is on for this gateway.
func TrajectoryEnabled() bool {
	reg := CurrentRegistry()
	if reg == nil {
		return false
	}
	return reg.TrajectoryConfig().Enable
}

// TrajectoryConfig returns the trajectory section snapshot (lock-free copy).
func (r *ModelRegistry) TrajectoryConfig() TrajectoryConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.Trajectory
}

// trajTxn is one request's pending trajectory write. beginTrajectory returns
// nil when the feature is off, which keeps every call site a nil-safe no-op.
type trajTxn struct {
	sess         *trajSession
	sessionID    string
	trajectoryID string
	turn         int
	startedAt    time.Time
	backfills    []StepEvent
}

// beginTrajectory starts a trajectory turn for req, or returns nil when the
// feature is disabled, the repo is filtered out, or req is nil.
func beginTrajectory(req *ChatRequest) *trajTxn {
	if req == nil || !TrajectoryEnabled() {
		return nil
	}
	if !repoAllowed() {
		return nil
	}
	sid := sessionIDFor(req)
	if sid == "" {
		// No session identity: give this request its own one-off trajectory so
		// it still lands in the WAL, just without cross-turn chaining.
		sid = "req-" + randomHex()
	}
	sess := getOrCreateTrajSession(sid)
	sess.mu.Lock()
	defer sess.mu.Unlock()
	sess.turn++
	sess.lastSeen = time.Now()
	backfills := sess.backfillLocked(req.Messages)
	return &trajTxn{
		sess:         sess,
		sessionID:    sid,
		trajectoryID: sess.trajectoryID,
		turn:         sess.turn,
		startedAt:    time.Now(),
		backfills:    backfills,
	}
}

// record finishes a turn from a one-shot response.
func (t *trajTxn) record(req *ChatRequest, resp *ChatResponse, err error) {
	if t == nil {
		return
	}
	model := ""
	content := ""
	var calls []ToolCall
	tokens := 0
	if req != nil {
		model = req.Model
	}
	if resp != nil {
		if resp.Model != "" {
			model = resp.Model
		}
		if len(resp.Choices) > 0 {
			content = resp.Choices[0].Message.Content
			calls = resp.Choices[0].Message.ToolCalls
		}
		tokens = resp.Usage.TotalTokens
	}
	t.finish(req, model, content, calls, tokens, err)
}

// recordStream finishes a turn from a streamed response. Tool calls arrive as
// deltas; streamVia reassembles them into res.ToolCalls.
func (t *trajTxn) recordStream(req *ChatRequest, res *StreamResult, err error) {
	if t == nil {
		return
	}
	model := ""
	content := ""
	var calls []ToolCall
	tokens := 0
	if req != nil {
		model = req.Model
	}
	if res != nil {
		if res.Model != "" {
			model = res.Model
		}
		calls = res.ToolCalls
		if res.Usage != nil {
			tokens = res.Usage.TotalTokens
		}
	}
	t.finish(req, model, content, calls, tokens, err)
}

func (t *trajTxn) finish(req *ChatRequest, model, content string, calls []ToolCall, tokens int, err error) {
	status := "success"
	if err != nil {
		status = "failed"
	}
	client := ""
	if req != nil {
		client = req.Client
	}

	steps := t.sess.newStepsLocked(t.turn, calls)

	summaries := make([]ToolCallSummary, 0, len(calls))
	for _, c := range calls {
		summaries = append(summaries, ToolCallSummary{
			Name:     c.Function.Name,
			ArgsHash: argsHash(c.Function.Name, c.Function.Arguments),
		})
	}

	rec := TrajectoryRecord{
		TrajectoryID: t.trajectoryID,
		SessionID:    t.sessionID,
		RepoHash:     repoIdentity().hash,
		Client:       client,
		Model:        model,
		Status:       status,
		Turn:         t.turn,
		TotalTokens:  tokens,
		StartedAt:    t.startedAt.Format(trajTimeLayout),
		EndedAt:      time.Now().Format(trajTimeLayout),
		Turns: []TurnSummary{{
			Turn:      t.turn,
			Role:      "assistant",
			Content:   truncateRunes(content, maxTurnChars),
			ToolCalls: summaries,
		}},
		Steps:     steps,
		Backfills: t.backfills,
	}
	appendTrajectory(rec)
}

// newStepsLocked builds the pending step events for this turn's tool calls and
// registers them for backfill by the next request. The caller holds sess.mu.
func (s *trajSession) newStepsLocked(turn int, calls []ToolCall) []StepEvent {
	if len(calls) == 0 {
		return nil
	}
	out := make([]StepEvent, 0, len(calls))
	for i, c := range calls {
		se := StepEvent{
			TrajectoryID: s.trajectoryID,
			Turn:         turn,
			Index:        i,
			ToolCallID:   c.ID,
			ToolName:     c.Function.Name,
			Command:      extractCommand(c.Function.Arguments),
			ArgsHash:     argsHash(c.Function.Name, c.Function.Arguments),
			Outcome:      "pending",
		}
		if c.ID != "" {
			s.pending[c.ID] = se
		}
		out = append(out, se)
	}
	return out
}

// backfillLocked matches role=tool messages in the new request back to the
// pending step events of the previous turn, by tool_call_id. It returns the
// updated step events so they can be written on this line.
func (s *trajSession) backfillLocked(msgs []Message) []StepEvent {
	if len(s.pending) == 0 {
		return nil
	}
	var out []StepEvent
	for _, m := range msgs {
		if m.Role != "tool" || m.ToolCallID == "" {
			continue
		}
		se, ok := s.pending[m.ToolCallID]
		if !ok {
			continue
		}
		outcome, code := classifyToolResult(m.Content)
		se.Outcome = outcome
		se.ExitCode = code
		se.StderrSummary = sanitizeStderr(m.Content)
		delete(s.pending, m.ToolCallID)
		out = append(out, se)
	}
	return out
}

// getOrCreateTrajSession returns the session for sid, creating it with a
// content-derived trajectory id on first sight. idle sessions are pruned.
func getOrCreateTrajSession(sid string) *trajSession {
	if v, ok := trajSessions.Load(sid); ok {
		return v.(*trajSession)
	}
	now := time.Now()
	sum := sha256.Sum256([]byte(sid + "|" + now.UTC().Format(time.RFC3339Nano)))
	sess := &trajSession{
		trajectoryID: "traj-" + hex.EncodeToString(sum[:10]),
		sessionID:    sid,
		startedAt:    now,
		pending:      map[string]StepEvent{},
		lastSeen:     now,
	}
	actual, loaded := trajSessions.LoadOrStore(sid, sess)
	if !loaded {
		pruneTrajSessions(now)
		return sess
	}
	return actual.(*trajSession)
}

// pruneTrajSessions drops sessions idle beyond trajSessionIdle.
func pruneTrajSessions(now time.Time) {
	trajSessions.Range(func(k, v any) bool {
		s := v.(*trajSession)
		s.mu.Lock()
		idle := now.Sub(s.lastSeen) > trajSessionIdle
		s.mu.Unlock()
		if idle {
			trajSessions.Delete(k)
		}
		return true
	})
}

// sessionIDFor derives a session identity: an explicit header first, then a
// feature hash (client + first user message), which stays stable across a
// conversation without depending on the client sending anything.
func sessionIDFor(req *ChatRequest) string {
	for _, h := range []string{"X-Session-Id", "X-Session-ID", "X-Opencode-Session", "X-Claude-Code-Session-Id", "X-Claude-Session-Id"} {
		if v := strings.TrimSpace(req.Headers[h]); v != "" {
			return v
		}
	}
	firstUser := ""
	for _, m := range req.Messages {
		if m.Role == "user" && m.Content != "" {
			firstUser = m.Content
			break
		}
	}
	if firstUser == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(req.Client + "|" + truncateRunes(firstUser, 200)))
	return "fh-" + hex.EncodeToString(sum[:8])
}

// appendTrajectory appends one record as a single JSON line. A write failure is
// logged and swallowed: trajectory is a side path and must never fail a request.
func appendTrajectory(rec TrajectoryRecord) {
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	trajFileMu.Lock()
	defer trajFileMu.Unlock()
	path := TrajectoryPath()
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "[xylem] trajectory capture skipped, cannot create dir: %v\n", err)
			return
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[xylem] trajectory capture skipped, cannot open file: %v\n", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		fmt.Fprintf(os.Stderr, "[xylem] trajectory capture skipped, write failed: %v\n", err)
	}
}

// ReadTrajectoryFile parses every non-empty line of the WAL. Broken lines are
// skipped, never fatal: one corrupt append must not blind the projection.
func ReadTrajectoryFile(path string) ([]TrajectoryRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []TrajectoryRecord
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		var rec TrajectoryRecord
		if json.Unmarshal([]byte(line), &rec) != nil || rec.TrajectoryID == "" {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}

// argsHash is the shared signature: normalized JSON arguments hashed to 16 hex
// characters. It mirrors the loop-breaker's normalization (sorted keys) so the
// same action is "the same" in both features.
func argsHash(name, args string) string {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write([]byte(normalizeArgsJSON(args)))
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// normalizeArgsJSON sorts object keys (encoding/json does this for maps) and
// re-serializes, so {"b":1,"a":2} and {"a":2,"b":1} hash the same. Array order
// is preserved because it can be meaningful.
func normalizeArgsJSON(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return s
	}
	return string(b)
}

// classifyToolResult reads a role=tool message body into (outcome, exit_code).
func classifyToolResult(s string) (string, *int) {
	if m := exitCodeRe.FindStringSubmatch(s); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			if n != 0 {
				return "failed", &n
			}
			return "ok", &n
		}
	}
	low := strings.ToLower(s)
	if strings.Contains(s, "[tool error]") ||
		strings.Contains(low, "panic:") ||
		strings.Contains(low, "failed") ||
		strings.Contains(low, "error") {
		return "failed", nil
	}
	return "ok", nil
}

// extractCommand pulls a shell command out of a tool call's arguments (Bash
// style tools carry a "command" or "cmd" field), folding the home path.
func extractCommand(args string) string {
	var m map[string]any
	if json.Unmarshal([]byte(args), &m) != nil {
		return ""
	}
	for _, key := range []string{"command", "cmd"} {
		if v, ok := m[key].(string); ok && v != "" {
			return foldHome(v)
		}
	}
	return ""
}

// sanitizeStderr folds the home directory to ~, redacts sk- tokens and keeps
// only the first maxStderrChars characters, so a leaked secret or user name
// never reaches the database.
func sanitizeStderr(s string) string {
	if s == "" {
		return ""
	}
	s = foldHome(s)
	s = secretToken.ReplaceAllString(s, "sk-***")
	return truncateRunes(s, maxStderrChars)
}

// foldHome replaces the user's home directory with ~.
func foldHome(s string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		s = strings.ReplaceAll(s, home, "~")
	}
	return s
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func randomHex() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

// repoInfo is the project fingerprint: git origin plus absolute path. Cached
// for the process — it does not change while the gateway runs.
type repoInfo struct {
	hash   string
	remote string
	dir    string
}

var (
	repoOnce sync.Once
	repoVal  repoInfo
)

func repoIdentity() repoInfo {
	repoOnce.Do(func() {
		dir, _ := os.Getwd()
		remote := ""
		if out, err := exec.Command("git", "config", "--get", "remote.origin.url").Output(); err == nil {
			remote = strings.TrimSpace(string(out))
		}
		sum := sha256.Sum256([]byte(remote + "|" + dir))
		repoVal = repoInfo{hash: hex.EncodeToString(sum[:8]), remote: remote, dir: dir}
	})
	return repoVal
}

// repoAllowed applies trajectory.enable_repos / exclude_repos. An entry may be
// the repo_hash, the remote URL, or the directory base name.
func repoAllowed() bool {
	reg := CurrentRegistry()
	if reg == nil {
		return false
	}
	cfg := reg.TrajectoryConfig()
	id := repoIdentity()
	base := filepath.Base(id.dir)
	match := func(list []string) bool {
		for _, e := range list {
			e = strings.TrimSpace(e)
			if e == "" {
				continue
			}
			if e == id.hash || strings.EqualFold(e, id.remote) || e == base {
				return true
			}
		}
		return false
	}
	if len(cfg.EnableRepos) > 0 && !match(cfg.EnableRepos) {
		return false
	}
	if len(cfg.ExcludeRepos) > 0 && match(cfg.ExcludeRepos) {
		return false
	}
	return true
}
