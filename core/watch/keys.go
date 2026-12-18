package watch

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strconv"

	"transform-deploy/core/spec"
)

// ContentKey identifies everything that determines what a build produces: the
// build section of the spec (canonical, defaults applied) and the path, mode
// and blob id of every input file. Two commits with the same key build the
// same thing, whatever happened in between: reverts, rebases and force pushes
// need no special handling because the key only looks at content.
//
// The format is part of the cache; changing it invalidates every cached build.
func ContentKey(svc *spec.Service, files []Selected) string {
	sorted := make([]Selected, len(files))
	copy(sorted, files)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

	h := sha256.New()
	h.Write([]byte("transform-content-v1\n"))
	buildSpec := svc.BuildSpecJSON()
	h.Write([]byte(strconv.Itoa(len(buildSpec))))
	h.Write([]byte{':'})
	h.Write(buildSpec)
	h.Write([]byte{'\n'})
	for _, f := range sorted {
		// Paths cannot contain NUL, and mode and oid are hex digits, so NUL framing is unambiguous.
		h.Write([]byte(f.Path))
		h.Write([]byte{0})
		h.Write([]byte(f.Mode))
		h.Write([]byte{0})
		h.Write([]byte(f.OID))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ReleaseKey identifies one deployable release: the built artifact (an image
// digest or static artifact hash), how it runs, and the version of its
// environment variables and secrets. It is what the platform compares with the
// release that is currently deployed.
func ReleaseKey(artifact string, svc *spec.Service, envVersion int64) string {
	return ReleaseKeyJSON(artifact, svc.RuntimeSpecJSON(), envVersion)
}

// ReleaseKeyJSON is ReleaseKey for a runtime spec already in canonical JSON, as
// stored with decisions and deployments. The two always agree.
func ReleaseKeyJSON(artifact string, runtimeSpec []byte, envVersion int64) string {
	// Stored copies may have been through jsonb, which does not keep bytes.
	if rs, err := spec.ParseRuntimeSpec(runtimeSpec); err == nil {
		// How many copies run is not part of the release: scaling must not restart what already runs.
		rs.Instances = 0
		runtimeSpec = rs.CanonicalJSON()
	}
	h := sha256.New()
	h.Write([]byte("transform-release-v1\n"))
	h.Write([]byte(artifact))
	h.Write([]byte{0})
	h.Write(runtimeSpec)
	h.Write([]byte{0})
	h.Write([]byte(strconv.FormatInt(envVersion, 10)))
	return hex.EncodeToString(h.Sum(nil))
}
