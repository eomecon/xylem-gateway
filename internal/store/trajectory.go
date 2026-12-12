package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"
	"github.com/surrealdb/surrealdb.go/v2/pkg/models"

	"github.com/eomecon/xylem/internal/core"
)

// TrajectorySink projects the trajectory WAL (core.TrajectoryRecord lines)
// into the `trajectory` and `step_event` tables, and derives the `solved_by`
// graph edge. It is a separate interface (like Querier) so a stats-only Sink
// never has to stub it out.
type TrajectorySink interface {
	// UpsertTrajectory is a full, idempotent rebuild from the WAL lines it is
	// given: the same records replayed twice produce the same rows and edges.
	UpsertTrajectory(ctx context.Context, records []core.TrajectoryRecord) error
	// QuerySolvedBy returns the solved_by edges whose failed command contains
	// command (empty = all). It answers "this command failed; what fixed it".
	QuerySolvedBy(ctx context.Context, command string) ([]SolvedByRow, error)
}

// SolvedByRow is one solved_by edge joined with the failed step and the fixing
// trajectory, in the shape the console / CLI reads.
type SolvedByRow struct {
	FailedID   string    `json:"failed_id"`
	Command    string    `json:"command"`
	ArgsHash   string    `json:"args_hash"`
	ExitCode   *int      `json:"exit_code,omitempty"`
	FixID      string    `json:"fix_id"`
	FixModel   string    `json:"fix_model"`
	Verified   bool      `json:"verified"`
	Confidence float64   `json:"confidence"`
	ResolvedAt time.Time `json:"resolved_at"`
}

// trajectorySchema defines the two document tables and the solved_by relation
// edge exactly as docs/design/trajectory-store.md specifies. Best effort: a
// non-root SurrealDB user cannot DEFINE, and the upserts still work against a
// pre-created schema.
const trajectorySchema = `
DEFINE TABLE IF NOT EXISTS trajectory SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS session_id   ON trajectory TYPE string;
DEFINE FIELD IF NOT EXISTS repo_hash    ON trajectory TYPE string;
DEFINE FIELD IF NOT EXISTS client       ON trajectory TYPE string;
DEFINE FIELD IF NOT EXISTS model        ON trajectory TYPE string;
DEFINE FIELD IF NOT EXISTS status       ON trajectory TYPE string;
DEFINE FIELD IF NOT EXISTS total_tokens ON trajectory TYPE int;
DEFINE FIELD IF NOT EXISTS turns        ON trajectory TYPE array<object> FLEXIBLE;
DEFINE FIELD IF NOT EXISTS started_at   ON trajectory TYPE datetime;
DEFINE FIELD IF NOT EXISTS ended_at     ON trajectory TYPE option<datetime>;
DEFINE INDEX IF NOT EXISTS idx_t_session ON trajectory FIELDS session_id;
DEFINE INDEX IF NOT EXISTS idx_t_repo    ON trajectory FIELDS repo_hash;
DEFINE INDEX IF NOT EXISTS idx_t_status  ON trajectory FIELDS status;

DEFINE TABLE IF NOT EXISTS step_event SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS trajectory     ON step_event TYPE record<trajectory>;
DEFINE FIELD IF NOT EXISTS turn           ON step_event TYPE int;
DEFINE FIELD IF NOT EXISTS tool_name      ON step_event TYPE string;
DEFINE FIELD IF NOT EXISTS command        ON step_event TYPE option<string>;
DEFINE FIELD IF NOT EXISTS args_hash      ON step_event TYPE string;
DEFINE FIELD IF NOT EXISTS exit_code      ON step_event TYPE option<int>;
DEFINE FIELD IF NOT EXISTS stderr_summary ON step_event TYPE option<string>;
DEFINE FIELD IF NOT EXISTS outcome        ON step_event TYPE string;
DEFINE INDEX IF NOT EXISTS idx_s_traj    ON step_event FIELDS trajectory;
DEFINE INDEX IF NOT EXISTS idx_s_outcome ON step_event FIELDS outcome;
DEFINE INDEX IF NOT EXISTS idx_s_cmd     ON step_event FIELDS command;
DEFINE INDEX IF NOT EXISTS idx_s_args    ON step_event FIELDS args_hash;

DEFINE TABLE IF NOT EXISTS solved_by TYPE RELATION IN step_event OUT trajectory SCHEMAFULL;
DEFINE FIELD IF NOT EXISTS verified    ON solved_by TYPE bool DEFAULT false;
DEFINE FIELD IF NOT EXISTS confidence  ON solved_by TYPE float DEFAULT 0.0;
DEFINE FIELD IF NOT EXISTS resolved_at ON solved_by TYPE datetime DEFAULT time::now();
DEFINE INDEX IF NOT EXISTS idx_solved_in  ON solved_by FIELDS in;
DEFINE INDEX IF NOT EXISTS idx_solved_out ON solved_by FIELDS out;
`

