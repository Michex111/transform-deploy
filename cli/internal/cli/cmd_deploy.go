package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

func (s *session) serviceEnvs(ctx context.Context) ([]ServiceEnv, error) {
	return s.listServiceEnvs(ctx, false)
}

// listServiceEnvs lists the project's services in each environment; deleted ones only when asked.
func (s *session) listServiceEnvs(ctx context.Context, includeDeleted bool) ([]ServiceEnv, error) {
	var out struct {
		Items []ServiceEnv `json:"items"`
	}
	path := apiclient.Path("/api/v1/orgs/%s/projects/%s/service-envs", s.org, s.proj.ProjectID)
	if includeDeleted {
		path += "?include_deleted=true"
	}
	if err := s.api.Do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (s *session) deployments(ctx context.Context, se ServiceEnv, limit int) ([]Deployment, error) {
	var out struct {
		Items []Deployment `json:"items"`
	}
	path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/deployments", s.org, se.ID) + "?limit=" + strconv.Itoa(limit)
	if err := s.api.Do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	for i := range out.Items {
		out.Items[i].Service, out.Items[i].Environment = se.ServiceName, se.EnvironmentName
	}
	return out.Items, nil
}

func (s *session) domains(ctx context.Context, se ServiceEnv) ([]Domain, error) {
	var out struct {
		Items []Domain `json:"items"`
	}
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/service-envs/%s/domains", s.org, se.ID), nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// pick finds the service environment for a service name, using env when given. Without one, a service
// that exists in several environments means "production" if there is one, else the user must say.
func pick(all []ServiceEnv, service, env string) (ServiceEnv, error) {
	var match []ServiceEnv
	for _, se := range all {
		if se.ServiceName == service && (env == "" || se.EnvironmentName == env) && se.ServiceStatus != "orphaned" {
			match = append(match, se)
		}
	}
	switch len(match) {
	case 1:
		return match[0], nil
	case 0:
		var names []string
		seen := map[string]bool{}
		for _, se := range all {
			if se.ServiceStatus != "orphaned" && !seen[se.ServiceName] {
				seen[se.ServiceName] = true
				names = append(names, se.ServiceName)
			}
		}
		sort.Strings(names)
		if env != "" {
			return ServiceEnv{}, fmt.Errorf("no service %q in environment %q (services: %s)", service, env, strings.Join(names, ", "))
		}
		return ServiceEnv{}, fmt.Errorf("no service %q (services: %s)", service, strings.Join(names, ", "))
	}
	for _, se := range match {
		if se.EnvironmentName == "production" {
			return se, nil
		}
	}
	var envs []string
	for _, se := range match {
		envs = append(envs, se.EnvironmentName)
	}
	return ServiceEnv{}, fmt.Errorf("%s runs in several environments (%s); choose one with --env", service, strings.Join(envs, ", "))
}

func primaryURL(ds []Domain) string {
	best := ""
	for _, d := range ds {
		if !d.Verified || d.URL == "" {
			continue
		}
		if d.Kind == "custom" {
			return d.URL
		}
		best = d.URL
	}
	return best
}

func (e *Env) status(args []string) int {
	fs := newFlagSet("transform status", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "only this environment")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform status [--env NAME] [--json]")
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return e.fail(err)
	}
	type row struct {
		ServiceEnv
		Status string `json:"status"`
		URL    string `json:"url,omitempty"`
		When   string `json:"-"`
	}
	var rows []row
	for _, se := range all {
		if se.ServiceStatus == "orphaned" || (*env != "" && se.EnvironmentName != *env) {
			continue
		}
		r := row{ServiceEnv: se, Status: "not deployed"}
		if ds, err := s.deployments(ctx, se, 1); err == nil && len(ds) > 0 {
			r.Status = ds[0].Status
			r.When = ago(e.now(), ds[0].CreatedAt)
		} else if err != nil {
			return e.fail(err)
		}
		if se.Suspended {
			r.Status = "suspended"
		}
		if se.DeployedSHA != nil {
			if dm, err := s.domains(ctx, se); err == nil {
				r.URL = primaryURL(dm)
			}
		}
		rows = append(rows, r)
	}
	if c.json {
		printJSON(e.Stdout, rows)
		return ExitOK
	}
	_, _ = fmt.Fprintf(e.Stdout, "%s (organization %s)\n\n", s.proj.FullName, s.org)
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(e.Stdout, "No services yet. Push to a branch with a transform.yaml, or run: transform deploy")
		return ExitOK
	}
	var out [][]string
	for _, r := range rows {
		out = append(out, []string{r.ServiceName, r.EnvironmentName, r.ServiceType, r.Status, dash(short7(deref(r.DeployedSHA))), dash(r.When), dash(r.URL)})
	}
	table(e.Stdout, []string{"SERVICE", "ENV", "TYPE", "LATEST", "DEPLOYED", "WHEN", "URL"}, out)
	return ExitOK
}

