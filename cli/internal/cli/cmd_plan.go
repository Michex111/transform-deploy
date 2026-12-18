package cli

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

// planCmd shows what the organization's plan includes, or changes the plan.
func (e *Env) planCmd(args []string) int {
	const usage = "usage: transform plan [--all] [--json]   |   transform plan set <plan> [--org SLUG]"
	set := len(args) > 0 && args[0] == "set"
	if set {
		args = args[1:]
	}
	fs := newFlagSet("transform plan", e.Stderr)
	var c common
	c.register(fs)
	all := fs.Bool("all", false, "compare every plan")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if (set && (len(pos) != 1 || *all)) || (!set && len(pos) != 0) {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, false)
	if err != nil {
		return e.fail(err)
	}
	path := apiclient.Path("/api/v1/orgs/%s/plan", s.org)
	var st PlanState
	if set {
		if err := s.api.Do(ctx, http.MethodPut, path, map[string]string{"plan": pos[0]}, &st); err != nil {
			if apiclient.IsStatus(err, http.StatusForbidden) {
				return e.fail(fmt.Errorf("only platform administrators can change a plan (%w)", err))
			}
			return e.fail(err)
		}
		if c.json {
			printJSON(e.Stdout, st)
			return ExitOK
		}
		_, _ = fmt.Fprintf(e.Stdout, "Organization %s is now on the %s plan.\n", s.org, st.Plan.Name)
		return ExitOK
	}
	if err := s.api.Do(ctx, http.MethodGet, path, nil, &st); err != nil {
		return e.fail(err)
	}
	var plans struct {
		Items []Plan `json:"items"`
	}
	if *all {
		if err := s.api.Do(ctx, http.MethodGet, "/api/v1/plans", nil, &plans); err != nil {
			return e.fail(err)
		}
		sort.SliceStable(plans.Items, func(i, j int) bool { return plans.Items[i].Rank < plans.Items[j].Rank })
	}
	if c.json {
		if *all {
			printJSON(e.Stdout, map[string]any{"current": st, "plans": plans.Items})
		} else {
			printJSON(e.Stdout, st)
		}
		return ExitOK
	}
	if *all {
		e.printPlanTable(s.org, st.Plan.ID, plans.Items)
		return ExitOK
	}
	e.printPlan(s.org, st)
	return ExitOK
}

func (e *Env) printPlan(org string, st PlanState) {
	l := st.Plan.Limits
	_, _ = fmt.Fprintf(e.Stdout, "Organization %s is on the %s plan.\n\n", org, st.Plan.Name)
	table(e.Stdout, []string{"LIMIT", "VALUE"}, [][]string{
		{"services", count(l.MaxServices)},
		{"instances per service", count(l.MaxInstances)},
		{"concurrent builds", count(l.ConcurrentBuilds)},
		{"builds per day", count(l.BuildsPerDay)},
		{"custom domains", count(l.MaxDomains)},
		{"requests per second", rate(l.EdgeRequestsPerSec)},
		{"disk", diskLimit(l.DiskMaxGB)},
		{"log retention", days(l.LogRetentionDays)},
		{"metrics retention", days(l.MetricsRetentionDays)},
		{"event and deploy history", keepDays(l.EventRetentionDays)},
	})
	_, _ = fmt.Fprintln(e.Stdout)
	var feats [][]string
	names := make([]string, 0, len(st.Features))
	for k := range st.Features {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		feats = append(feats, []string{k, yesNo(st.Features[k])})
	}
	table(e.Stdout, []string{"FEATURE", "INCLUDED"}, feats)
	_, _ = fmt.Fprintln(e.Stdout)
	var sizes [][]string
	for _, t := range st.InstanceTypes {
		sizes = append(sizes, []string{t.ID, strconv.FormatFloat(t.CPU, 'f', -1, 64) + " CPU", memory(t.MemoryBytes)})
	}
	table(e.Stdout, []string{"SIZE", "CPU", "MEMORY"}, sizes)
}

func (e *Env) printPlanTable(org, current string, plans []Plan) {
	var rows [][]string
	for _, p := range plans {
		l := p.Limits
		mark := ""
		if p.ID == current {
			mark = "*"
		}
		rows = append(rows, []string{p.ID + mark, count(l.MaxServices), count(l.MaxInstances), strings.Join(l.InstanceTypes, ","), yesNo(l.Shell),
			diskLimit(l.DiskMaxGB), days(l.LogRetentionDays), days(l.MetricsRetentionDays), count(l.ConcurrentBuilds)})
	}
	table(e.Stdout, []string{"PLAN", "SERVICES", "INSTANCES", "SIZES", "SHELL", "DISK", "LOGS", "METRICS", "BUILDS"}, rows)
	_, _ = fmt.Fprintf(e.Stdout, "\n* the plan of organization %s\n", org)
}

// count prints a limit; -1 is the server's "unlimited".
func count(n int) string {
	if n < 0 {
		return "unlimited"
	}
	return strconv.Itoa(n)
}

func diskLimit(gb int) string {
	switch {
	case gb < 0:
		return "unlimited"
	case gb == 0:
		return "none"
	}
	return fmt.Sprintf("up to %d GB", gb)
}

func days(n int) string {
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func memory(b int64) string {
	switch {
	case b >= 1<<30 && b%(1<<30) == 0:
		return fmt.Sprintf("%d GiB", b>>30)
	case b >= 1<<20:
		return fmt.Sprintf("%d MiB", b>>20)
	}
	return fmt.Sprintf("%d B", b)
}

// rate is a requests-a-second limit, where 0 (a plan that has none) and -1 both mean no limit.
func rate(n int) string {
	if n <= 0 {
		return "unlimited"
	}
	return strconv.Itoa(n)
}

// keepDays is a retention where 0 (a plan that says nothing) and -1 both keep everything.
func keepDays(n int) string {
	if n <= 0 {
		return "unlimited"
	}
	return days(n)
}
