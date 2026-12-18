package cli

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

// instancesState reads how many copies of a service run and where.
func (s *session) instancesState(ctx context.Context, se ServiceEnv) (*InstancesState, error) {
	var st InstancesState
	err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/service-envs/%s/instances", s.org, se.ID), nil, &st)
	return &st, err
}

// instancesCmd shows the copies of a service: its size, and for each one the host, state, uptime and restarts.
func (e *Env) instancesCmd(args []string) int {
	const usage = "usage: transform instances <service> [--env NAME] [--json]"
	fs := newFlagSet("transform instances", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx, cancel := e.interrupt()
	defer cancel()
	s, se, err := e.openService(ctx, &c, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	st, err := s.instancesState(ctx, se)
	if err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, st)
		return ExitOK
	}
	e.printInstances(se, st)
	return ExitOK
}

// openService opens the session and finds one service environment.
func (e *Env) openService(ctx context.Context, c *common, service, env string) (*session, ServiceEnv, error) {
	s, err := e.open(ctx, c, true)
	if err != nil {
		return nil, ServiceEnv{}, err
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return nil, ServiceEnv{}, err
	}
	se, err := pick(all, service, env)
	return s, se, err
}

func (e *Env) printInstances(se ServiceEnv, st *InstancesState) {
	_, _ = fmt.Fprintf(e.Stdout, "%s (%s)\n", clean(se.ServiceName), clean(se.EnvironmentName))
	if se.ServiceType == "static" {
		_, _ = fmt.Fprintln(e.Stdout, "A static site is served from storage: it has no instances.")
		return
	}
	if len(st.Instances) == 0 {
		_, _ = fmt.Fprintln(e.Stdout, "Nothing is deployed yet, so nothing runs.")
		if st.Desired != nil {
			_, _ = fmt.Fprintf(e.Stdout, "The first deployment will start %s.\n", copies(*st.Desired))
		}
		return
	}
	size := "no size set"
	switch {
	case st.InstanceType != nil && st.CPU != nil && st.MemoryBytes != nil:
		size = fmt.Sprintf("the %s size (%s CPU, %s)", clean(*st.InstanceType), strconv.FormatFloat(*st.CPU, 'f', -1, 64), memory(*st.MemoryBytes))
	case st.InstanceType != nil:
		size = "the " + clean(*st.InstanceType) + " size"
	case st.CPU != nil || st.MemoryBytes != nil:
		var parts []string
		if st.CPU != nil {
			parts = append(parts, strconv.FormatFloat(*st.CPU, 'f', -1, 64)+" CPU")
		}
		if st.MemoryBytes != nil {
			parts = append(parts, memory(*st.MemoryBytes))
		}
		size = "limited to " + strings.Join(parts, ", ")
	}
	_, _ = fmt.Fprintf(e.Stdout, "%s, %s\n", copies(st.Deployed), size)
	if st.DeploymentID != nil && st.Desired != nil {
		_, _ = fmt.Fprintf(e.Stdout, "Deployment %s is moving this to %s.\n", short8(*st.DeploymentID), copies(*st.Desired))
	}
	_, _ = fmt.Fprintln(e.Stdout)
	var rows [][]string
	for _, i := range st.Instances {
		state := i.State
		if i.State == "host_offline" {
			state = "host offline"
		}
		rows = append(rows, []string{
			strconv.Itoa(i.Instance), clean(i.Host), dash(portOf(i.Port)), clean(state), uptime(e.now(), i.RunningSince),
			dash(countOf(i.Restarts)), dash(percentOf(i.CPUPct)), dash(bytesOf(i.MemoryBytes)),
		})
	}
	table(e.Stdout, []string{"INSTANCE", "HOST", "PORT", "STATE", "UPTIME", "RESTARTS", "CPU", "MEMORY"}, rows)
}

func copies(n int) string {
	if n == 1 {
		return "1 instance"
	}
	return fmt.Sprintf("%d instances", n)
}

