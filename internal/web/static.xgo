package web

import (
	"io/fs"
	"net/http"
)

// handler holds the console static assets embedded in the binary (internal/web/public).
// Served under /ui/, with no dependency on the working directory.
var handler = newHandler()

func newHandler() http.Handler {
	sub, err := fs.Sub(publicFS, "public")
	if err != nil {
		panic("web: embed public failed: " + err.Error())
	}
	return http.StripPrefix("/ui/", http.FileServer(http.FS(sub)))
}

// ServeUI handles static asset requests under /ui/.
func ServeUI(w http.ResponseWriter, r *http.Request) {
	handler.ServeHTTP(w, r)
}
