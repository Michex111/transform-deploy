package pipeline

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
)

// checkOutcome is the final content of the commit's check run.
type checkOutcome struct {
	conclusion  string // success, failure, neutral
	title       string
	summary     string
	annotations []gitprovider.Annotation
}

// startCheck shows "resolving" on the commit while the work is in progress.
// Check runs are a convenience: a failure to write one never stops a deploy.
func (r *Resolver) startCheck(ctx context.Context, pc *pushCtx) {
	if !pc.project.CommitChecks {
		return
	}
	if pc.push.CheckRunID != nil {
		pc.checkID = *pc.push.CheckRunID
		return
	}
	id, err := r.Provider.CreateCheckRun(ctx, pc.inst.InstallationID, pc.project.FullName, gitprovider.CheckRun{
		Name: checkName, HeadSHA: pc.push.AfterSha, Status: "in_progress",
		Title: "Working out what changed", Summary: "Comparing this commit with what is deployed.",
	})
	if err != nil {
		r.Log.WarnContext(ctx, "could not start the check run", "push_id", pc.push.ID.String(), "err", err)
		return
	}
	pc.checkID = id
	if err := r.Store.SetPushCheckRun(ctx, db.SetPushCheckRunParams{ID: pc.push.ID, CheckRunID: &id}); err != nil {
		r.Log.WarnContext(ctx, "could not remember the check run", "push_id", pc.push.ID.String(), "err", err)
	}
}

// completeCheck writes the final result, creating the check run if none exists yet.
func (r *Resolver) completeCheck(ctx context.Context, pc *pushCtx, out checkOutcome) {
	if !pc.project.CommitChecks {
		return
	}
	run := gitprovider.CheckRun{
		Name: checkName, HeadSHA: pc.push.AfterSha, Status: "completed", Conclusion: out.conclusion,
		Title: out.title, Summary: out.summary, Annotations: out.annotations,
	}
	var err error
	if pc.checkID != 0 {
		err = r.Provider.UpdateCheckRun(ctx, pc.inst.InstallationID, pc.project.FullName, pc.checkID, run)
	} else {
		var id int64
		if id, err = r.Provider.CreateCheckRun(ctx, pc.inst.InstallationID, pc.project.FullName, run); err == nil {
			pc.checkID = id
			_ = r.Store.SetPushCheckRun(ctx, db.SetPushCheckRunParams{ID: pc.push.ID, CheckRunID: &id})
		}
	}
	if err != nil {
		r.Log.WarnContext(ctx, "could not complete the check run", "push_id", pc.push.ID.String(), "err", err)
	}
}

// finish records a final state without decisions. out, when set, is also posted as a check run.
func (r *Resolver) finish(ctx context.Context, pc *pushCtx, status, note string, out *checkOutcome) error {
	if err := r.Store.SetPushStatus(ctx, db.SetPushStatusParams{ID: pc.push.ID, Status: status, Note: &note}); err != nil {
		return err
	}
	if out != nil {
		r.completeCheck(ctx, pc, *out)
	}
	return nil
}

// fail ends the push as failed and says why, on the push and on the commit.
func (r *Resolver) fail(ctx context.Context, push db.Push, p *permanent) {
	msg := clipRunes(p.msg, maxPermanentErrors)
	if err := r.Store.SetPushStatus(ctx, db.SetPushStatusParams{ID: push.ID, Status: "failed", Error: &msg}); err != nil {
		r.Log.ErrorContext(ctx, "could not record a failed push", "push_id", push.ID.String(), "err", err)
		return
	}
	project, err := r.Store.GetProjectByID(ctx, push.ProjectID)
	if err != nil {
		return
	}
	inst, err := r.Store.GetInstallationByID(ctx, project.InstallationID)
	if err != nil || inst.DeletedAt != nil || inst.SuspendedAt != nil {
		return
	}
	pc := &pushCtx{push: push, project: project, inst: inst}
	if push.CheckRunID != nil {
		pc.checkID = *push.CheckRunID
	}
	r.completeCheck(ctx, pc, failureOutcome(project.ConfigPath, p))
}

