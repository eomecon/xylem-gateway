package store

import (
	"context"
	"time"
)

// HistoryQuery is the structured form of a history request. It exists instead
// of a raw-SQL passthrough so the HTTP layer binds parameters rather than
// splicing strings: a raw query endpoint that accepts arbitrary SurrealQL can
// run DELETE and DEFINE, which is a remote-write surface the moment the gateway
// is reachable from anywhere but loopback.
type HistoryQuery struct {
	From    *time.Time
	To      *time.Time
	Model   string
	Status  string
	GroupBy string // "" | "model" | "provider" | "status"
	Limit   int
}

// HistoryRow is one result row: a raw record, or one aggregate row when the
// query groups (in which case Key/Count/AvgLatency are set and fields are not).
type HistoryRow struct {
	Key        string  `json:"key,omitempty"`
	Count      int64   `json:"count,omitempty"`
	AvgLatency float64 `json:"avg_latency_ms,omitempty"`
	Model      string  `json:"model,omitempty"`
	Provider   string  `json:"provider,omitempty"`
	Status     string  `json:"status,omitempty"`
}

// Query is implemented in the history PR; the interface lives here so the HTTP
// layer can be written against it without importing the SDK.
var _ = context.Background
