package main

import "net/http"

// serveApp mounts the generated route table (app/routes_gen.go) and listens.
//
// Routes live in routes/routes.json and are turned into mount(mux) by
// `make gen`; this file only owns the server lifecycle.
func serveApp(addr string) error {
	mux := http.NewServeMux()
	mount(mux)
	return http.ListenAndServe(addr, mux)
}
