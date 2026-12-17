package support

import (
	"testing"

	coresupport "transform-deploy/core/tests/support"
)

// The git fixtures live in the core module (its own tests and the CLI's use them too); these
// aliases keep the control plane's tests short.

// Repo is a real git repository in a temp directory.
type Repo = coresupport.Repo

// MonorepoSpec is the transform.yaml of the fixture monorepo.
const MonorepoSpec = coresupport.MonorepoSpec

// RequireGit skips the test when git is missing.
func RequireGit(t testing.TB) { coresupport.RequireGit(t) }

// NewRepo makes an empty repository.
func NewRepo(t testing.TB) *Repo { return coresupport.NewRepo(t) }

// NewMonorepo makes the fixture monorepo with one commit.
func NewMonorepo(t testing.TB) *Repo { return coresupport.NewMonorepo(t) }
