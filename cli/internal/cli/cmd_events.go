package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

// listFlag is a flag that may be given several times.
type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

const eventsPage = 100

// eventsCmd prints what happened to the services, and with -f keeps following.
func (e *Env) eventsCmd(args []string) int {
	const usage = "usage: transform events [service] [--env NAME] [--kind KIND]... [--since 2h] [--limit N] [--all-projects] [-f] [--json]"
	fs := newFlagSet("transform events", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment (with a service name)")
	var kinds listFlag
	fs.Var(&kinds, "kind", "only this kind of event, like deploy.failed (repeat for several)")
	since := fs.String("since", "", "only events newer than this: a span like 2h, a time (RFC 3339) or a unix time")
	limit := fs.Int("limit", 0, "how many of the latest events to show (default 30, or up to 500 with --since)")
	follow := fs.Bool("f", false, "keep following new events (Ctrl-C to stop)")
	fs.BoolVar(follow, "follow", false, "same as -f")
	allProjects := fs.Bool("all-projects", false, "the whole organization instead of this repository's project")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 || *limit < 0 || *limit > 1000 || (len(pos) == 1 && *allProjects) || (*env != "" && len(pos) == 0) {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	var cutoff time.Time
	if *since != "" {
		t, err := resolveDuration(*since, e.now())
		if err != nil {
			return e.fail(err)
		}
		cutoff = t
	}
	if *limit == 0 {
		*limit = 30
		if *since != "" {
			*limit = 500
		}
	}
	ctx, stop := e.interrupt()
	defer stop()
	s, err := e.open(ctx, &c, !*allProjects)
	if err != nil {
		return e.fail(err)
	}

	q := url.Values{}
	for _, k := range kinds {
		q.Add("kind", k)
	}
	labels := map[string]string{}
	// refresh learns the names of service environments created since the last look: a followed
	// timeline can outlive the first deployment of a service.
	refresh := func() {
		if *allProjects {
			_ = s.loadAllLabels(ctx, labels)
			return
		}
		if envs, err := s.serviceEnvs(ctx); err == nil {
			for _, se := range envs {
				labels[se.ID] = se.ServiceName + "/" + se.EnvironmentName
			}
		}
	}
	switch {
	case *allProjects:
		if err := s.loadAllLabels(ctx, labels); err != nil {
			return e.fail(err)
		}
	default:
		envs, err := s.serviceEnvs(ctx)
		if err != nil {
			return e.fail(err)
		}
		for _, se := range envs {
			labels[se.ID] = se.ServiceName + "/" + se.EnvironmentName
		}
		if len(pos) == 1 {
			se, err := pick(envs, pos[0], *env)
			if err != nil {
				return e.fail(err)
			}
			q.Set("service_env", se.ID)
		} else {
			q.Set("project", s.proj.ProjectID)
		}
	}

	page, err := s.eventPage(ctx, q, *limit, cutoff)
	if err != nil {
		return e.fail(err)
	}
	pr := &eventPrinter{env: e, labels: labels, json: c.json, refresh: refresh, asked: map[string]bool{}}
	pr.width = 12
	for _, ev := range page {
		pr.width = max(pr.width, len(pr.label(ev)))
	}
	for _, ev := range page {
		pr.print(ev)
	}
	if len(page) == 0 && !c.json && !*follow {
		_, _ = fmt.Fprintln(e.Stdout, "No events.")
	}
	if !*follow {
		return ExitOK
	}

	// Continue exactly after the newest event shown. With nothing shown and no time cut-off, nothing
	// matches yet, so from the very beginning is the same as from now; with a cut-off, older events
	// may match, so ask the server for new ones only.
	fq := url.Values{}
	for k, v := range q {
		fq[k] = v
	}
	switch {
	case len(page) > 0:
		fq.Set("after", strconv.FormatInt(page[len(page)-1].ID, 10))
	case cutoff.IsZero():
		fq.Set("after", "0")
	}
	last := int64(-1)
	if len(page) > 0 {
		last = page[len(page)-1].ID
	}
	path := apiclient.Path("/api/v1/orgs/%s/events", s.org) + "?" + fq.Encode()
	err = s.api.Events(ctx, path, apiclient.EventsOptions{
		Retry: e.pollEvery(),
		OnRetry: func(err error) {
			_, _ = fmt.Fprintf(e.Stderr, "transform: lost the connection (%s); reconnecting\n", oneLine(clean(err.Error()), 120))
		},
	}, func(se apiclient.Event) error {
		var ev Event
		if err := json.Unmarshal([]byte(se.Data), &ev); err != nil {
			return fmt.Errorf("the server sent an event that is not understood")
		}
		if ev.ID <= last {
			return nil
		}
		last = ev.ID
		pr.print(ev)
		return nil
	})
	if err != nil {
		return e.fail(err)
	}
	return ExitOK
}

// eventPage returns up to limit of the newest events (no older than cutoff, when set), oldest first.
func (s *session) eventPage(ctx context.Context, q url.Values, limit int, cutoff time.Time) ([]Event, error) {
	var out []Event
	cursor := ""
	for len(out) < limit {
		pq := url.Values{}
		for k, v := range q {
			pq[k] = v
		}
		pq.Set("limit", strconv.Itoa(min(eventsPage, limit-len(out))))
		if cursor != "" {
			pq.Set("cursor", cursor)
		}
		var list struct {
			Items      []Event `json:"items"`
			NextCursor *string `json:"next_cursor"`
		}
		if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/events", s.org)+"?"+pq.Encode(), nil, &list); err != nil {
			return nil, err
		}
		reachedCutoff := false
		for _, ev := range list.Items {
			if !cutoff.IsZero() && ev.CreatedAt.Before(cutoff) {
				reachedCutoff = true
				break
			}
			out = append(out, ev)
		}
		if reachedCutoff || list.NextCursor == nil || len(list.Items) == 0 {
			break
		}
		cursor = *list.NextCursor
	}
	// The server answers newest first; a terminal reads better with the newest last.
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// loadAllLabels names every service environment of every project of the organization.
func (s *session) loadAllLabels(ctx context.Context, labels map[string]string) error {
	var projects struct {
		Items []Project `json:"items"`
	}
	if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/projects", s.org), nil, &projects); err != nil {
		return err
	}
	for _, p := range projects.Items {
		var envs struct {
			Items []ServiceEnv `json:"items"`
		}
		if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/projects/%s/service-envs", s.org, p.ID), nil, &envs); err != nil {
			return err
		}
		for _, se := range envs.Items {
			labels[se.ID] = p.FullName + " " + se.ServiceName + "/" + se.EnvironmentName
		}
	}
	return nil
}

