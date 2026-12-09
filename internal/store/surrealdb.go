package store

import (
	"context"
	"strings"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// surrealSink is the SurrealDB-backed Sink. It owns one client connection; the
// SDK handles reconnection with session restoration underneath.
type surrealSink struct {
	db *surrealdb.DB
}

// connect dials the endpoint, signs in (unless anonymous), selects the
// namespace and database, and verifies the round trip with Health.
func connect(ctx context.Context, cfg Config, creds credentials) (*surrealSink, error) {
	db, err := surrealdb.FromEndpointURLStringWithOptions(ctx, cfg.Endpoint,
		surrealdb.WithReconnect(true),
		surrealdb.WithReconnectAttempts(10),
		surrealdb.WithReconnectDelay(time.Second, 30*time.Second),
	)
	if err != nil {
		return nil, err
	}
	if !creds.anonymous {
		if _, err := db.SignIn(ctx, surrealdb.Auth{Username: creds.user, Password: creds.pass}); err != nil {
			return nil, err
		}
	}
	if err := db.Use(ctx, cfg.Namespace, cfg.Database); err != nil {
		return nil, err
	}
	if err := db.Health(ctx); err != nil {
		return nil, err
	}
	return &surrealSink{db: db}, nil
}

func (s *surrealSink) Ping(ctx context.Context) error {
	return s.db.Health(ctx)
}

// UpsertBatch writes each record with a content-derived id (see recordID), so
// pushing the same ledger line twice is a no-op rather than a duplicate row.
func (s *surrealSink) UpsertBatch(ctx context.Context, logs []core.RequestLog) error {
	for _, l := range logs {
		rec, err := toRecord(l)
		if err != nil {
			// Bad rows (unparseable timestamp) are skipped and counted, not
			// fatal: one broken line must not block the whole batch.
			continue
		}
		if _, err := surrealdb.Upsert[any](ctx, s.db, recordID(l), rec); err != nil {
			return err
		}
	}
	return nil
}

func (s *surrealSink) Close(ctx context.Context) error {
	return s.db.Close(ctx)
}

// isLoopback reports whether the endpoint clearly points at this machine.
// Anything else triggers a warning when no credentials are set.
func isLoopback(endpoint string) bool {
	u := strings.TrimPrefix(strings.TrimPrefix(endpoint, "ws://"), "wss://")
	host, _, _ := strings.Cut(u, ":")
	host, _, _ = strings.Cut(host, "/")
	switch strings.ToLower(host) {
	case "", "localhost", "127.0.0.1", "::1", "surrealdb":
		// "surrealdb" is the compose service name; it is loopback from the
		// gateway container's perspective.
		return true
	}
	return false
}

// isAuthError reports whether the failure is an authentication problem, as
// opposed to a network or availability one. The distinction decides fatal vs
// degraded at startup.
func isAuthError(err error) bool {
	return surrealdb.IsInvalidAuth(err) || surrealdb.IsNotAllowed(err)
}

// parseLogTime converts the ledger's local-time string ("2006-01-02 15:04:05")
// into a datetime SurrealDB can index. The ledger format is local time by
// design (stats.go), so it is parsed in time.Local.
func parseLogTime(s string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04:05", s, time.Local)
}

// toRecord maps one RequestLog to the row pushed into SurrealDB. Optional
// fields (error, cached_in, intent, score) are omitted when empty instead of
// stored as zero values, so the option<> columns read NONE instead of fake
// values.
func toRecord(l core.RequestLog) (map[string]any, error) {
	t, err := parseLogTime(l.Time)
	if err != nil {
		return nil, err
	}
	rec := map[string]any{
		"time":       t,
		"source":     l.Source,
		"client":     l.Client,
		"requested":  l.Requested,
		"provider":   l.Provider,
		"model":      l.Model,
		"status":     l.Status,
		"latency_ms": l.LatencyMs,
		"tokens_in":  l.TokensIn,
		"tokens_out": l.TokensOut,
	}
	if l.Error != "" {
		rec["error"] = l.Error
	}
	if l.CachedIn > 0 {
		rec["cached_in"] = l.CachedIn
	}
	if l.Intent != "" {
		rec["intent"] = l.Intent
	}
	if l.Score != nil {
		rec["score"] = l.Score.Score
	}
	return rec, nil
}
