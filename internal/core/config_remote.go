package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// ConfigStore is the remote home of the gateway config (SurrealDB).
//
// The file on disk stays as a mirror, never the other way around: if the
// database is down the gateway still has a config to read, so a database
// outage can never take the gateway with it.
type ConfigStore interface {
	// LoadConfig returns the stored config. found=false means "nothing stored
	// yet" (first boot), which is not an error.
	LoadConfig(ctx context.Context) (raw []byte, found bool, err error)
	// SaveConfig stores the config, overwriting the previous version.
	SaveConfig(ctx context.Context, raw []byte) error
}

// remoteConfigTimeout bounds every remote config call so a wedged database
// cannot stall a save request or startup.
const remoteConfigTimeout = 5 * time.Second

// AttachRemoteConfig installs cs as the source of truth for config.
//
// It returns adopted=true when a config already existed remotely (that one
// wins, and is mirrored to the file), or adopted=false when this call pushed
// the local file up as the first version. On any failure the registry keeps
// running file-only and remote stays nil — the gateway must never refuse to
// start because the database is unreachable.
func (r *ModelRegistry) AttachRemoteConfig(ctx context.Context, cs ConfigStore) (adopted bool, err error) {
	raw, found, err := cs.LoadConfig(ctx)
	if err != nil {
		return false, fmt.Errorf("load remote config: %w", err)
	}
	if found {
		var cf configFile
		if uerr := json.Unmarshal(raw, &cf); uerr != nil {
			// A corrupt remote row must not brick startup: keep the local file
			// and leave remote detached so the next save rewrites it.
			return false, fmt.Errorf("remote config unreadable, keeping local file: %w", uerr)
		}
		// Mirror to the file so every file-based reader (refresh, backups,
		// the CLI's own reads) sees the same config the database has.
		if werr := writeConfigAtomic(r.configPath, raw); werr != nil {
			return false, fmt.Errorf("mirror remote config to file: %w", werr)
		}
		r.refresh()
		r.mu.Lock()
		r.remote = cs
		r.mu.Unlock()
		return true, nil
	}

	// First boot: the local file becomes version one of the remote config.
	data, rerr := os.ReadFile(r.configPath)
	if rerr != nil {
		if !errors.Is(rerr, os.ErrNotExist) {
			return false, fmt.Errorf("read local config: %w", rerr)
		}
		data = []byte("{}\n")
	}
	if serr := cs.SaveConfig(ctx, data); serr != nil {
		return false, fmt.Errorf("seed remote config: %w", serr)
	}
	r.mu.Lock()
	r.remote = cs
	r.mu.Unlock()
	return false, nil
}

// remoteConfig returns the installed remote store, or nil when running
// file-only (feature off, or the database was unreachable at startup).
func (r *ModelRegistry) remoteConfig() ConfigStore {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.remote
}

// pushRemote mirrors a just-written config to the database.
//
// A failure here is a warning, not an error: the file write already
// succeeded, so the gateway is running the config the operator asked for.
// Losing the database must never lose the save.
func (r *ModelRegistry) pushRemote(data []byte) {
	cs := r.remoteConfig()
	if cs == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), remoteConfigTimeout)
	defer cancel()
	if err := cs.SaveConfig(ctx, data); err != nil {
		fmt.Fprintf(os.Stderr, "[xylem] config saved to file but not to surrealdb: %v\n", err)
	}
}
