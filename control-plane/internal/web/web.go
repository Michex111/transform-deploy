// Package web serves the built dashboard (web/dist) from the api role, so that the dashboard and the API share one
// origin: cookies, CSRF checks and WebSockets work as in development behind vite's proxy. A path that is not a file is
// the single-page application's own route and gets index.html; paths that belong to the control plane never do.
package web

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

// Reserved are the path prefixes that belong to the control plane: a request under them that no handler took is a
// 404, never the dashboard.
var Reserved = []string{"/api/", "/auth/", "/internal/", "/hooks/", "/webhooks/", "/blob/", "/s3/", "/registry/", "/v1/", "/_transform/", "/protection/"}

// Handler serves dir, a vite build. It returns an error when dir has no index.html.
func Handler(dir string) (http.Handler, error) {
	root := os.DirFS(dir)
	index, err := fs.ReadFile(root, "index.html")
	if err != nil {
		return nil, errors.New("CP_WEB_DIR: " + dir + " has no index.html (build the dashboard with npm run build in web/)")
	}
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := path.Clean("/" + r.URL.Path)
		for _, pre := range Reserved {
			if strings.HasPrefix(p+"/", pre) {
				http.NotFound(w, r)
				return
			}
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		name := strings.TrimPrefix(p, "/")
		if name != "" && name != "index.html" {
			if st, err := fs.Stat(root, name); err == nil && !st.IsDir() {
				// Vite names what it builds under assets/ by content: those never change.
				if strings.HasPrefix(name, "assets/") {
					h.Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					h.Set("Cache-Control", "no-cache")
				}
				files.ServeHTTP(w, r)
				return
			}
			if path.Ext(name) != "" && strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r) // a missing asset is not a page
				return
			}
		}
		// Any other path is a page of the application: index.html, which is never cached so a new build is picked up.
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Type", "text/html; charset=utf-8")
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(index)
	}), nil
}
