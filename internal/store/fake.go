package store

import (
	"context"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// Fake is a Sink test double. The degradation path is the whole point of the
// design, and it cannot be exercised against a live database in CI, so the fake
// is a required part of the package rather than a test-only nicety.
type Fake struct {
	// PingErr, when set, is returned by Ping.
	PingErr error
	// UpsertErr, when set, is returned by UpsertBatch.
	UpsertErr error

	// Batches records every batch passed to UpsertBatch.
	Batches [][]core.RequestLog
	// PingCalls and CloseCalls count the calls, so a test can assert the pump
	// actually probed or flushed.
	PingCalls  int
	CloseCalls int
}

func (f *Fake) Ping(ctx context.Context) error {
	f.PingCalls++
	return f.PingErr
}

func (f *Fake) UpsertBatch(ctx context.Context, logs []core.RequestLog) error {
	if f.UpsertErr != nil {
		return f.UpsertErr
	}
	batch := make([]core.RequestLog, len(logs))
	copy(batch, logs)
	f.Batches = append(f.Batches, batch)
	return nil
}

func (f *Fake) Close(ctx context.Context) error {
	f.CloseCalls++
	return nil
}
