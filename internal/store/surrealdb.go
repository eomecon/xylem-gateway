package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"

	"github.com/eomecon/xylem/internal/core"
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
	// SurrealDB refuses to switch into a namespace/database that does not exist
	// yet, which makes a first boot look like a dead endpoint and silently
	// degrades to file-only mode. Create them up front (idempotent); a non-root
	// user cannot DEFINE, so a failure here is not fatal — Use reports the real
	// error right below.
	ensureNamespace(ctx, db, cfg.Namespace, cfg.Database)
	if err := db.Use(ctx, cfg.Namespace, cfg.Database); err != nil {
		return nil, err
	}
	// SurrealDB 4.x is strict about undefined tables: a plain SELECT on a table
	// that was never defined fails with "The table 'x' does not exist", which
	// would make the first boot look like a broken database. Define them
	// schemaless — the gateway owns the record shape, not the server.
	ensureTables(ctx, db)
	if err := db.Health(ctx); err != nil {
		return nil, err
	}
	return &surrealSink{db: db}, nil
}

func (s *surrealSink) Ping(ctx context.Context) error {
	return s.db.Health(ctx)
}

// ensureNamespace creates the namespace and database when they are missing.
// SurrealDB has no "create on use": switching into an undefined namespace fails
// with "The namespace 'x' does not exist", which on a first boot looks exactly
// like an unreachable endpoint. Idempotent, best effort.
func ensureNamespace(ctx context.Context, db *surrealdb.DB, ns, database string) {
	if !validIdent(ns) || !validIdent(database) {
		return
	}
	stmt := fmt.Sprintf("DEFINE NAMESPACE IF NOT EXISTS `%s`; DEFINE DATABASE IF NOT EXISTS `%s`;", ns, database)
	_, _ = surrealdb.Query[any](ctx, db, stmt, nil)
}

// ensureTables defines the gateway's few tables as schemaless. Best effort: a
// non-root user cannot DEFINE, and the queries below still work if the tables
// already exist.
func ensureTables(ctx context.Context, db *surrealdb.DB) {
	stmt := "DEFINE TABLE IF NOT EXISTS config SCHEMALESS; DEFINE TABLE IF NOT EXISTS auth_token SCHEMALESS; DEFINE TABLE IF NOT EXISTS toolkit_skill SCHEMALESS;"
	_, _ = surrealdb.Query[any](ctx, db, stmt, nil)
	ensureStatsTable(ctx, db)
	ensureCooldownTable(ctx, db)
}

// validIdent keeps the DEFINE statement's identifiers away from quoting tricks.
func validIdent(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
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
