package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"

	"transform-deploy/cli/internal/apiclient"
)

// logs prints what a service's container wrote, or the log of one of its builds.
func (e *Env) logs(args []string) int {
	fs := newFlagSet("transform logs", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	follow := fs.Bool("f", false, "keep following new output (Ctrl-C to stop)")
	fs.BoolVar(follow, "follow", false, "same as -f")
	tail := fs.Int("tail", 100, "how many of the latest lines to start with (0 for everything kept)")
	since := fs.Duration("since", 0, "only output newer than this long ago, like 10m")
	buildLog := fs.Bool("build", false, "show the latest build's log instead of the running service's output")
	buildID := fs.String("build-id", "", "show this build's log")
	raw := fs.Bool("raw", false, "do not strip terminal control sequences from the output")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 || *tail < 0 || *since < 0 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform logs <service> [-f] [--tail N] [--since 10m] [--build | --build-id ID] [--env NAME]")
		return ExitUsage
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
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

	q := url.Values{"tail": {strconv.Itoa(*tail)}}
	if *follow {
		q.Set("follow", "true")
	}
	if *since > 0 {
		q.Set("since", strconv.FormatInt(e.now().Add(-*since).Unix(), 10))
	}
	path := apiclient.Path("/api/v1/orgs/%s/service-envs/%s/logs", s.org, se.ID) + "?" + q.Encode()
	status := ExitOK
	err = s.api.Lines(ctx, path, func(line []byte) error {
		var l struct {
			TS      string `json:"ts"`
			Stream  string `json:"stream"`
			Data    string `json:"data"`
			Done    bool   `json:"done"`
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(line, &l); err != nil {
			return errors.New("the server sent a log line that is not understood")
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
		w := io.Writer(e.Stdout)
		if l.Stream == "stderr" {
			w = e.Stderr
		}
		_, _ = io.WriteString(w, show(l.Data))
		return nil
	})
	if err != nil {
		return e.fail(err)
	}
	return status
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
