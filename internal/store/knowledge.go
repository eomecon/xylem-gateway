package store

import (
	"context"
	"sort"
	"strings"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"

	"github.com/eomecon/xylem/internal/core"
)

// Knowledge query, database side: the SurrealQL behind core.QueryKnowledge.
//
// docs/design/knowledge-query.md writes the query as
//
//	SELECT command, stderr_summary, ->solved_by->trajectory AS fix, confidence
//	FROM step_event WHERE outcome = 'failed' AND (repo_hash = $repo_hash OR repo_hash = '') ...
//
// Two details differ from that sketch, because the shipped schema (see
// internal/store/trajectory.go) puts them elsewhere:
//   - repo_hash lives on `trajectory`, not on `step_event`, so the filter is the
//     record-link path `trajectory.repo_hash`;
//   - solved_by carries confidence/resolved_at, so they are read off the edge
//     (->solved_by.confidence) rather than from step_event.
//
// Everything else — failed steps only, CONTAINS on stderr_summary, optional
// tool_name, the cross-repo allowance — follows the design.

// knowledgeEdge is one solved_by edge as SurrealDB returns it (the traversal
// projects the edge's own fields: selecting ->solved_by alone would only return
// its record id, which is why the projection is spelled out).: the fixing
// trajectory (out), plus the confidence and timestamp that live on the edge.
type knowledgeEdge struct {
	Fix        string    `json:"fix"`
	Verified   bool      `json:"verified"`
	Confidence float64   `json:"confidence"`
	ResolvedAt time.Time `json:"resolved_at"`
}

// knowledgeRow is one failed step plus the solved_by edges pointing at its
// fixes.
type knowledgeRow struct {
	StepID        string          `json:"step_id"`
	Command       *string         `json:"command"`
	StderrSummary *string         `json:"stderr_summary"`
	ArgsHash      string          `json:"args_hash"`
	Turn          int             `json:"turn"`
	FailedTraj    string          `json:"failed_traj"`
	RepoHash      *string         `json:"repo_hash"`
	Edges         []knowledgeEdge `json:"edges"`
}

// knowledgeSQL is the read side of the design's query, with the two path
// corrections above. An empty $pattern matches everything (the design's
// `CONTAINS ”`), which is what the HTTP API does when a caller passes only a
// repo.
const knowledgeSQL = `
SELECT type::string(id) AS step_id,
       command, stderr_summary, args_hash, turn,
       type::string(trajectory) AS failed_traj,
       trajectory.repo_hash AS repo_hash,
       ->solved_by.{fix: type::string(out), verified, confidence, resolved_at} AS edges
FROM step_event
WHERE outcome = 'failed'
  AND ($needle = '' OR string::lowercase(stderr_summary ?? '') CONTAINS $needle)
  AND ($tool = '' OR tool_name = $tool)
  AND ($repo = ''
       OR trajectory.repo_hash = $repo
       OR ($cross = true AND trajectory.repo_hash = ''))
LIMIT $limit`

// QueryKnowledge implements core.KnowledgeSource on the SurrealDB projection.
func (s *surrealSink) QueryKnowledge(ctx context.Context, q core.KnowledgeQuery) ([]core.KnowledgeMatch, error) {
	cfg := core.CurrentKnowledgeConfig()
	limit := q.Limit
	if limit <= 0 {
		limit = 5
	}
	sqlLimit := limit * 4
	if sqlLimit < 20 {
		sqlLimit = 20
	}
	repo := strings.TrimSpace(q.RepoHash)
	pattern := strings.TrimSpace(q.ErrorPattern)
	params := map[string]any{
		// The SQL can only do a coarse CONTAINS: it cannot fold line numbers the
		// way extractErrorPattern does. So it filters on the needle and the
		// precise comparison happens in Go, which is why the row limit is
		// deliberately generous.
		"needle": core.KnowledgeNeedle(pattern),
		"tool":   strings.TrimSpace(q.ToolName),
		"repo":   repo,
		"cross":  cfg.CrossRepoAllowed(),
		"limit":  sqlLimit,
	}
	res, err := surrealdb.Query[[]knowledgeRow](ctx, s.db, knowledgeSQL, params)
	if err != nil {
		return nil, err
	}
	if res == nil || len(*res) == 0 || (*res)[0].Error != nil {
		return nil, nil
	}
	rows := (*res)[0].Result
	if len(rows) == 0 {
		return []core.KnowledgeMatch{}, nil
	}

	// The fixing trajectories are fetched in one batch: one query per match
	// would turn a handful of rows into a round-trip storm.
	fixIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		for _, e := range r.Edges {
			fixIDs = append(fixIDs, e.Fix)
		}
	}
	fixes, err := fetchTrajectoryDocs(ctx, s.db, fixIDs)
	if err != nil {
		return nil, err
	}
	// Final, normalized comparison: the SQL needle is intentionally loose.
	refined := rows[:0]
	for _, r := range rows {
		if core.KnowledgePatternMatches(pattern, derefString(r.StderrSummary)) {
			refined = append(refined, r)
		}
	}
	matches := knowledgeMatches(refined, fixes)
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, nil
}

