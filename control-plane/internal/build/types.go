package build

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Failure classes recorded on a failed build and shown to users.
const (
	FailBuild    = "build"   // the user's Dockerfile or build command failed
	FailTimeout  = "timeout" // ran out of time
	FailOOM      = "oom"     // ran out of memory
	FailDisk     = "disk"    // ran out of scratch space
	FailLimit    = "limit"   // an output (image, artifact, log, source) exceeded its limit
	FailSource   = "source"  // the commit could not be fetched or its inputs are unusable
	FailConfig   = "config"  // the build specification cannot be built (for example a bad image name)
	FailInternal = "internal"
)

// UserError is a build failure the user can act on. It is final: retrying
// would fail the same way.
type UserError struct {
	Failure string
	Msg     string
	Err     error
}

func (e *UserError) Error() string {
	if e.Err != nil {
		return e.Msg + ": " + e.Err.Error()
	}
	return e.Msg
}

// Unwrap returns the underlying cause, if any.
func (e *UserError) Unwrap() error { return e.Err }

// Userf makes a UserError.
func Userf(failure, format string, args ...any) *UserError {
	return &UserError{Failure: failure, Msg: fmt.Sprintf(format, args...)}
}

// AsUserError reports whether err is (or wraps) a UserError.
func AsUserError(err error) (*UserError, bool) {
	var ue *UserError
	ok := errors.As(err, &ue)
	return ue, ok
}

// Limits bound what one build may use.
type Limits struct {
	CPUs             float64
	MemoryBytes      int64 // includes the scratch tmpfs, which is memory-backed
	DiskBytes        int64 // scratch space inside the builder; at most MemoryBytes
	PIDs             int64
	Timeout          time.Duration
	MaxSourceBytes   int64
	MaxImageBytes    int64
	MaxArtifactBytes int64
}

// DefaultLimits are used for any value left zero.
func DefaultLimits() Limits {
	return Limits{
		CPUs: 2, MemoryBytes: 6 << 30, DiskBytes: 4 << 30, PIDs: 2048, Timeout: 30 * time.Minute,
		MaxSourceBytes: 1 << 30, MaxImageBytes: 4 << 30, MaxArtifactBytes: 512 << 20,
	}
}

// Kinds of build.
const (
	KindContainer = "container"
	KindStatic    = "static"
)

// Spec is the part of transform.yaml that decides what a build produces. It is
// the canonical JSON stored with the build (spec.Service.BuildSpecJSON).
type Spec struct {
	V          int               `json:"v"`
	Type       string            `json:"type"`
	Context    string            `json:"context"`
	Dockerfile string            `json:"dockerfile"`
	Target     string            `json:"target"`
	Args       map[string]string `json:"args"`
	Image      string            `json:"image"`
	Command    string            `json:"command"`
	Output     string            `json:"output"`
}

// ParseSpec reads a stored build spec.
func ParseSpec(raw []byte) (Spec, error) {
	var s Spec
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("build spec: %w", err)
	}
	switch s.Type {
	case KindContainer:
		if s.Dockerfile == "" || s.Context == "" {
			return s, errors.New("build spec: a container build needs a context and a Dockerfile")
		}
	case KindStatic:
		if s.Image == "" || s.Command == "" || s.Output == "" {
			return s, errors.New("build spec: a static build needs an image, a command and an output")
		}
	default:
		return s, fmt.Errorf("build spec: unknown type %q", s.Type)
	}
	return s, nil
}

// Sink receives a build's log. Lines are already split; stream is "out", "err" or "sys".
type Sink interface {
	Line(stream, line string)
}

// SinkFunc adapts a function to a Sink.
type SinkFunc func(stream, line string)

// Line implements Sink.
func (f SinkFunc) Line(stream, line string) { f(stream, line) }

// Request is one build to run.
type Request struct {
	ID      string // for names and labels
	SrcDir  string // the checked-out commit
	Spec    Spec
	OutPath string // the builder writes its output here: an OCI layout tar, or a tar of the static site
	Log     Sink
}

// Builder turns source into an artifact. It is an interface so that a stronger
// sandbox (a microVM) can replace the Docker one without touching the worker.
type Builder interface {
	// Build runs the build and writes req.OutPath. It returns a *UserError for
	// failures the user can fix and any other error for infrastructure trouble.
	Build(ctx context.Context, req Request) error
}

// Sandbox is a Builder with everything the worker role needs around it: a check at start-up, the janitor's
// sweep, the effective limits, and a way to release what it holds. DockerBuilder and FirecrackerBuilder
// implement it; which one a worker runs is CP_BUILD_SANDBOX.
type Sandbox interface {
	Builder
	Sweeper
	// Preflight checks that everything a build needs is there.
	Preflight(ctx context.Context) error
	// Limits returns the effective limits.
	Limits() Limits
	// Close releases what the builder holds.
	Close() error
}

// countingWriter fails the write that would take the total over max.
type countingWriter struct {
	w    io.Writer
	n    int64
	max  int64
	over bool // a write was refused for being over max
}

var errOverLimit = errors.New("output is over its size limit")

func (c *countingWriter) Write(p []byte) (int, error) {
	if c.max > 0 && c.n+int64(len(p)) > c.max {
		c.over = true
		return 0, errOverLimit
	}
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
