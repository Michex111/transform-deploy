//go:build !webdist

package web

import (
	"io/fs"
	"testing/fstest"
)

const stubPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Transform</title></head>
<body><div id="root"><main style="font-family:system-ui;max-width:40rem;margin:3rem auto">
<h1>The dashboard is not built into this binary</h1>
<p>Run <code>make build-web</code> in control-plane/ (it needs Node 22), or use the API and the <code>transform</code> command.</p>
</main></div></body></html>
`

// Assets is a placeholder page: building the real bundle needs Node, which a plain `go build`
// should not require.
func Assets() fs.FS {
	return fstest.MapFS{"index.html": {Data: []byte(stubPage)}}
}

// Built reports whether the real bundle is embedded.
const Built = false