// ensureTrajectorySchema creates the trajectory tables and indexes. Called once
// per connection, right after the base tables.
func ensureTrajectorySchema(ctx context.Context, db *surrealdb.DB) {
	_, _ = surrealdb.Query[any](ctx, db, trajectorySchema, nil)
}

// UpsertTrajectory implements TrajectorySink on the SurrealDB sink.
func (s *surrealSink) UpsertTrajectory(ctx context.Context, records []core.TrajectoryRecord) error {
	merged := mergeTrajectoryRecords(records)
	if len(merged) == 0 {
		return nil
	}
	for _, m := range merged {
		if err := s.upsertTrajectoryRecord(ctx, m); err != nil {
			return err
		}
		for _, st := range m.sortedSteps() {
			if err := s.upsertStepEvent(ctx, m, st); err != nil {
				return err
			}
		}
	}
	return s.deriveSolvedBy(ctx, merged)
}

// upsertTrajectoryRecord writes the merged trajectory document.
func (s *surrealSink) upsertTrajectoryRecord(ctx context.Context, m *mergedTraj) error {
	rec := map[string]any{
		"session_id":   m.sessionID,
		"repo_hash":    m.repoHash,
		"client":       m.client,
		"model":        m.model,
		"status":       m.status,
		"total_tokens": m.totalTokens,
		"turns":        m.sortedTurns(),
		"started_at":   m.startedAt,
	}
	if !m.endedAt.IsZero() {
		rec["ended_at"] = m.endedAt
	}
	_, err := surrealdb.Upsert[any](ctx, s.db, trajectoryRecordID(m.id), rec)
	return err
}

// upsertStepEvent writes one step_event in its final (post-backfill) state.
func (s *surrealSink) upsertStepEvent(ctx context.Context, m *mergedTraj, st core.StepEvent) error {
	rec := map[string]any{
		"trajectory": trajectoryRecordID(m.id),
		"turn":       st.Turn,
		"tool_name":  st.ToolName,
		"args_hash":  st.ArgsHash,
		"outcome":    st.Outcome,
	}
	if st.Command != "" {
		rec["command"] = st.Command
	}
	if st.ExitCode != nil {
		rec["exit_code"] = *st.ExitCode
	}
	if st.StderrSummary != "" {
		rec["stderr_summary"] = st.StderrSummary
	}
	_, err := surrealdb.Upsert[any](ctx, s.db, stepEventRecordID(m.id, st.Turn, st.Index), rec)
	return err
}

// deriveSolvedBy builds a solved_by edge when a later successful step shares
// the same repo_hash + args_hash as an earlier failed step. This is the design's
// strong rule (verified=true, confidence=1.0); weaker rules are deliberately
// left out for P0 ("宁缺勿滥"). Edge creation is idempotent.
func (s *surrealSink) deriveSolvedBy(ctx context.Context, merged []*mergedTraj) error {
	// Chronological order: by started_at, first appearance breaks ties.
	ordered := make([]*mergedTraj, len(merged))
	copy(ordered, merged)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].startedAt.Equal(ordered[j].startedAt) {
			return ordered[i].seq < ordered[j].seq
		}
		return ordered[i].startedAt.Before(ordered[j].startedAt)
	})

	// repo|args_hash -> first failed step still awaiting a fix.
	type failRef struct {
		trajID string
		turn   int
		index  int
	}
	pending := map[string]failRef{}
	type edge struct {
		failStep string
		fixTraj  string
	}
	var edges []edge

	for _, m := range ordered {
		for _, st := range m.sortedSteps() {
			key := m.repoHash + "|" + st.ArgsHash
			switch st.Outcome {
			case "failed":
				if _, ok := pending[key]; !ok {
					pending[key] = failRef{trajID: m.id, turn: st.Turn, index: st.Index}
				}
			case "ok":
				if fr, ok := pending[key]; ok {
					edges = append(edges, edge{
						failStep: stepEventIDString(fr.trajID, fr.turn, fr.index),
						fixTraj:  trajectoryIDString(m.id),
					})
					delete(pending, key)
				}
			}
		}
	}

	for _, e := range edges {
		exists, err := s.solvedByExists(ctx, e.failStep, e.fixTraj)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if err := s.relateSolvedBy(ctx, e.failStep, e.fixTraj); err != nil {
			return err
		}
	}
	return nil
}

// solvedByExists reports whether the edge is already present (replay guard).
func (s *surrealSink) solvedByExists(ctx context.Context, failStep, fixTraj string) (bool, error) {
	res, err := surrealdb.Query[[]map[string]any](ctx, s.db,
		"SELECT id FROM solved_by WHERE in = $f AND out = $t LIMIT 1",
		map[string]any{
			"f": models.NewRecordID("step_event", failStep),
			"t": models.NewRecordID("trajectory", fixTraj),
		})
	if err != nil {
		return false, err
	}
	if res == nil || len(*res) == 0 {
		return false, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return false, first.Error
	}
	return len(first.Result) > 0, nil
}