// failureOutcome lists every problem with line numbers, as annotations on the file and in the summary.
func failureOutcome(path string, p *permanent) checkOutcome {
	var b strings.Builder
	b.WriteString("Nothing was deployed. ")
	b.WriteString(mdCell(p.msg))
	b.WriteString(".\n")
	var anns []gitprovider.Annotation
	if len(p.issues) > 0 {
		b.WriteString("\n| Line | | Problem |\n|---|---|---|\n")
		for i, is := range p.issues {
			if i == 50 {
				fmt.Fprintf(&b, "| | | …and %d more |\n", len(p.issues)-i)
				break
			}
			level := "warning"
			if is.Severity == spec.Error {
				level = "failure"
			}
			line := "-"
			if is.Line > 0 {
				line = fmt.Sprint(is.Line)
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", line, level, mdCell(is.Message))
			if is.Line > 0 {
				anns = append(anns, gitprovider.Annotation{Path: path, StartLine: is.Line, Level: level, Title: path, Message: clipRunes(is.Message, 500)})
			}
		}
	}
	b.WriteString("\nFix the file and push again; services already running are untouched.\n")
	return checkOutcome{conclusion: "failure", title: "Deploy blocked: " + clipRunes(mdCell(p.msg), 120), summary: b.String(), annotations: anns}
}

// finishResolved records success and posts the per-service table.
func (r *Resolver) finishResolved(ctx context.Context, pc *pushCtx, rows []row, warnings []spec.Issue) error {
	if err := r.Store.SetPushStatus(ctx, db.SetPushStatusParams{ID: pc.push.ID, Status: "resolved"}); err != nil {
		return err
	}
	r.completeCheck(ctx, pc, summarize(rows, warnings))
	return nil
}

func summarize(rows []row, warnings []spec.Issue) checkOutcome {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].service != rows[j].service {
			return rows[i].service < rows[j].service
		}
		return rows[i].env < rows[j].env
	})
	counts := map[string]int{}
	for _, rw := range rows {
		counts[rw.outcome]++
	}

	var b strings.Builder
	b.WriteString("| Service | Environment | Result | Why |\n|---|---|---|---|\n")
	for _, rw := range rows {
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", mdCode(rw.service), mdCell(rw.env), resultLabel(rw.outcome), whyText(rw))
	}
	if len(warnings) > 0 {
		b.WriteString("\n**Warnings**\n\n")
		for i, w := range warnings {
			if i == 20 {
				fmt.Fprintf(&b, "- …and %d more\n", len(warnings)-i)
				break
			}
			if w.Line > 0 {
				fmt.Fprintf(&b, "- line %d: %s\n", w.Line, mdCell(w.Message))
			} else {
				fmt.Fprintf(&b, "- %s\n", mdCell(w.Message))
			}
		}
	}

	var parts []string
	if n := counts["build"]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d to build", n))
	}
	if n := counts["redeploy"]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d to redeploy", n))
	}
	if n := counts["skip"]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d unchanged", n))
	}
	if n := counts["error"]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d with errors", n))
	}
	title := "Nothing to deploy"
	if len(parts) > 0 {
		title = strings.Join(parts, ", ")
	}
	conclusion := "success"
	if counts["error"] > 0 {
		conclusion = "failure"
	}
	return checkOutcome{conclusion: conclusion, title: title, summary: b.String()}
}

func resultLabel(outcome string) string {
	switch outcome {
	case "build":
		return "**Build**"
	case "redeploy":
		return "**Redeploy** (existing build)"
	case "skip":
		return "Unchanged"
	}
	return "**Error**"
}

func whyText(rw row) string {
	s := mdCell(rw.reason)
	if len(rw.files) == 0 {
		return s
	}
	quoted := make([]string, len(rw.files))
	for i, f := range rw.files {
		quoted[i] = mdCode(clipRunes(f, 80))
	}
	s += ": " + strings.Join(quoted, ", ")
	if rw.more > 0 {
		s += fmt.Sprintf(" and %d more", rw.more)
	}
	return s
}