func short7(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func (e *Env) deploys(args []string) int {
	fs := newFlagSet("transform deploys", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "only this environment")
	limit := fs.Int("limit", 20, "how many to show (at most 100)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 || *limit < 1 || *limit > 100 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform deploys [service] [--env NAME] [--limit N] [--json]")
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return e.fail(err)
	}
	var chosen []ServiceEnv
	if len(pos) == 1 {
		se, err := pick(all, pos[0], *env)
		if err != nil {
			return e.fail(err)
		}
		chosen = []ServiceEnv{se}
	} else {
		for _, se := range all {
			if se.ServiceStatus != "orphaned" && (*env == "" || se.EnvironmentName == *env) {
				chosen = append(chosen, se)
			}
		}
	}
	var ds []Deployment
	for _, se := range chosen {
		d, err := s.deployments(ctx, se, *limit)
		if err != nil {
			return e.fail(err)
		}
		ds = append(ds, d...)
	}
	sort.SliceStable(ds, func(i, j int) bool { return ds[i].CreatedAt.After(ds[j].CreatedAt) })
	if len(ds) > *limit {
		ds = ds[:*limit]
	}
	if c.json {
		type item struct {
			Deployment
			Service     string `json:"service"`
			Environment string `json:"environment"`
		}
		out := make([]item, 0, len(ds))
		for _, d := range ds {
			out = append(out, item{Deployment: d, Service: d.Service, Environment: d.Environment})
		}
		printJSON(e.Stdout, out)
		return ExitOK
	}
	if len(ds) == 0 {
		_, _ = fmt.Fprintln(e.Stdout, "No deployments yet.")
		return ExitOK
	}
	var rows [][]string
	for _, d := range ds {
		rows = append(rows, []string{short8(d.ID), d.Service, d.Environment, d.Status, d.Trigger, short7(d.SHA), ago(e.now(), d.CreatedAt), oneLine(deref(d.Error), 60)})
	}
	table(e.Stdout, []string{"ID", "SERVICE", "ENV", "STATUS", "TRIGGER", "SHA", "WHEN", "ERROR"}, rows)
	return ExitOK
}

