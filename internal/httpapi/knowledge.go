package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/eomecon/xylem/internal/core"
)

// knowledgeQueryBody is POST /api/knowledge/query's request body.
//
// It accepts the design's field names (repo_hash / error_pattern / tool_name /
// limit) and the short form `query`, which the issue and the CLI use for "just
// search this error text". `error_pattern` wins when both are present.
type knowledgeQueryBody struct {
	Query        string `json:"query"`
	RepoHash     string `json:"repo_hash"`
	ErrorPattern string `json:"error_pattern"`
	ToolName     string `json:"tool_name"`
	Limit        int    `json:"limit"`
}

// KnowledgeQuery POST /api/knowledge/query
//
// Answers "this error happened, how was it fixed before" from the trajectory
// ledger, so a CLI or an IDE plugin can ask the same question the gateway asks
// itself before forwarding a request. The response is always
// {"matches": [...]} — an empty array when nothing matches, never a null.
func KnowledgeQuery(w http.ResponseWriter, r *http.Request) {
	if !core.Authorize(r) {
		writeJSON(w, http.StatusUnauthorized, core.Unauthorized())
		return
	}
	var body knowledgeQueryBody
	if err := core.DecodeBody(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, core.BadRequest(err))
		return
	}
	pattern := strings.TrimSpace(body.ErrorPattern)
	if pattern == "" {
		pattern = strings.TrimSpace(body.Query)
	}
	if pattern == "" {
		writeJSON(w, http.StatusBadRequest, core.BadRequest(errors.New("query or error_pattern is required")))
		return
	}
	matches, err := core.QueryKnowledge(r.Context(), core.KnowledgeQuery{
		RepoHash:     strings.TrimSpace(body.RepoHash),
		ErrorPattern: pattern,
		ToolName:     strings.TrimSpace(body.ToolName),
		Limit:        body.Limit,
	})
	if err != nil {
		writeJSON(w, core.ErrStatus(err), core.ErrorResponse(err))
		return
	}
	if matches == nil {
		matches = []core.KnowledgeMatch{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"matches": matches})
}
