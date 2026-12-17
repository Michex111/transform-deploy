package edge

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
)

// ErrNoObject: the site has no such file.
var ErrNoObject = errors.New("no such object")

// SiteObject is one file of a static site.
type SiteObject interface {
	io.ReadSeekCloser
	Info() SiteInfo
}

// SiteInfo is what the store knows about a file.
type SiteInfo struct {
	ContentType  string
	CacheControl string
	ETag         string
	ModTime      time.Time
	Size         int64
}

// SiteStore opens the files static sites are made of. Keys are built by this package only, from a
// service environment's own prefix and a cleaned request path.
type SiteStore interface {
	Open(ctx context.Context, key string) (SiteObject, error)
}

// manifestName is the file the agent keeps beside a site to know what changed; it is not content.
const manifestName = ".transform-manifest.json"

// SiteCandidates are the files that can answer a request path, in order, or nil when the path is
// not one a site can contain: "/a/b" is a/b or a/b/index.html, "/a/b/" and "/" are an index.
func SiteCandidates(urlPath string) []string {
	if urlPath == "" || urlPath[0] != '/' || strings.ContainsAny(urlPath, "\x00\\") || len(urlPath) > 1024 {
		return nil
	}
	for _, seg := range strings.Split(urlPath, "/") {
		if seg == ".." || seg == "." {
			return nil
		}
	}
	trailing := strings.HasSuffix(urlPath, "/")
	clean := strings.TrimPrefix(path.Clean(urlPath), "/")
	if clean == "" || clean == "." {
		return []string{"index.html"}
	}
	if clean == manifestName {
		return nil
	}
	if trailing {
		return []string{clean + "/index.html"}
	}
	return []string{clean, clean + "/index.html"}
}

func (h *Handler) serveSite(w http.ResponseWriter, r *http.Request, rt *Route) {
	if h.Sites == nil {
		http.Error(w, "this site cannot be served right now", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cands := SiteCandidates(r.URL.Path)
	if cands == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	for _, c := range cands {
		obj, err := h.Sites.Open(r.Context(), rt.SitePrefix+"/"+c)
		if err == nil {
			h.sendObject(w, r, obj, c, http.StatusOK)
			return
		}
		if !errors.Is(err, ErrNoObject) {
			h.Log.ErrorContext(r.Context(), "edge: open site file", "service_env_id", rt.ServiceEnvID.String(), "err", err)
			http.Error(w, "this site cannot be served right now", http.StatusBadGateway)
			return
		}
	}
	// A site may bring its own page for missing files.
	if obj, err := h.Sites.Open(r.Context(), rt.SitePrefix+"/404.html"); err == nil {
		h.sendObject(w, r, obj, "404.html", http.StatusNotFound)
		return
	}
	http.Error(w, "not found", http.StatusNotFound)
}

func (h *Handler) sendObject(w http.ResponseWriter, r *http.Request, obj SiteObject, name string, status int) {
	defer func() { _ = obj.Close() }()
	info := obj.Info()
	ct := info.ContentType
	if ct == "" || ct == "application/octet-stream" {
		if byExt := mime.TypeByExtension(path.Ext(name)); byExt != "" {
			ct = byExt
		}
	}
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if info.CacheControl != "" {
		w.Header().Set("Cache-Control", info.CacheControl)
	}
	if info.ETag != "" {
		w.Header().Set("ETag", `"`+strings.Trim(info.ETag, `"`)+`"`)
	}
	// A site's files are its own: nothing in them is trusted to say what the browser should do with them.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if status != http.StatusOK {
		// An error page is a body with a status of its own, not a range or a revalidation.
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, obj)
		}
		return
	}
	http.ServeContent(w, r, "", info.ModTime, obj)
}
