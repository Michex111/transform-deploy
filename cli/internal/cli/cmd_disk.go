package cli

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

func (s *session) diskState(ctx context.Context, se ServiceEnv) (*DiskState, error) {
	var st DiskState
	err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/service-envs/%s/disk", s.org, se.ID), nil, &st)
	return &st, err
}

// diskCmd shows a service's disk, or attaches, resizes or detaches it.
func (e *Env) diskCmd(args []string) int {
	const usage = `usage: transform disk <service> [--env NAME] [--json]
       transform disk attach <service> <mount-path> <size>   (for example: transform disk attach api /data 10Gi)
       transform disk resize <service> <size>                 (a disk can grow, never shrink)
       transform disk detach <service> [--delete] [--yes]     (the data is kept for a while; --delete removes it now)`
	verb := "show"
	if len(args) > 0 {
		switch args[0] {
		case "attach", "resize", "detach":
			verb, args = args[0], args[1:]
		}
	}
	fs := newFlagSet("transform disk", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	wait := fs.Bool("wait", true, "wait for the redeploy that attaches, resizes or detaches the disk")
	timeout := fs.Duration("timeout", 30*time.Minute, "how long to wait")
	yes := fs.Bool("yes", false, "do not ask for confirmation (detach)")
	del := fs.Bool("delete", false, "also delete the data now instead of keeping it for the retention period (detach)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	want := map[string]int{"show": 1, "attach": 3, "resize": 2, "detach": 1}[verb]
	if len(pos) != want {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	s, se, err := e.openService(ctx, &c, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	if se.ServiceType == "static" {
		return e.fail(fmt.Errorf("%s is a static site: it has no process to give a disk to", se.ServiceName))
	}
	st, err := s.diskState(ctx, se)
	if err != nil {
		return e.fail(err)
	}
	settings := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/settings", s.org, se.ID)
	switch verb {
	case "show":
		if c.json {
			printJSON(e.Stdout, st)
			return ExitOK
		}
		e.printDisk(se, st)
		return ExitOK
	case "attach":
		if st.Attached {
			return e.fail(fmt.Errorf("%s already has a disk (%s at %s); to change its size: transform disk resize %s SIZE", se.ServiceName, sizeOf(st.SizeBytes), clean(strOf(st.MountPath)), se.ServiceName))
		}
		return e.patchSettings(ctx, s, &c, se, settings, map[string]string{"run.disk.mount_path": pos[1], "run.disk.size": pos[2]}, nil, *wait)
	case "resize":
		if !st.Attached {
			return e.fail(fmt.Errorf("%s has no disk; attach one with: transform disk attach %s /data %s", se.ServiceName, se.ServiceName, pos[1]))
		}
		return e.patchSettings(ctx, s, &c, se, settings, map[string]string{"run.disk.size": pos[1]}, nil, *wait)
	}

	// detach
	if !st.Attached && (st.Status == nil || !*del) {
		if st.Status == nil {
			return e.fail(fmt.Errorf("%s has no disk", se.ServiceName))
		}
		_, _ = fmt.Fprintf(e.Stdout, "%s has no disk attached; its data is still kept (see: transform disk %s). To delete it now: transform disk detach %s --delete\n", clean(se.ServiceName), clean(se.ServiceName), clean(se.ServiceName))
		return ExitOK
	}
	if st.Attached && st.Origin != nil && *st.Origin == "transform.yaml" {
		return e.fail(fmt.Errorf("the disk is declared in transform.yaml: remove run.disk from the file and push to detach it"))
	}
	prompt := fmt.Sprintf("Detach the disk of %s? The service restarts without it; its data is kept for a while and comes back if you attach again", clean(se.ServiceName))
	if *del {
		prompt = fmt.Sprintf("Detach the disk of %s and DELETE ITS DATA? This cannot be undone", clean(se.ServiceName))
	}
	if err := e.confirm(prompt, *yes); err != nil {
		return e.fail(err)
	}
	if st.Attached {
		if code := e.patchSettings(ctx, s, &c, se, settings, nil, []string{"run.disk.mount_path", "run.disk.size"}, *wait); code != ExitOK {
			return code
		}
	}
	if !*del {
		return ExitOK
	}
	var after DiskState
	if err := s.api.Do(ctx, http.MethodDelete, apiclient.Path("/api/v1/orgs/%s/service-envs/%s/disk", s.org, se.ID), nil, &after); err != nil {
		return e.fail(err)
	}
	if !c.json {
		_, _ = fmt.Fprintln(e.Stdout, "The data is being deleted from its host.")
	}
	return ExitOK
}

func strOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func sizeOf(p *int64) string {
	if p == nil {
		return "-"
	}
	return memory(*p)
}

func (e *Env) printDisk(se ServiceEnv, st *DiskState) {
	out := e.Stdout
	_, _ = fmt.Fprintf(out, "%s (%s)\n\n", clean(se.ServiceName), clean(se.EnvironmentName))
	if !st.Attached && st.Status == nil {
		_, _ = fmt.Fprintf(out, "No disk. Its files vanish with the container.\nAttach one with: transform disk attach %s /data 10Gi\n", clean(se.ServiceName))
		return
	}
	state := "attached"
	if !st.Attached {
		state = "detached"
	}
	rows := [][]string{
		{"State", state},
		{"Mount path", dash(clean(strOf(st.MountPath)))},
		{"Size", sizeOf(st.SizeBytes)},
	}
	if st.UsedBytes != nil {
		used := memory(*st.UsedBytes)
		if st.SizeBytes != nil && *st.SizeBytes > 0 {
			used += fmt.Sprintf(" (%d%%)", *st.UsedBytes*100 / *st.SizeBytes)
		}
		if st.UsedAt != nil {
			used += ", measured " + ago(e.now(), *st.UsedAt)
		}
		rows = append(rows, []string{"Used", used})
	} else {
		rows = append(rows, []string{"Used", "not measured yet"})
	}
	rows = append(rows, []string{"Host", dash(clean(strOf(st.Host)))})
	if st.Origin != nil {
		rows = append(rows, []string{"Set by", clean(*st.Origin)})
	}
	rows = append(rows, []string{"Storage", fmt.Sprintf("%s volume, %s limit", clean(st.Driver), clean(st.Limit))})
	table(out, nil, rows)
	if st.Warning != nil {
		msg := "The disk is nearly full (over 80%)."
		if *st.Warning == "full" {
			msg = "The disk is full."
		}
		_, _ = fmt.Fprintf(out, "\n%s Make it larger with: transform disk resize %s SIZE\n", msg, clean(se.ServiceName))
	}
	if st.Attached {
		_, _ = fmt.Fprintln(out, "\nThe service runs on the host that holds the disk, and cannot move to another while it has one.")
	}
	if st.DeleteAfter != nil {
		_, _ = fmt.Fprintf(out, "\nThe data is kept until %s (%s), then deleted. To keep it, attach the disk again: transform disk attach %s %s %s\n",
			st.DeleteAfter.UTC().Format("2006-01-02 15:04 UTC"), until(e.now(), *st.DeleteAfter), clean(se.ServiceName), clean(dash(strOf(st.MountPath))), sizeOf(st.SizeBytes))
	}
	if st.Status != nil && *st.Status == "removing" {
		_, _ = fmt.Fprintln(out, "\nThe data is being deleted from its host.")
	}
}

// until says how long from now: "in 6d 23h", "in 40m", or "now" when it has passed.
func until(now, t time.Time) string {
	d := t.Sub(now)
	switch {
	case d <= 0:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("in %dh", int(d.Hours()))
	}
	return fmt.Sprintf("in %dd %dh", int(d.Hours()/24), int(d.Hours())%24)
}
