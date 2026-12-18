package cli

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

var reUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// findDeployment turns what a person copied from "transform deploys" (the first characters of an id)
// into a deployment: a whole id is used as it is, a prefix is looked for among the latest deployments
// of every service of the linked project.
func (e *Env) findDeployment(ctx context.Context, c *common, id string) (*session, string, error) {
	if reUUID.MatchString(id) {
		s, err := e.open(ctx, c, false)
		return s, strings.ToLower(id), err
	}
	if len(id) < 4 || strings.Trim(strings.ToLower(id), "0123456789abcdef-") != "" {
		return nil, "", fmt.Errorf("%q is not a deployment id: give the id from transform deploys (at least 4 characters)", id)
	}
	s, err := e.open(ctx, c, true)
	if err != nil {
		return nil, "", err
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return nil, "", err
	}
	var hit []string
	for _, se := range all {
		if se.ServiceStatus == "orphaned" {
			continue
		}
		ds, err := s.deployments(ctx, se, 100)
		if err != nil {
			return nil, "", err
		}
		for _, d := range ds {
			if strings.HasPrefix(d.ID, strings.ToLower(id)) {
				hit = append(hit, d.ID)
			}
		}
	}
	switch len(hit) {
	case 0:
		return nil, "", fmt.Errorf("no deployment %q among the latest of this project's services", id)
	case 1:
		return s, hit[0], nil
	}
	return nil, "", fmt.Errorf("%q matches several deployments; use more characters", id)
}

// deploymentCmd shows one deployment: where it ran and what happened.
func (e *Env) deploymentCmd(args []string) int {
	fs := newFlagSet("transform deployment", e.Stderr)
	var c common
	c.register(fs)
	raw := fs.Bool("raw", false, "do not strip terminal control sequences from the container's last output")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform deployment <id> [--json]")
		return ExitUsage
	}
	ctx := context.Background()
	s, id, err := e.findDeployment(ctx, &c, pos[0])
	if err != nil {
		return e.fail(err)
	}
	var d DeploymentDetail
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/deployments/%s", s.org, id), nil, &d); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, d)
		return ExitOK
	}
	show := clean
	if *raw {
		show = func(s string) string { return s }
	}
	e.printDeployment(ctx, s, d, show)
	return ExitOK
}

func (e *Env) printDeployment(ctx context.Context, s *session, d DeploymentDetail, show func(string) string) {
	dep := d.Deployment
	w := e.Stdout
	service := short8(dep.ServiceEnvID)
	if s.proj != nil {
		if all, err := s.serviceEnvs(ctx); err == nil {
			for _, se := range all {
				if se.ID == dep.ServiceEnvID {
					service = se.ServiceName + " (" + se.EnvironmentName + ")"
				}
			}
		}
	}
	_, _ = fmt.Fprintf(w, "Deployment %s\n\n", dep.ID)
	rows := [][]string{
		{"service", service},
		{"status", dep.Status},
		{"trigger", dep.Trigger},
		{"commit", dash(short(dep.SHA))},
		{"build", short8(dep.BuildID)},
		{"created", stamp(e.now(), dep.CreatedAt) + " (" + ago(e.now(), dep.CreatedAt) + ")"},
	}
	if dep.StartedAt != nil && dep.FinishedAt != nil {
		rows = append(rows, []string{"took", dep.FinishedAt.Sub(*dep.StartedAt).Round(time.Second).String()})
	}
	if dep.Error != nil && *dep.Error != "" {
		rows = append(rows, []string{"error", oneLine(*dep.Error, 200)})
	}
	table(w, nil, rows)
	if len(d.Targets) > 0 {
		_, _ = fmt.Fprintln(w)
		var tr [][]string
		several := len(d.Targets) > 1
		for _, t := range d.Targets {
			port := "-"
			if t.Port != nil {
				port = strconv.Itoa(*t.Port)
			}
			status, detail := t.Status, oneLine(deref(t.Detail), 80)
			if t.Kept {
				status, detail = "kept", "already running this release; left as it was"
			}
			row := []string{clean(t.HostName), status, port, dash(clean(deref(t.ErrorCode))), detail}
			if several {
				row = append([]string{strconv.Itoa(t.Instance)}, row...)
			}
			tr = append(tr, row)
		}
		header := []string{"HOST", "STATUS", "PORT", "CODE", "DETAIL"}
		if several {
			header = append([]string{"INSTANCE"}, header...)
		}
		table(w, header, tr)
		for _, t := range d.Targets {
			if tail := strings.TrimRight(show(deref(t.LogTail)), "\n"); tail != "" {
				if len(d.Targets) > 1 {
					_, _ = fmt.Fprintf(w, "\nLast output of the container of instance %d on %s:\n", t.Instance, clean(t.HostName))
				} else {
					_, _ = fmt.Fprintf(w, "\nLast output of the container on %s:\n", clean(t.HostName))
				}
				for _, line := range strings.Split(tail, "\n") {
					_, _ = fmt.Fprintf(w, "  | %s\n", line)
				}
			}
		}
	}
	if len(d.Events) > 0 {
		_, _ = fmt.Fprintln(w, "\nEvents:")
		for _, ev := range d.Events {
			_, _ = fmt.Fprintf(w, "  %s  %-12s  %s\n", stamp(e.now(), ev.CreatedAt), clean(ev.Kind), oneLine(ev.Message, 160))
		}
	}
}

