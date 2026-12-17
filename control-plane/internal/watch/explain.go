package watch

import (
	"bytes"
	"context"
	"errors"
	"slices"

	"transform-deploy/control-plane/internal/gitmirror"
	"transform-deploy/control-plane/internal/spec"
)

// MaxExplainFiles bounds how many changed files an explanation lists.
const MaxExplainFiles = 100

// ChangedFile is a path that differs between two commits and is an input of the service.
type ChangedFile struct {
	Status byte // 'A', 'M', 'D' or 'T'
	Path   string
	Reason Reason
}

// Explanation says which changes touched a service's inputs. It is for
// display ("deployed because packages/shared/x.ts matched packages/shared/**");
// the decision itself comes from content keys, never from this.
type Explanation struct {
	Files       []ChangedFile
	Total       int  // matching files, before the cap
	Truncated   bool // Files was capped at MaxExplainFiles
	BaseMissing bool // the base commit is not available, so no file list can be produced
	// SpecChanged is set when the service's build spec or watch list differs
	// from the base commit's, which can change what is built even though no
	// matched file changed.
	SpecChanged bool
}

// Empty reports that nothing relevant changed.
func (e Explanation) Empty() bool { return e.Total == 0 && !e.SpecChanged && !e.BaseMissing }

// Explain filters a list of changed paths down to the ones that are inputs of
// this service. baseSvc is the service as it was at the base commit (nil if it
// did not exist or could not be read).
func (m *Matcher) Explain(changes []gitmirror.Change, baseSvc *spec.Service) Explanation {
	var e Explanation
	for _, c := range changes {
		r, ok := m.Match(c.Path)
		if !ok {
			continue
		}
		e.Total++
		if len(e.Files) < MaxExplainFiles {
			e.Files = append(e.Files, ChangedFile{Status: c.Status, Path: c.Path, Reason: r})
		} else {
			e.Truncated = true
		}
	}
	if baseSvc != nil {
		e.SpecChanged = !bytes.Equal(baseSvc.BuildSpecJSON(), m.svc.BuildSpecJSON()) ||
			!slices.Equal(baseSvc.EffectiveWatch(), m.svc.EffectiveWatch())
	}
	return e
}

// Explain lists what changed between base and head for this service. If the
// base commit is gone (a force push, or a mirror that never had it) the result
// has BaseMissing set instead of an error; the content key still decides.
func Explain(ctx context.Context, repo *gitmirror.Repo, m *Matcher, base, head string, baseSvc *spec.Service) (Explanation, error) {
	if !repo.HasCommit(ctx, base) {
		return Explanation{BaseMissing: true}, nil
	}
	changes, err := repo.DiffNames(ctx, base, head)
	if err != nil {
		if errors.Is(err, gitmirror.ErrNotFound) {
			return Explanation{BaseMissing: true}, nil
		}
		return Explanation{}, err
	}
	return m.Explain(changes, baseSvc), nil
}