func portOf(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

func countOf(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

func percentOf(p *float64) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%.1f%%", *p)
}

func bytesOf(b *int64) string {
	if b == nil {
		return ""
	}
	return formatBytes(float64(*b))
}

// uptime says how long ago a release started running: "3d", "5h", "12m", "40s".
func uptime(now time.Time, since *time.Time) string {
	if since == nil {
		return "-"
	}
	d := now.Sub(*since)
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// scaleCmd changes how many copies of a service run.
func (e *Env) scaleCmd(args []string) int {
	const usage = "usage: transform scale <service> <instances> [--env NAME] [--wait=false]   (to go back to transform.yaml's number: transform settings <service> unset run.instances)"
	fs := newFlagSet("transform scale", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	wait := fs.Bool("wait", true, "wait for the instances to be added or removed")
	timeout := fs.Duration("timeout", 30*time.Minute, "how long to wait")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 2 {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	n, err := strconv.Atoi(pos[1])
	if err != nil || n < 1 || n > 100 {
		_, _ = fmt.Fprintf(e.Stderr, "transform: the number of instances is a whole number from 1 to 100, not %q (to stop a service, suspend it)\n%s\n", pos[1], usage)
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	s, se, err := e.openService(ctx, &c, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	if se.ServiceType == "static" {
		return e.fail(fmt.Errorf("%s is a static site: it is served from storage and has no instances to scale", se.ServiceName))
	}
	if st, err := s.instancesState(ctx, se); err == nil && !c.json && st.Deployed > 0 {
		_, _ = fmt.Fprintf(e.Stdout, "Scaling %s (%s) from %s to %s.\n", clean(se.ServiceName), clean(se.EnvironmentName), copies(st.Deployed), copies(n))
	}
	path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/settings", s.org, se.ID)
	return e.patchSettings(ctx, s, &c, se, path, map[string]string{"run.instances": strconv.Itoa(n)}, nil, *wait)
}

// sizeCmd shows the sizes a service may run at, or changes it.
func (e *Env) sizeCmd(args []string) int {
	const usage = "usage: transform size <service> [TYPE] [--env NAME] [--wait=false]   (to go back to transform.yaml's size: transform settings <service> unset run.instance_type)"
	fs := newFlagSet("transform size", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	wait := fs.Bool("wait", true, "wait for the instances to be replaced")
	timeout := fs.Duration("timeout", 30*time.Minute, "how long to wait")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	s, se, err := e.openService(ctx, &c, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	if len(pos) == 2 {
		if se.ServiceType == "static" {
			return e.fail(fmt.Errorf("%s is a static site: it has no size", se.ServiceName))
		}
		path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/settings", s.org, se.ID)
		return e.patchSettings(ctx, s, &c, se, path, map[string]string{"run.instance_type": pos[1]}, nil, *wait)
	}
	st, err := s.instancesState(ctx, se)
	if err != nil {
		return e.fail(err)
	}
	var plan PlanState
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/plan", s.org), nil, &plan); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, map[string]any{"current": st.InstanceType, "available": plan.InstanceTypes, "plan": plan.Plan.ID})
		return ExitOK
	}
	cur := ""
	if st.InstanceType != nil {
		cur = *st.InstanceType
	}
	_, _ = fmt.Fprintf(e.Stdout, "%s (%s) runs at the %s size. The %s plan offers:\n\n", clean(se.ServiceName), clean(se.EnvironmentName), dash(clean(cur)), clean(plan.Plan.Name))
	var rows [][]string
	for _, t := range plan.InstanceTypes {
		mark := ""
		if t.ID == cur {
			mark = "*"
		}
		rows = append(rows, []string{clean(t.ID) + mark, strconv.FormatFloat(t.CPU, 'f', -1, 64) + " CPU", memory(t.MemoryBytes)})
	}
	table(e.Stdout, []string{"SIZE", "CPU", "MEMORY"}, rows)
	_, _ = fmt.Fprintf(e.Stdout, "\nChange it with: transform size %s TYPE\n", clean(se.ServiceName))
	return ExitOK
}
