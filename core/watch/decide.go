package watch

import (
	"fmt"

	"transform-deploy/core/spec"
)

// Outcome of evaluating one service on a push.
type Outcome string

// Outcomes.
const (
	// Build: no usable build exists for these inputs; build, then deploy.
	Build Outcome = "build"
	// Redeploy: a build already exists for these inputs; deploy it without building.
	Redeploy Outcome = "redeploy"
	// Skip: what is deployed is already right.
	Skip Outcome = "skip"
)

// Deployed is the release currently running for a service in an environment.
// The pointer in Input is nil when nothing has been deployed yet.
type Deployed struct {
	ReleaseKey string
	ContentKey string
	// Instances is how many copies run; 0 means not known, which never counts as a difference.
	Instances int
}

// Cached is a successful build found by content key.
type Cached struct {
	// Artifact is the image digest or the static artifact's sha256.
	Artifact string
}

// Input is everything Decide needs. All of it comes from the database or the
// pushed commit; nothing here requires walking history.
type Input struct {
	Service    *spec.Service
	ContentKey string
	EnvVersion int64
	Deployed   *Deployed // nil if never deployed
	Cached     *Cached   // nil if no successful build has this content key
	Force      bool      // bypass the skip (a manual "deploy anyway")
}

// Decision is the verdict for one service, with a reason a person can read.
type Decision struct {
	Outcome Outcome
	Reason  string
	// ReleaseKey and Artifact are set when a build exists (Redeploy and Skip).
	ReleaseKey string
	Artifact   string
}

// Decide chooses what to do for one service.
//
// Call it once before building, with Cached from a lookup by content key. After
// a build completes, call it again with Cached set to the new build: if the
// build produced an artifact identical to what is deployed (an input changed
// that does not affect the image), the second call returns Skip and no
// container is replaced.
//
// last_deployed_sha moves only after a successful deploy, so a failed deploy
// leaves Deployed unchanged and the next push decides again from scratch.
func Decide(in Input) Decision {
	if in.Cached == nil {
		switch {
		case in.Deployed == nil:
			return Decision{Outcome: Build, Reason: "first deploy of this service"}
		case in.Deployed.ContentKey == in.ContentKey:
			return Decision{Outcome: Build, Reason: "the deployed build is no longer cached; rebuilding"}
		default:
			return Decision{Outcome: Build, Reason: "watched files changed"}
		}
	}

	rk := ReleaseKey(in.Cached.Artifact, in.Service, in.EnvVersion)
	d := Decision{ReleaseKey: rk, Artifact: in.Cached.Artifact}
	switch {
	case in.Deployed != nil && in.Deployed.ReleaseKey == rk && !in.Force && in.Deployed.Instances > 0 && in.Deployed.Instances != instancesOf(in.Service):
		// The release is the same; only the number of copies changed. The deployer adds or removes
		// instances without touching the ones that run.
		d.Outcome, d.Reason = Redeploy, fmt.Sprintf("the number of instances changed from %d to %d", in.Deployed.Instances, instancesOf(in.Service))
	case in.Deployed != nil && in.Deployed.ReleaseKey == rk && !in.Force:
		d.Outcome, d.Reason = Skip, "nothing changed for this service"
	case in.Force:
		d.Outcome, d.Reason = Redeploy, "redeploy was requested; reusing the existing build"
	case in.Deployed == nil:
		d.Outcome, d.Reason = Redeploy, "first deploy; reusing an existing build of these inputs"
	case in.Deployed.ContentKey == in.ContentKey:
		d.Outcome, d.Reason = Redeploy, "runtime configuration or environment changed; no rebuild needed"
	default:
		d.Outcome, d.Reason = Redeploy, "these inputs were built before (a revert or a repeat push); no rebuild needed"
	}
	return d
}

// instancesOf is how many copies the service asks for: one unless it says more, and only containers run copies.
func instancesOf(s *spec.Service) int {
	if s.Type != spec.TypeContainer {
		return 1
	}
	return max(1, s.Run.Instances)
}
