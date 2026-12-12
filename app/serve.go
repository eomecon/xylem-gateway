package main

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"github.com/eomecon/xylem/internal/core"
	"github.com/eomecon/xylem/internal/store"
)

// serveApp mounts the generated route table (app/routes_gen.go) and listens.
//
// Routes live in routes/routes.json and are turned into mount(mux) by
// `make gen`; this file only owns the server lifecycle.
func serveApp(addr string) error {
	if err := attachRemoteConfig(); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mount(mux)
	return http.ListenAndServe(addr, mux)
}

// authTokenStore is the durable side of device tokens (implemented by the
// surrealdb sink). Kept as a local interface so the gateway still starts when
// the database is absent.
type authTokenStore interface {
	LoadAuthTokens(ctx context.Context) ([]core.AuthToken, error)
	SaveAuthToken(ctx context.Context, tok core.AuthToken) error
	DeleteAuthToken(ctx context.Context, id string) error
}

// attachRemoteConfig wires the database-backed config store, if one is
// configured and reachable.
//
// Boot order matters: the file config has to be read first, because it holds
// the storage.surrealdb section that tells us where the database is. Only then
// can the database answer "do you have a newer config than this file?".
//
// Failure modes:
//   - not enabled: nothing happens, file-only as before
//   - database unreachable: a warning, then file-only (the gateway starts)
//   - authentication failure: fatal — a wrong credential never fixes itself,
//     and silently running file-only would hide the mistake
func attachRemoteConfig() error {
	reg := core.CurrentRegistry()
	cfg := store.ConfigFromCore(reg.StorageConfig().SurrealDB)
	if !cfg.Enable {
		return nil
	}
	warnf := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "[xylem] "+format+"\n", args...)
	}

	ctx := context.Background()

	sink, err := store.Open(ctx, cfg, warnf)
	if err != nil {
		return err
	}
	if sink == nil {
		return nil // degraded: file ledger and file config only
	}

	// The sink carries the config store methods; a Sink without them means a
	// database-backed config is not supported by this build of the store.
	cs, ok := sink.(core.ConfigStore)
	if !ok {
		warnf("surrealdb sink does not implement config storage, keeping the local file")
		return nil
	}

	// Device tokens live in the same database: a restart must not log every
	// device out, and the console needs a durable list to revoke from.
	if ts, ok := sink.(authTokenStore); ok {
		if err := core.DefaultAuth().AttachPersistence(
			func() ([]core.AuthToken, error) { return ts.LoadAuthTokens(ctx) },
			func(t core.AuthToken) error { return ts.SaveAuthToken(ctx, t) },
			func(id string) error { return ts.DeleteAuthToken(ctx, id) },
		); err != nil {
			warnf("device tokens will not survive a restart: %v", err)
		}
	}

	// The toolkit is content, not config: keep it in the database so a redeploy
	// or a wiped checkout does not lose the skills, and serve bodies on demand.
	if ks, ok := sink.(core.ToolkitStore); ok {
		core.AttachToolkitStore(ks)
	}

	// The stats sink writes request logs to SurrealDB as the primary target;
	// the file ledger (stats.jsonl) is the fallback when the database is
	// unreachable. The sink implements StatsRecorder + StatsReader + StatsQuerier.
	if ss, ok := sink.(core.StatsSink); ok {
		core.AttachStatsSink(ss)
		warnf("stats writing to surrealdb")
	}

	// The cooldown sink writes model cooldown state to SurrealDB (cooldown +
	// health in one transaction); the in-memory map and cooldown.json remain the
	// fallback. After attaching, adopt the database's active set so a restart
	// resumes the cooldowns that live there instead of an empty map.
	if cs2, ok := sink.(core.CooldownSink); ok {
		core.AttachCooldownSink(cs2)
		reg.LoadCooldownsFromSurreal()
		warnf("cooldown writing to surrealdb")
	}

	adopted, err := reg.AttachRemoteConfig(ctx, cs)
	if err != nil {
		warnf("remote config unavailable, continuing with the local file: %v", err)
		return nil
	}
	if adopted {
		warnf("config loaded from surrealdb")
	} else {
		warnf("config seeded into surrealdb from %s", core.DefaultRegistryPath())
	}
	return nil
}
