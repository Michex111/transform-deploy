package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode/utf8"

	"transform-deploy/cli/internal/apiclient"
)

// logs prints what a service's container wrote, or the log of one of its builds. Hosts that ship their
// logs have them stored, so history can be searched and ranged; the rest are read live.
func (e *Env) logs(args []string) int {
	fs := newFlagSet("transform logs", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	follow := fs.Bool("f", false, "keep following new output (Ctrl-C to stop)")
	fs.BoolVar(follow, "follow", false, "same as -f")
	tail := fs.Int("tail", 100, "how many of the latest lines to start with (0 for every match); default 100, or every match when --since, --until, --grep and the like narrow it")
	since := fs.String("since", "", "only output from then on: a span back like 10m or 2h, an RFC 3339 time, or a unix time")
	until := fs.String("until", "", "only output before then (stored logs); same forms as --since")
	grep := fs.String("grep", "", "only lines containing this text, ignoring case (stored logs)")
	stream := fs.String("stream", "", "only stdout or stderr (stored logs)")
	instance := fs.Int("instance", -1, "only this instance, from 0 (stored logs)")
	deploy := fs.String("deploy", "", "only what was written while this deployment was the newest (stored logs)")
	live := fs.Bool("live", false, "read from the running container instead of the stored history")
	buildLog := fs.Bool("build", false, "show the latest build's log instead of the running service's output")
	buildID := fs.String("build-id", "", "show this build's log")
	raw := fs.Bool("raw", false, "do not strip terminal control sequences from the output")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	tailSet := false
	fs.Visit(func(f *flag.Flag) { tailSet = tailSet || f.Name == "tail" })
	usage := func(why string) int {
		if why != "" {
			_, _ = fmt.Fprintf(e.Stderr, "transform: %s\n", why)
		}
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform logs <service> [-f] [--tail N] [--since 2h] [--until 1h] [--grep TEXT] [--stream stdout|stderr] [--instance N] [--deploy ID] [--build | --build-id ID] [--env NAME]")
		return ExitUsage
	}
	if len(pos) != 1 || *tail < 0 {
		return usage("")
	}
	if *stream != "" && *stream != "stdout" && *stream != "stderr" {
		return usage("--stream is stdout or stderr")
	}
	if utf8.RuneCountInString(*grep) > 200 {
		return usage("--grep is at most 200 characters")
	}
	now := e.now()
	var sinceAt, untilAt time.Time
	var err error
	if *since != "" {
		if sinceAt, err = resolveDuration(*since, now); err != nil {
			return usage("--since: " + err.Error())
		}
	}
	if *until != "" {
		if untilAt, err = resolveDuration(*until, now); err != nil {
			return usage("--until: " + err.Error())
		}
		if !sinceAt.IsZero() && !untilAt.After(sinceAt) {
			return usage("--until is not after --since")
		}
	}
	narrowed := *until != "" || *grep != "" || *stream != "" || *instance >= 0 || *deploy != ""
	if *live && narrowed {
		return usage("--live cannot search or filter: leave out --live to use the stored history")
	}
	ctx, stop := e.interrupt()
	defer stop()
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
	show := clean
	if *raw {
		show = func(s string) string { return s }
	}
	if *buildLog || *buildID != "" {
		return e.buildLogs(ctx, s, se, *buildID, *follow, show, c.json)
	}

	q := url.Values{}
	switch {
	case tailSet:
		q.Set("tail", strconv.Itoa(*tail))
	case !narrowed && sinceAt.IsZero():
		q.Set("tail", "100")
	}
	if *follow {
		q.Set("follow", "true")
	}
	if !sinceAt.IsZero() {
		q.Set("since", strconv.FormatInt(sinceAt.Unix(), 10))
	}
	if !untilAt.IsZero() {
		q.Set("until", strconv.FormatInt(untilAt.Unix(), 10))
	}
	if *grep != "" {
		q.Set("q", *grep)
	}
	if *stream != "" {
		q.Set("stream", *stream)
	}
	if *instance >= 0 {
		q.Set("instance", strconv.Itoa(*instance))
	}
	if *deploy != "" {
		q.Set("deployment_id", *deploy)
	}
	if *live {
		q.Set("source", "live")
	}
	base := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/logs", s.org, se.ID)
	status := ExitOK
	// A stored answer may end with a place to continue from; the next request picks up there.
	for pages := 0; ; pages++ {
		next := ""
		path := base + "?" + q.Encode()
		err = s.api.Lines(ctx, path, func(line []byte) error {
			var l struct {
				TS      string `json:"ts"`
				Stream  string `json:"stream"`
				Data    string `json:"data"`
				Done    bool   `json:"done"`
				OK      bool   `json:"ok"`
				Next    string `json:"next"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(line, &l); err != nil {
				return errors.New("the server sent a log line that is not understood")
			}
			if l.Done && l.Next != "" {
				next = l.Next
				return nil // the end of a page, not of the output
			}
			if c.json {
				_, _ = fmt.Fprintf(e.Stdout, "%s\n", line)
				return nil
			}
			if l.Done {
				if !l.OK {
					_, _ = fmt.Fprintf(e.Stderr, "transform: the log stream ended: %s\n", oneLine(l.Message, 200))
					status = ExitFailure
				}
				return nil
			}
			// stderr is the program's own; the platform's notes go there too, so a pipe holds only what the program printed.
			w := io.Writer(e.Stdout)
			if l.Stream == "stderr" || l.Stream == "system" {
				w = e.Stderr
			}
			_, _ = io.WriteString(w, show(l.Data))
			return nil
		})
		if err != nil {
			return e.fail(err)
		}
		if next == "" || pages > 100000 {
			return status
		}
		q.Set("cursor", next)
	}
}

func (e *Env) buildLogs(ctx context.Context, s *session, se ServiceEnv, id string, follow bool, show func(string) string, asJSON bool) int {
	if id == "" {
		var out struct {
			Items []Build `json:"items"`
		}
		if err := s.api.Do(ctx, http.MethodGet, apiclient.Path("/api/v1/orgs/%s/services/%s/builds", s.org, se.ServiceID)+"?limit=1", nil, &out); err != nil {
			return e.fail(err)
		}
		if len(out.Items) == 0 {
			return e.fail(errors.New("this service has not been built yet"))
		}
		id = out.Items[0].ID
		if !asJSON {
			_, _ = fmt.Fprintf(e.Stderr, "build %s (%s, %s)\n", short8(id), out.Items[0].Status, short7(out.Items[0].SHA))
		}
	}
	path := apiclient.Path("/api/v1/orgs/%s/builds/%s/logs", s.org, id)
	if follow {
		path += "?follow=true"
	}
	err := s.api.Lines(ctx, path, func(line []byte) error {
		if asJSON {
			_, _ = fmt.Fprintf(e.Stdout, "%s\n", line)
			return nil
		}
		var l struct {
			Stream string `json:"stream"`
			Line   string `json:"line"`
		}
		if err := json.Unmarshal(line, &l); err != nil {
			return errors.New("the server sent a log line that is not understood")
		}
		w := io.Writer(e.Stdout)
		if l.Stream == "stderr" {
			w = e.Stderr
		}
		_, _ = io.WriteString(w, show(l.Line)+"\n")
		return nil
	})
	if err != nil {
		return e.fail(err)
	}
	return ExitOK
}