// relateSolvedBy creates the edge with the strong-rule confidence.
func (s *surrealSink) relateSolvedBy(ctx context.Context, failStep, fixTraj string) error {
	res, err := surrealdb.Query[any](ctx, s.db,
		"RELATE $f->solved_by->$t SET verified = true, confidence = 1.0, resolved_at = time::now()",
		map[string]any{
			"f": models.NewRecordID("step_event", failStep),
			"t": models.NewRecordID("trajectory", fixTraj),
		})
	if err != nil {
		return err
	}
	return firstQueryError(res, "relate solved_by")
}

// QuerySolvedBy implements the read side: it joins each solved_by edge to the
// failed step and the fixing trajectory, optionally filtering by command.
func (s *surrealSink) QuerySolvedBy(ctx context.Context, command string) ([]SolvedByRow, error) {
	type edgeRow struct {
		FailedID   string    `json:"failed_id"`
		FixID      string    `json:"fix_id"`
		Verified   bool      `json:"verified"`
		Confidence float64   `json:"confidence"`
		ResolvedAt time.Time `json:"resolved_at"`
	}
	res, err := surrealdb.Query[[]edgeRow](ctx, s.db,
		"SELECT type::string(in) AS failed_id, type::string(out) AS fix_id, verified, confidence, resolved_at FROM solved_by",
		map[string]any{})
	if err != nil {
		return nil, err
	}
	if res == nil || len(*res) == 0 || (*res)[0].Error != nil {
		return nil, nil
	}
	edges := (*res)[0].Result
	if len(edges) == 0 {
		return []SolvedByRow{}, nil
	}

	failIDs := make([]string, 0, len(edges))
	fixIDs := make([]string, 0, len(edges))
	for _, e := range edges {
		failIDs = append(failIDs, e.FailedID)
		fixIDs = append(fixIDs, e.FixID)
	}

	type stepMeta struct {
		ID       string  `json:"id"`
		Command  *string `json:"command"`
		ArgsHash string  `json:"args_hash"`
		ExitCode *int    `json:"exit_code"`
	}
	steps, err := fetchByStringIDs[[]stepMeta](ctx, s.db,
		"SELECT type::string(id) AS id, command, args_hash, exit_code FROM step_event WHERE type::string(id) IN $ids", failIDs)
	if err != nil {
		return nil, err
	}
	stepByID := map[string]stepMeta{}
	for _, st := range steps {
		stepByID[st.ID] = st
	}

	type trajMeta struct {
		ID    string `json:"id"`
		Model string `json:"model"`
	}
	trajs, err := fetchByStringIDs[[]trajMeta](ctx, s.db,
		"SELECT type::string(id) AS id, model FROM trajectory WHERE type::string(id) IN $ids", fixIDs)
	if err != nil {
		return nil, err
	}
	modelByID := map[string]string{}
	for _, t := range trajs {
		modelByID[t.ID] = t.Model
	}

	needle := strings.ToLower(strings.TrimSpace(command))
	out := make([]SolvedByRow, 0, len(edges))
	for _, e := range edges {
		st := stepByID[e.FailedID]
		cmd := ""
		if st.Command != nil {
			cmd = *st.Command
		}
		if needle != "" && !strings.Contains(strings.ToLower(cmd), needle) {
			continue
		}
		out = append(out, SolvedByRow{
			FailedID:   e.FailedID,
			Command:    cmd,
			ArgsHash:   st.ArgsHash,
			ExitCode:   st.ExitCode,
			FixID:      e.FixID,
			FixModel:   modelByID[e.FixID],
			Verified:   e.Verified,
			Confidence: e.Confidence,
			ResolvedAt: e.ResolvedAt,
		})
	}
	return out, nil
}

// fetchByStringIDs runs a SELECT ... WHERE type::string(id) IN $ids query.
func fetchByStringIDs[T any](ctx context.Context, db *surrealdb.DB, stmt string, ids []string) (T, error) {
	var zero T
	res, err := surrealdb.Query[T](ctx, db, stmt, map[string]any{"ids": ids})
	if err != nil {
		return zero, err
	}
	if res == nil || len(*res) == 0 {
		return zero, nil
	}
	if (*res)[0].Error != nil {
		return zero, (*res)[0].Error
	}
	return (*res)[0].Result, nil
}

// --- record id helpers -------------------------------------------------------

