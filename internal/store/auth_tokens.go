package store

import (
	"context"
	"fmt"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// authTokenRecord is the row behind `auth_token`. Only the hash is stored; the
// raw token never touches disk, so a database dump cannot be replayed.
type authTokenRecord struct {
	ID        string    `json:"id"`
	Hash      string    `json:"hash"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  time.Time `json:"last_used"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SaveAuthToken implements the durable copy of an issued device token.
func (s *surrealSink) SaveAuthToken(ctx context.Context, tok core.AuthToken) error {
	res, err := surrealdb.Query[any](ctx, s.db,
		"UPSERT type::record('auth_token', $id) SET hash = $hash, label = $label, created_at = $created_at, last_used = $last_used, expires_at = $expires_at",
		map[string]any{
			"id":         tok.ID,
			"hash":       tok.Hash,
			"label":      tok.Label,
			"created_at": tok.CreatedAt,
			"last_used":  tok.LastUsed,
			"expires_at": tok.ExpiresAt,
		})
	if err != nil {
		return err
	}
	return firstQueryError(res, "upsert auth token")
}

// LoadAuthTokens returns every stored token so a restart keeps devices logged in.
func (s *surrealSink) LoadAuthTokens(ctx context.Context) ([]core.AuthToken, error) {
	res, err := surrealdb.Query[[]authTokenRecord](ctx, s.db,
		"SELECT * FROM auth_token", map[string]any{})
	if err != nil {
		return nil, err
	}
	if res == nil || len(*res) == 0 {
		return nil, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return nil, fmt.Errorf("select auth tokens: %w", first.Error)
	}
	out := make([]core.AuthToken, 0, len(first.Result))
	for _, row := range first.Result {
		out = append(out, core.AuthToken{
			ID:        row.ID,
			Hash:      row.Hash,
			Label:     row.Label,
			CreatedAt: row.CreatedAt,
			LastUsed:  row.LastUsed,
			ExpiresAt: row.ExpiresAt,
		})
	}
	return out, nil
}

// DeleteAuthToken removes a revoked token.
func (s *surrealSink) DeleteAuthToken(ctx context.Context, id string) error {
	res, err := surrealdb.Query[any](ctx, s.db,
		"DELETE type::record('auth_token', $id)", map[string]any{"id": id})
	if err != nil {
		return err
	}
	return firstQueryError(res, "delete auth token")
}

// firstQueryError folds the per-statement status of a Query result into an error.
func firstQueryError(res *[]surrealdb.QueryResult[any], what string) error {
	if res == nil || len(*res) == 0 {
		return nil
	}
	if first := (*res)[0]; first.Error != nil {
		return fmt.Errorf("%s: %w", what, first.Error)
	}
	return nil
}
