package watch

import (
	"fmt"
	"sort"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/glob"
	"transform-deploy/control-plane/internal/spec"
)

// Reason says why a file counts as an input of a service.
type Reason struct {
	// Pattern is the watch pattern that matched, when the file is watched.
	Pattern string
	// Implicit is true for files that are always inputs (the Dockerfile and
	// its ignore files) even when no watch pattern matches them.
	Implicit bool
}

func (r Reason) String() string {
	if r.Implicit {
		return "always an input (Dockerfile or .dockerignore)"
	}
	return "matches " + r.Pattern
}

// Selected is a tracked file that is an input of a service.
type Selected struct {
	gitmirror.Entry
	Reason Reason
}

// Matcher decides which files are inputs of one service.
type Matcher struct {
	svc      *spec.Service
	set      *glob.Set
	implicit map[string]bool
}

// NewMatcher compiles the service's watch list (with the default applied).
func NewMatcher(svc *spec.Service) (*Matcher, error) {
	set, err := glob.Compile(svc.EffectiveWatch())
	if err != nil {
		return nil, fmt.Errorf("watch: %w", err)
	}
	implicit := map[string]bool{}
	for _, p := range svc.ImplicitInputs() {
		implicit[p] = true
	}
	return &Matcher{svc: svc, set: set, implicit: implicit}, nil
}

// Service is the service this matcher was built for.
func (m *Matcher) Service() *spec.Service { return m.svc }

// Match reports whether path is an input, and why.
func (m *Matcher) Match(path string) (Reason, bool) {
	if ok, idx := m.set.Match(path); ok {
		return Reason{Pattern: m.set.Pattern(idx)}, true
	}
	if m.implicit[path] {
		return Reason{Implicit: true}, true
	}
	return Reason{}, false
}

// Select returns the inputs among entries, sorted by path.
func (m *Matcher) Select(entries []gitmirror.Entry) []Selected {
	var out []Selected
	for _, e := range entries {
		if r, ok := m.Match(e.Path); ok {
			out = append(out, Selected{Entry: e, Reason: r})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// ContentKey selects the service's inputs from entries and returns the key and the selection.
func (m *Matcher) ContentKey(entries []gitmirror.Entry) (string, []Selected) {
	files := m.Select(entries)
	return ContentKey(m.svc, files), files
}