// validCommitID is a hexadecimal commit id of 7 to 64 characters.
func validCommitID(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, r := range strings.ToLower(s) {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func short8(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// deploy asks the control plane to resolve the head of an environment's branch, then follows what it decided.
func (e *Env) deploy(args []string) int {
	fs := newFlagSet("transform deploy", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "production", "the environment whose branch is deployed")
	force := fs.Bool("force", false, "redeploy services even if nothing they watch changed")
	sha := fs.String("sha", "", "deploy this commit (it must be in the branch's history) instead of the branch head")
	wait := fs.Bool("wait", true, "wait for the deployments to finish")
	timeout := fs.Duration("timeout", 30*time.Minute, "how long to wait")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if *sha != "" && !validCommitID(*sha) {
		_, _ = fmt.Fprintln(e.Stderr, "usage: --sha takes a commit id of 7 to 64 hexadecimal characters")
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	var resp struct {
		PushID string `json:"push_id"`
		SHA    string `json:"sha"`
	}
	// Naming services deploys only those; the others are left alone.
	body := map[string]any{"environment": *env, "force": *force}
	if *sha != "" {
		body["sha"] = strings.ToLower(*sha)
	}
	if len(pos) > 0 {
		body["services"] = pos
	}
	if err := s.api.Do(ctx, http.MethodPost, apiclient.Path("/api/v1/orgs/%s/projects/%s/deploy", s.org, s.proj.ProjectID), body, &resp); err != nil {
		return e.fail(err)
	}
	if !c.json {
		_, _ = fmt.Fprintf(e.Stdout, "Deploying %s of %s to %s.\n", short7(resp.SHA), s.proj.FullName, *env)
	}
	return e.followPush(ctx, s, c.json, resp.PushID, pos, *wait)
}

// followPush waits for the control plane to decide what a push does, says what it decided for the services
// asked about (all when only is empty), and with wait follows their deployments to the end. It is what
// the commands that start a push (deploy, a settings change) do afterwards.
func (e *Env) followPush(ctx context.Context, s *session, asJSON bool, pushID string, only []string, wait bool) int {
	push, err := s.waitPush(ctx, pushID)
	if err != nil {
		return e.fail(err)
	}
	var decisions []Decision
	for _, d := range push.Decisions {
		if len(only) == 0 || contains(only, d.Service) {
			decisions = append(decisions, d)
		}
	}
	switch push.Status {
	case "failed":
		return e.fail(fmt.Errorf("the push could not be resolved: %s", clean(deref(push.Error))))
	case "ignored":
		if asJSON {
			printJSON(e.Stdout, map[string]any{"push": push, "ok": true})
		} else {
			_, _ = fmt.Fprintf(e.Stdout, "Nothing to do: %s\n", clean(deref(push.Note)))
		}
		return ExitOK
	}
	if !asJSON {
		var rows [][]string
		for _, d := range decisions {
			rows = append(rows, []string{d.Service, d.Environment, d.Outcome, oneLine(d.Reason, 90)})
		}
		if len(rows) == 0 {
			_, _ = fmt.Fprintln(e.Stdout, "No services matched.")
		} else {
			table(e.Stdout, []string{"SERVICE", "ENV", "DECISION", "WHY"}, rows)
		}
	}
	results := map[string]*Deployment{}
	failed := false
	if wait {
		all, err := s.serviceEnvs(ctx)
		if err != nil {
			return e.fail(err)
		}
		var track []Decision
		for _, d := range decisions {
			if d.Outcome == "build" || d.Outcome == "redeploy" {
				track = append(track, d)
			}
		}
		results, failed, err = s.follow(ctx, all, track, pushID, asJSON)
		if err != nil {
			return e.fail(err)
		}
	}
	if asJSON {
		printJSON(e.Stdout, map[string]any{"push": push, "decisions": decisions, "deployments": results, "ok": !failed})
	}
	if failed {
		return ExitFailure
	}
	return ExitOK
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// waitPush waits until the control plane has finished deciding what a push does.
func (s *session) waitPush(ctx context.Context, id string) (*Push, error) {
	for {
		var out struct {
			Items []Push `json:"items"`
		}
		if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/projects/%s/pushes", s.org, s.proj.ProjectID)+"?limit=20", nil, &out); err != nil {
			return nil, err
		}
		for i := range out.Items {
			p := out.Items[i]
			if p.ID == id && (p.Status == "resolved" || p.Status == "ignored" || p.Status == "failed") {
				return &p, nil
			}
		}
		if err := s.env.sleep(ctx); err != nil {
			return nil, fmt.Errorf("gave up waiting for the control plane to decide: %w", err)
		}
	}
}

func (e *Env) sleep(ctx context.Context) error {
	t := time.NewTimer(e.pollEvery())
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// follow waits for each tracked service's deployment of the push to end, printing progress as it changes.
// It returns the final deployments and whether any failed.
func (s *session) follow(ctx context.Context, all []ServiceEnv, track []Decision, pushID string, quiet bool) (map[string]*Deployment, bool, error) {
	say := func(format string, a ...any) {
		if !quiet {
			_, _ = fmt.Fprintf(s.env.Stdout, format+"\n", a...)
		}
	}
	type item struct {
		d     Decision
		se    ServiceEnv
		state string
		done  bool
	}
	var items []*item
	for _, d := range track {
		var se *ServiceEnv
		for i := range all {
			if all[i].ServiceName == d.Service && all[i].EnvironmentName == d.Environment {
				se = &all[i]
			}
		}
		if se == nil {
			continue
		}
		items = append(items, &item{d: d, se: *se})
	}
	results := map[string]*Deployment{}
	failed := false
	for {
		pending := 0
		for _, it := range items {
			if it.done {
				continue
			}
			state, dep, finished, bad, err := s.progressOf(ctx, it.d, it.se, pushID)
			if err != nil {
				return results, failed, err
			}
			if state != it.state {
				it.state = state
				say("  %s: %s", it.d.Service, state)
			}
			if finished {
				it.done = true
				if dep != nil {
					results[it.d.Service] = dep
				}
				failed = failed || bad
				continue
			}
			pending++
		}
		if pending == 0 {
			break
		}
		if err := s.env.sleep(ctx); err != nil {
			return results, failed, fmt.Errorf("stopped waiting (the deployments carry on): %w", err)
		}
	}
	for _, it := range items {
		if dep := results[it.d.Service]; dep != nil && dep.Status == "succeeded" {
			if dm, err := s.domains(ctx, it.se); err == nil {
				if u := primaryURL(dm); u != "" {
					say("  %s is at %s", it.d.Service, u)
				}
			}
		}
	}
	return results, failed, nil
}

// progressOf says where one service's part of a push stands: a text for the user, the deployment once there
// is one, whether it has ended, and whether it ended badly.
func (s *session) progressOf(ctx context.Context, d Decision, se ServiceEnv, pushID string) (state string, dep *Deployment, finished, bad bool, err error) {
	ds, err := s.deployments(ctx, se, 10)
	if err != nil {
		return "", nil, false, false, err
	}
	for i := range ds {
		if ds[i].PushID != nil && *ds[i].PushID == pushID {
			dep = &ds[i]
			break
		}
	}
	if dep == nil {
		if d.BuildID != nil {
			var b Build
			if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/builds/%s", s.org, *d.BuildID), nil, &b); err != nil {
				return "", nil, false, false, err
			}
			switch b.Status {
			case "failed", "canceled":
				return "build " + b.Status + ": " + oneLine(deref(b.Error), 120), nil, true, true, nil
			case "succeeded":
				return "build finished, deploying", nil, false, false, nil
			default:
				return "building", nil, false, false, nil
			}
		}
		return "waiting to deploy", nil, false, false, nil
	}
	switch dep.Status {
	case "succeeded":
		return "deployed", dep, true, false, nil
	case "failed":
		return "deploy failed: " + oneLine(deref(dep.Error), 160), dep, true, true, nil
	case "canceled":
		return "deploy canceled", dep, true, true, nil
	case "superseded":
		return "replaced by a newer push", dep, true, false, nil
	case "skipped":
		return "skipped", dep, true, false, nil
	case "in_progress":
		return "deploying", dep, false, false, nil
	}
	return "waiting for a host", dep, false, false, nil
}

// rollback redeploys an earlier build of a service without rebuilding it.
func (e *Env) rollback(args []string) int {
	fs := newFlagSet("transform rollback", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	to := fs.String("to", "", "a deployment id (or its first characters) from `transform deploys` to go back to; default: the last good one before the current")
	wait := fs.Bool("wait", true, "wait for the deployment to finish")
	timeout := fs.Duration("timeout", 15*time.Minute, "how long to wait")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform rollback <service> [--env NAME] [--to DEPLOYMENT]")
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return e.fail(err)
	}
	se, err := pick(all, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	ds, err := s.deployments(ctx, se, 100)
	if err != nil {
		return e.fail(err)
	}
	target, err := rollbackTarget(ds, se, *to)
	if err != nil {
		return e.fail(err)
	}
	var created Deployment
	path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/deployments", s.org, se.ID)
	if err := s.api.Do(ctx, http.MethodPost, path, map[string]any{"build_id": target.BuildID}, &created); err != nil {
		return e.fail(err)
	}
	if !c.json {
		_, _ = fmt.Fprintf(e.Stdout, "Rolling %s (%s) back to %s from %s.\n", se.ServiceName, se.EnvironmentName, short7(target.SHA), ago(e.now(), target.CreatedAt))
	}
	final := created
	failed := false
	if *wait {
		for !final.terminal() {
			if err := e.sleep(ctx); err != nil {
				return e.fail(fmt.Errorf("stopped waiting (the deployment carries on): %w", err))
			}
			var detail struct {
				Deployment Deployment `json:"deployment"`
			}
			if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/deployments/%s", s.org, created.ID), nil, &detail); err != nil {
				return e.fail(err)
			}
			final = detail.Deployment
		}
		failed = final.Status == "failed" || final.Status == "canceled"
		if !c.json {
			if failed {
				_, _ = fmt.Fprintf(e.Stdout, "Rollback %s: %s\n", final.Status, oneLine(deref(final.Error), 200))
			} else {
				_, _ = fmt.Fprintf(e.Stdout, "Rollback %s.\n", final.Status)
			}
		}
	}
	if c.json {
		printJSON(e.Stdout, final)
	}
	if failed {
		return ExitFailure
	}
	return ExitOK
}

// rollbackTarget picks the deployment to go back to from a service environment's deployments (newest first).
func rollbackTarget(ds []Deployment, se ServiceEnv, to string) (Deployment, error) {
	if to != "" {
		var hit []Deployment
		for _, d := range ds {
			if strings.HasPrefix(d.ID, to) {
				hit = append(hit, d)
			}
		}
		switch {
		case len(hit) == 0:
			return Deployment{}, fmt.Errorf("no deployment %q among the last %d of %s", to, len(ds), se.ServiceName)
		case len(hit) > 1:
			return Deployment{}, fmt.Errorf("%q matches several deployments; use more characters", to)
		case hit[0].Status != "succeeded":
			return Deployment{}, fmt.Errorf("deployment %s did not succeed (%s), so there is nothing good to go back to", short8(hit[0].ID), hit[0].Status)
		}
		return hit[0], nil
	}
	current := ""
	for _, d := range ds {
		if se.CurrentDeploymentID != nil && d.ID == *se.CurrentDeploymentID {
			current = d.BuildID
		}
	}
	if current == "" {
		return Deployment{}, errors.New("this service is not running anything yet, so there is nothing to roll back")
	}
	for _, d := range ds {
		if d.Status == "succeeded" && d.BuildID != current {
			return d, nil
		}
	}
	return Deployment{}, errors.New("there is no earlier successful deployment with a different build to go back to")
}
