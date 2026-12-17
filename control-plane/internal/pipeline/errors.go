package pipeline

import (
	"errors"
	"fmt"
	"time"

	"transform-deploy/control-plane/internal/spec"
)

// permanent is a failure that retrying cannot fix: a bad transform.yaml, a commit
// GitHub no longer has, a removed installation. The push is marked failed and the
// job completes.
type permanent struct {
	msg    string
	issues []spec.Issue
}

func (p *permanent) Error() string { return p.msg }

func permanentf(format string, args ...any) *permanent {
	return &permanent{msg: fmt.Sprintf(format, args...)}
}

// errSuperseded is returned from inside the decision transaction when a newer push
// to the same branch has started: this push's results are obsolete.
var errSuperseded = errors.New("superseded by a newer push")

// SnoozeError asks the job runner to try again later, without counting an attempt
// against the push. It is returned when GitHub rate-limits us.
type SnoozeError struct {
	After time.Duration
	Err   error
}

func (e *SnoozeError) Error() string { return fmt.Sprintf("snooze %s: %v", e.After, e.Err) }
func (e *SnoozeError) Unwrap() error { return e.Err }
