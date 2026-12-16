package server

import (
	"net/http"
	"path"
	"strings"

	"github.com/hitokoma-dev/hitokoma/internal/ui"
)

// contentTypes are set by hand: a machine's own table can map .js to text/plain, and a
// browser won't run a module served as that.
var contentTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".svg":   "image/svg+xml",
	".woff2": "font/woff2",
	".txt":   "text/plain; charset=utf-8",
}

// staticURL is the address of one of the hub's own files. It carries a name for the
// files' content, so the address changes when they do.
func (s *server) staticURL(name string) string {
	return "/static/" + s.build + "/" + name
}

// static serves the hub's stylesheet, scripts, fonts and logo from /static/<build>/. Under
// the current build's name they're cached for good; under any other, not at all.
func (s *server) static() http.Handler {
	files := http.FileServerFS(ui.Static())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/static/")
		build, name, ok := strings.Cut(rest, "/")
		ct, known := contentTypes[path.Ext(name)]
		if !ok || !known {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", ct)
		h.Set("X-Content-Type-Options", "nosniff")
		if build == s.build {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-store")
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/" + name
		files.ServeHTTP(w, r2)
	})
}
