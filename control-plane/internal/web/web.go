// Package web serves the dashboard: a single-page app built from the top-level web/ folder (../../../web from here) and embedded in the
// binary. Only the app's own pages are served here. Everything else under "/" stays a 404, so
// adding the dashboard does not make unknown addresses answer 200.
//
// Building the real bundle needs Node (see `make web`), so the default build embeds a stub page
// that says how; `go build -tags webdist` embeds the bundle from ../web/dist.
package web

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// Routes are the first path segments the app handles in the browser. A request for one of them
// that is not a file gets the app's index page and the app's router takes over. "/" itself is
// the home page.
var Routes = []string{"orgs", "hosts"}

// Handler serves the dashboard from assets (an fs whose root holds index.html). Register it for
// "/": the more specific API, auth and health routes win over it.
func Handler(assets fs.FS) http.Handler {
	files := http.FileServerFS(assets)
	exists := func(clean string) bool {
		_, err := fs.Stat(assets, strings.TrimPrefix(clean, "/"))
		return err == nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean("/" + r.URL.Path)
		var serve func()
		switch {
		case clean == "/" || isAppRoute(clean):
			serve = func() { serveIndex(w, r, assets) }
		case strings.HasPrefix(clean, "/assets/") && exists(clean):
			serve = func() {
				// File names carry a content hash, so they can be cached forever.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				files.ServeHTTP(w, r)
			}
		case (clean == "/favicon.ico" || clean == "/robots.txt") && exists(clean):
			serve = func() { files.ServeHTTP(w, r) }
		default:
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		setHeaders(w)
		serve()
	})
}

func isAppRoute(clean string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(clean, "/"), "/")
	for _, r := range Routes {
		if first == r {
			return true
		}
	}
	return false
}

func serveIndex(w http.ResponseWriter, r *http.Request, assets fs.FS) {
	b, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The page names hashed assets, so it must never be served stale.
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
}

// setHeaders: the app loads only its own scripts and styles, talks only to its own origin, and
// cannot be framed (it holds a signed-in session).
func setHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy",
		"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; "+
			"frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
}