// cancelCmd asks for a deployment that has not finished to be stopped.
func (e *Env) cancelCmd(args []string) int {
	fs := newFlagSet("transform cancel", e.Stderr)
	var c common
	c.register(fs)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform cancel <deployment-id>")
		return ExitUsage
	}
	ctx := context.Background()
	s, id, err := e.findDeployment(ctx, &c, pos[0])
	if err != nil {
		return e.fail(err)
	}
	var d Deployment
	if err := s.api.Do(ctx, http.MethodPost, apiclient.Path("/api/v1/orgs/%s/deployments/%s/cancel", s.org, id), nil, &d); err != nil {
		if apiclient.IsStatus(err, http.StatusConflict) {
			return e.fail(fmt.Errorf("%w (a deployment that has finished cannot be canceled)", err))
		}
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, d)
		return ExitOK
	}
	if d.terminal() {
		_, _ = fmt.Fprintf(e.Stdout, "Deployment %s is now %s.\n", short8(d.ID), d.Status)
	} else {
		_, _ = fmt.Fprintf(e.Stdout, "Cancel requested for deployment %s (%s); it stops at its next safe point.\n", short8(d.ID), d.Status)
	}
	return ExitOK
}

// pushesCmd prints the push timeline with what was decided for every service.
func (e *Env) pushesCmd(args []string) int {
	fs := newFlagSet("transform pushes", e.Stderr)
	var c common
	c.register(fs)
	limit := fs.Int("limit", 10, "how many pushes to show (at most 100)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 || *limit < 1 || *limit > 100 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform pushes [--limit N] [--json]")
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	var list struct {
		Items []Push `json:"items"`
	}
	path := apiclient.Path("/api/v1/orgs/%s/projects/%s/pushes", s.org, s.proj.ProjectID) + "?limit=" + strconv.Itoa(*limit)
	if err := s.api.Do(ctx, http.MethodGet, path, nil, &list); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, list.Items)
		return ExitOK
	}
	if len(list.Items) == 0 {
		_, _ = fmt.Fprintln(e.Stdout, "No pushes yet.")
		return ExitOK
	}
	for i, p := range list.Items {
		if i > 0 {
			_, _ = fmt.Fprintln(e.Stdout)
		}
		branch := strings.TrimPrefix(clean(p.Ref), "refs/heads/")
		_, _ = fmt.Fprintf(e.Stdout, "%s  %s  %s..%s  %s  %s  %s\n", short8(p.ID), branch, short7(p.BeforeSHA), short7(p.AfterSHA),
			oneLine(p.Pusher, 30), ago(e.now(), p.ReceivedAt), p.Status)
		// A commit message is a subject line and a body; the subject says what the push was.
		subject, _, _ := strings.Cut(strings.TrimSpace(p.Message), "\n")
		if m := oneLine(subject, 100); m != "" {
			_, _ = fmt.Fprintf(e.Stdout, "  %s\n", m)
		}
		if note := deref(p.Note); note != "" {
			_, _ = fmt.Fprintf(e.Stdout, "  ignored: %s\n", oneLine(note, 160))
		}
		if msg := deref(p.Error); msg != "" {
			_, _ = fmt.Fprintf(e.Stdout, "  failed: %s\n", oneLine(msg, 160))
		}
		var rows [][]string
		for _, d := range p.Decisions {
			rows = append(rows, []string{"  " + clean(d.Service) + "/" + clean(d.Environment), d.Outcome, oneLine(d.Reason, 100)})
		}
		table(e.Stdout, nil, rows)
	}
	return ExitOK
}