// knowledgeMatches turns the joined rows into the design's match shape. It is
// pure (no database) so the mapping rules — pair each fix with its own edge
// confidence, drop failures nobody fixed, sort by confidence then recency — are
// testable without a live server.
func knowledgeMatches(rows []knowledgeRow, fixes map[string]core.TrajectoryRecord) []core.KnowledgeMatch {
	out := make([]core.KnowledgeMatch, 0, len(rows))
	for _, r := range rows {
		fixID := ""
		confidence := 0.0
		resolvedAt := time.Time{}
		for _, e := range r.Edges {
			if _, ok := fixes[e.Fix]; !ok {
				continue
			}
			fixID = e.Fix
			confidence = e.Confidence
			resolvedAt = e.ResolvedAt
			break
		}
		if fixID == "" {
			// A failed step with no solved_by edge is not history worth
			// injecting: nobody has fixed it yet.
			continue
		}
		if confidence <= 0 {
			// Older edges can carry the schema DEFAULT 0.0; a solved_by edge is
			// the design's strong rule, so treat it as fully confident.
			confidence = 1
		}
		if resolvedAt.IsZero() {
			resolvedAt = time.Now()
		}
		fix := fixes[fixID]
		out = append(out, core.KnowledgeMatch{
			Command:       derefString(r.Command),
			StderrSummary: derefString(r.StderrSummary),
			FixTrajectory: &fix,
			Confidence:    confidence,
			ResolvedAt:    resolvedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Confidence != out[j].Confidence {
			return out[i].Confidence > out[j].Confidence
		}
		return out[i].ResolvedAt.After(out[j].ResolvedAt)
	})
	return out
}

// fetchTrajectoryDocs loads the fixing trajectories by record id string.
func fetchTrajectoryDocs(ctx context.Context, db *surrealdb.DB, ids []string) (map[string]core.TrajectoryRecord, error) {
	out := map[string]core.TrajectoryRecord{}
	if len(ids) == 0 {
		return out, nil
	}
	type doc struct {
		ID        string             `json:"id"`
		SessionID string             `json:"session_id"`
		RepoHash  string             `json:"repo_hash"`
		Client    string             `json:"client"`
		Model     string             `json:"model"`
		Status    string             `json:"status"`
		Turns     []core.TurnSummary `json:"turns"`
		StartedAt string             `json:"started_at"`
	}
	docs, err := fetchByStringIDs[[]doc](ctx, db,
		"SELECT type::string(id) AS id, session_id, repo_hash, client, model, status, turns, type::string(started_at) AS started_at FROM trajectory WHERE type::string(id) IN $ids",
		ids)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		out[d.ID] = core.TrajectoryRecord{
			TrajectoryID: recordIDPart(d.ID),
			SessionID:    d.SessionID,
			RepoHash:     d.RepoHash,
			Client:       d.Client,
			Model:        d.Model,
			Status:       d.Status,
			Turns:        d.Turns,
			StartedAt:    d.StartedAt,
		}
	}
	return out, nil
}

// recordIDPart strips the "trajectory:" table prefix from a record id.
func recordIDPart(id string) string {
	if i := strings.IndexByte(id, ':'); i >= 0 {
		return id[i+1:]
	}
	return id
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