func key16(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func trajectoryIDString(trajID string) string { return key16("trajectory:" + trajID) }

func trajectoryRecordID(trajID string) models.RecordID {
	return models.NewRecordID("trajectory", trajectoryIDString(trajID))
}

func stepEventIDString(trajID string, turn, index int) string {
	return key16(fmt.Sprintf("step:%s:%d:%d", trajID, turn, index))
}

func stepEventRecordID(trajID string, turn, index int) models.RecordID {
	return models.NewRecordID("step_event", stepEventIDString(trajID, turn, index))
}

// --- merge (WAL lines -> per-trajectory documents) ---------------------------

type mergedTraj struct {
	id          string
	sessionID   string
	repoHash    string
	client      string
	model       string
	status      string
	totalTokens int
	startedAt   time.Time
	endedAt     time.Time
	seq         int
	turns       map[int]core.TurnSummary
	steps       map[string]core.StepEvent
}

func mergeTrajectoryRecords(records []core.TrajectoryRecord) []*mergedTraj {
	byID := map[string]*mergedTraj{}
	var order []*mergedTraj
	for _, rec := range records {
		if rec.TrajectoryID == "" {
			continue
		}
		m := byID[rec.TrajectoryID]
		if m == nil {
			m = &mergedTraj{
				id:        rec.TrajectoryID,
				turns:     map[int]core.TurnSummary{},
				steps:     map[string]core.StepEvent{},
				seq:       len(order),
				startedAt: parseTrajTime(rec.StartedAt),
			}
			byID[rec.TrajectoryID] = m
			order = append(order, m)
		}
		// Descriptive fields: the latest non-empty value wins.
		if rec.SessionID != "" {
			m.sessionID = rec.SessionID
		}
		if rec.RepoHash != "" {
			m.repoHash = rec.RepoHash
		}
		if rec.Client != "" {
			m.client = rec.Client
		}
		if rec.Model != "" {
			m.model = rec.Model
		}
		if rec.Status != "" {
			m.status = rec.Status
		}
		m.totalTokens += rec.TotalTokens
		if t := parseTrajTime(rec.StartedAt); !t.IsZero() && (m.startedAt.IsZero() || t.Before(m.startedAt)) {
			m.startedAt = t
		}
		if t := parseTrajTime(rec.EndedAt); !t.IsZero() && t.After(m.endedAt) {
			m.endedAt = t
		}
		for _, ts := range rec.Turns {
			m.turns[ts.Turn] = ts
		}
		for _, st := range rec.Steps {
			m.steps[stepKey(st.Turn, st.Index)] = st
		}
		for _, st := range rec.Backfills {
			m.steps[stepKey(st.Turn, st.Index)] = st
		}
	}
	return order
}

func (m *mergedTraj) sortedTurns() []core.TurnSummary {
	turns := make([]core.TurnSummary, 0, len(m.turns))
	for _, t := range m.turns {
		turns = append(turns, t)
	}
	sort.Slice(turns, func(i, j int) bool { return turns[i].Turn < turns[j].Turn })
	return turns
}

func (m *mergedTraj) sortedSteps() []core.StepEvent {
	steps := make([]core.StepEvent, 0, len(m.steps))
	for _, s := range m.steps {
		s.TrajectoryID = m.id
		steps = append(steps, s)
	}
	sort.Slice(steps, func(i, j int) bool {
		if steps[i].Turn != steps[j].Turn {
			return steps[i].Turn < steps[j].Turn
		}
		return steps[i].Index < steps[j].Index
	})
	return steps
}

func stepKey(turn, index int) string { return fmt.Sprintf("%d|%d", turn, index) }

func parseTrajTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// --- projection pump ---------------------------------------------------------

// ProjectTrajectoryFile reads the whole WAL, rebuilds the documents and
// projects them. Reading the whole file (rather than an offset window) is what
// makes the projection idempotent: every call recomputes the complete, final
// state, so a replay never duplicates turns, steps or edges.
func ProjectTrajectoryFile(ctx context.Context, ts TrajectorySink, path string) (int, error) {
	records, err := core.ReadTrajectoryFile(path)
	if err != nil {
		return 0, err
	}
	if len(records) == 0 {
		return 0, nil
	}
	if err := ts.UpsertTrajectory(ctx, records); err != nil {
		return 0, err
	}
	seen := map[string]struct{}{}
	for _, r := range records {
		seen[r.TrajectoryID] = struct{}{}
	}
	return len(seen), nil
}

// RunTrajectoryPump projects the WAL to the sink on an interval until ctx is
// cancelled. A projection failure warns and retries next tick; the WAL keeps
// growing as the source of truth, so nothing is lost.
func RunTrajectoryPump(ctx context.Context, ts TrajectorySink, path string, interval time.Duration, warnf func(string, ...any)) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := ProjectTrajectoryFile(ctx, ts, path); err != nil {
				if warnf != nil {
					warnf("trajectory projection failed: %v", err)
				}
			}
		}
	}
}
