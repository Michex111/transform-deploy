//go:build webdist

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Assets is the built dashboard (../web/dist, copied here by `make build-web`).
func Assets() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the directory is embedded above; this cannot happen
	}
	return sub
}

// Built reports whether the real bundle is embedded.
const Built = true