// eventPrinter writes one line per event.
type eventPrinter struct {
	env     *Env
	labels  map[string]string
	json    bool
	width   int
	refresh func()          // looks for names of service environments not known yet
	asked   map[string]bool // the ids refresh was already tried for
}

func (p *eventPrinter) label(ev Event) string {
	if ev.ServiceEnvID != nil {
		id := *ev.ServiceEnvID
		if _, ok := p.labels[id]; !ok && p.refresh != nil && !p.asked[id] {
			p.asked[id] = true
			p.refresh()
		}
		if l, ok := p.labels[id]; ok {
			return l
		}
		return short8(id)
	}
	return "(organization)"
}

func (p *eventPrinter) print(ev Event) {
	if p.json {
		b, _ := json.Marshal(ev)
		_, _ = fmt.Fprintf(p.env.Stdout, "%s\n", b)
		return
	}
	label := clean(p.label(ev))
	p.width = max(p.width, len(label))
	_, _ = fmt.Fprintf(p.env.Stdout, "%-19s  %-*s  %-18s  %s\n",
		stamp(p.env.now(), ev.CreatedAt), p.width, label, clean(ev.Kind), describeEvent(ev))
}

// describeEvent is the one-line account of an event. Anything that came from a build or a
// container went through the server's redaction already, and is cleaned of control sequences here.
func describeEvent(ev Event) string {
	str := func(k string) string {
		v, _ := ev.Payload[k].(string)
		return v
	}
	switch {
	case ev.Kind == "org.plan_changed":
		return clean(str("from")) + " -> " + clean(str("to"))
	case ev.Kind == "settings.changed":
		var parts []string
		for _, k := range []struct{ field, verb string }{{"set", "changed"}, {"unset", "restored"}} {
			if names, _ := ev.Payload[k.field].([]any); len(names) > 0 {
				var ns []string
				for _, n := range names {
					ns = append(ns, clean(fmt.Sprint(n)))
				}
				parts = append(parts, k.verb+" "+strings.Join(ns, ", "))
			}
		}
		return strings.Join(parts, "; ")
	case strings.HasPrefix(ev.Kind, "instance."):
		// What happened to the running container: the server's own sentence, and how many more of
		// the same kind it left out because they came too fast.
		out := oneLine(clean(str("message")), 120)
		if n, _ := ev.Payload["suppressed"].(float64); n >= 1 {
			out += fmt.Sprintf(" (and %d more left out)", int64(n))
		}
		return out
	case ev.Kind == "disk.nearly_full" || ev.Kind == "disk.full":
		used, _ := ev.Payload["used_bytes"].(float64)
		size, _ := ev.Payload["size_bytes"].(float64)
		return fmt.Sprintf("the disk holds %s of %s", memory(int64(used)), memory(int64(size)))
	case ev.Kind == "disk.host_unavailable":
		return oneLine(clean(str("reason")), 160)
	case ev.Kind == "disk.removed":
		size, _ := ev.Payload["size_bytes"].(float64)
		return "the data of a " + memory(int64(size)) + " disk was deleted from its host"
	case ev.Kind == "shell.opened":
		return fmt.Sprintf("a shell was opened in instance %v", ev.Payload["instance"])
	case ev.Kind == "shell.closed":
		out := fmt.Sprintf("the shell in instance %v ended after %v s (%s)", ev.Payload["instance"], ev.Payload["seconds"], clean(strings.ReplaceAll(str("reason"), "_", " ")))
		if code, ok := ev.Payload["exit_code"].(float64); ok {
			out += fmt.Sprintf(", exit status %d", int64(code))
		}
		return out
	case strings.HasPrefix(ev.Kind, "deploy."):
		out := ""
		if id := str("deployment_id"); id != "" {
			out = "deployment " + short8(id)
		}
		if m := oneLine(clean(str("message")), 120); m != "" {
			if out != "" {
				out += ": "
			}
			out += m
		}
		return out
	}
	if len(ev.Payload) == 0 {
		return ""
	}
	b, _ := json.Marshal(ev.Payload)
	return oneLine(clean(string(b)), 160)
}
