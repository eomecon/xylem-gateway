package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/surrealdb/surrealdb.go/v2/pkg/models"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// recordID derives the SurrealDB record id from the ledger content. It is a
// content hash, not a sequence: the same ledger line always hashes to the same
// id, so re-pushing after a watermark rollback is idempotent. An incrementing
// id would instead demand strict ordering, which a batching, concurrent pump
// cannot promise.
//
// The hash input covers the fields that make two requests distinct at the same
// wall-clock second; it deliberately excludes volatile additions so the id
// stays stable when new columns are added later.
func recordID(l core.RequestLog) models.RecordID {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%s|%d",
		l.Time, l.Source, l.Client, l.Requested, l.Provider, l.Model, l.LatencyMs)))
	return models.NewRecordID("stats", hex.EncodeToString(sum[:16]))
}
