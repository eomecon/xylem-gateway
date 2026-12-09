package main

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"github.com/eomecon/xylem-gateway/internal/core"
	"github.com/eomecon/xylem-gateway/internal/store"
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
