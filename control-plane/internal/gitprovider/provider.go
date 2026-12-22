package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Scope names the purpose of an installation token, which decides its permissions.
type Scope string

const (
	// ScopeResolve reads code and writes check runs: used by push resolution.
	ScopeResolve Scope = "resolve"
	// ScopeDeploy writes deployment statuses and nothing else: used when reporting deployments.
	ScopeDeploy Scope = "deploy"
	// ScopeBuild only reads code: used by builders, which run untrusted code.
	ScopeBuild Scope = "build"
)

// Errors returned by providers. Use errors.Is.
var (
	// ErrNotFound: the resource (repository, installation) does not exist or is not visible.
	ErrNotFound = errors.New("not found")
	// ErrNotOnBranch: the commit exists but is not part of the branch's history.
	ErrNotOnBranch = errors.New("commit is not on the branch")
	// ErrInstallationGone: the installation was removed or suspended.
	ErrInstallationGone = errors.New("installation removed or suspended")
	// ErrUnauthorized: the user token or code is not valid.
	ErrUnauthorized = errors.New("unauthorized")
	// ErrRateLimited: the API asked us to slow down; see RateLimitError for when.
	ErrRateLimited = errors.New("rate limited")
)

// RateLimitError says when to retry.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("rate limited; retry after %s", e.RetryAfter.Round(time.Second))
}
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// APIError is an unexpected status from the provider. It carries no response body.
type APIError struct {
	Method, Path string
	Status       int
}

func (e *APIError) Error() string { return fmt.Sprintf("%s %s: status %d", e.Method, e.Path, e.Status) }

// Token is a credential and when it stops working.
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// Repo is a repository an installation can reach.
type Repo struct {
	ID            int64
	FullName      string
	DefaultBranch string
	CloneURL      string // https URL; credentials are supplied separately
	Private       bool
	Archived      bool
}

// InstallationInfo describes an installation of the app.
type InstallationInfo struct {
	ID           int64
	AccountLogin string
	AccountType  string // "User" or "Organization"
	Suspended    bool
}

// User is the account behind a user token.
type User struct {
	ID    int64
	Login string
}

// Annotation points at a line of a file in a check run.
type Annotation struct {
	Path      string
	StartLine int
	EndLine   int
	Level     string // "notice", "warning" or "failure"
	Title     string
	Message   string
}

// CheckRun is the content of a check run on a commit.
type CheckRun struct {
	Name        string
	HeadSHA     string
	Status      string // "queued", "in_progress" or "completed"
	Conclusion  string // required when Status is "completed": success, failure, neutral, cancelled
	Title       string
	Summary     string // markdown
	Annotations []Annotation
	DetailsURL  string
}

// Deployment is a deployment to record on the Git host.
type Deployment struct {
	SHA         string
	Environment string
	Description string
	Production  bool
}

// DeploymentStatus is a deployment's state: in_progress, success, failure, error or inactive.
type DeploymentStatus struct {
	State          string
	Description    string
	LogURL         string
	EnvironmentURL string
}

// Provider is what the control plane needs from a Git host.
type Provider interface {
	// InstallationToken returns a cached or fresh token for the installation.
	InstallationToken(ctx context.Context, installationID int64, scope Scope) (Token, error)
	// Installation fetches an installation with the app's own credentials.
	Installation(ctx context.Context, installationID int64) (InstallationInfo, error)
	// Repos lists the repositories the installation can access.
	Repos(ctx context.Context, installationID int64) ([]Repo, error)
	// Repo fetches one repository by id through the installation.
	Repo(ctx context.Context, installationID, repoID int64) (Repo, error)
	// CommitVerified reports whether the Git host could verify the commit's signature.
	CommitVerified(ctx context.Context, installationID int64, repoFullName, sha string) (bool, error)
	// File returns a file's content at a ref. ErrNotFound: no such file (or it is not a regular file, or too large).
	File(ctx context.Context, installationID int64, repoFullName, ref, path string) ([]byte, error)
	// BranchHead returns the commit a branch points at (ErrNotFound for a missing branch or an empty repository).
	BranchHead(ctx context.Context, installationID int64, repoFullName, branch string) (sha string, err error)
	// CommitOnBranch resolves a commit (a full or abbreviated id) and checks it is part of the branch's history,
	// the branch head included. It returns the full id. ErrNotFound: no such commit or branch; ErrNotOnBranch:
	// the commit exists elsewhere (another branch, or newer than the branch head).
	CommitOnBranch(ctx context.Context, installationID int64, repoFullName, ref, branch string) (sha string, err error)
	// CreateCheckRun and UpdateCheckRun report a push's outcome on the commit.
	CreateCheckRun(ctx context.Context, installationID int64, repoFullName string, run CheckRun) (int64, error)
	UpdateCheckRun(ctx context.Context, installationID int64, repoFullName string, id int64, run CheckRun) error

	// CreateDeployment records a deployment of a commit to a named environment on the Git host.
	CreateDeployment(ctx context.Context, installationID int64, repoFullName string, d Deployment) (int64, error)
	// SetDeploymentStatus reports how a deployment is going.
	SetDeploymentStatus(ctx context.Context, installationID int64, repoFullName string, id int64, st DeploymentStatus) error

	// AuthorizeURL is where to send a browser to prove which GitHub account it is.
	AuthorizeURL(state, redirectURI string) string
	// InstallURL is where to send a browser to install the app.
	InstallURL(state string) string
	// ExchangeCode turns an OAuth code into a user token (not stored by callers).
	ExchangeCode(ctx context.Context, code, redirectURI string) (userToken string, err error)
	// User returns the account a user token belongs to.
	User(ctx context.Context, userToken string) (User, error)
	// UserInstallations lists the installations of this app the user can access.
	UserInstallations(ctx context.Context, userToken string) ([]InstallationInfo, error)
}
