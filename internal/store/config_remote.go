package store

import (
	"context"
	"fmt"
	"time"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"
)

// configRecord is the row behind `config:gateway`. The whole config file is
// stored as one JSON string rather than exploded into columns: the config
// schema changes often, and a single string keeps old rows readable by newer
// code without a migration per field.
type configRecord struct {
	Data      string    `json:"data"`
	UpdatedAt time.Time `json:"updated_at"`
}

// configRecordID is fixed: there is exactly one gateway config per database,
// so no key derivation is needed (unlike the ledger rows, which are content
// hashed).
const configRecordID = "gateway"

// LoadConfig implements core.ConfigStore.
func (s *surrealSink) LoadConfig(ctx context.Context) ([]byte, bool, error) {
	res, err := surrealdb.Query[[]configRecord](ctx, s.db,
		"SELECT data, updated_at FROM type::record('config', $id)",
		map[string]any{"id": configRecordID})
	if err != nil {
		return nil, false, err
	}
	if res == nil || len(*res) == 0 {
		return nil, false, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return nil, false, fmt.Errorf("select config: %w", first.Error)
	}
	if len(first.Result) == 0 {
		// Nothing stored yet — first boot, not an error.
		return nil, false, nil
	}
	return []byte(first.Result[0].Data), true, nil
}

// SaveConfig implements core.ConfigStore.
func (s *surrealSink) SaveConfig(ctx context.Context, raw []byte) error {
	res, err := surrealdb.Query[any](ctx, s.db,
		"UPSERT type::record('config', $id) SET data = $data, updated_at = time::now()",
		map[string]any{"id": configRecordID, "data": string(raw)})
	if err != nil {
		return err
	}
	if res == nil || len(*res) == 0 {
		return nil
	}
	if first := (*res)[0]; first.Error != nil {
		return fmt.Errorf("upsert config: %w", first.Error)
	}
	return nil
}
