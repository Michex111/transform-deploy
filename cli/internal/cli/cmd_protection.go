package cli

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

// protectionCmd mints shareable links to protected (non-production) deployments.
func (e *Env) protectionCmd(args []string) int {
	const usage = "usage: transform protection link <host> [--hours N]"
	if len(args) == 0 || args[0] != "link" {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	fs := newFlagSet("transform protection link", e.Stderr)
	var c common
	c.register(fs)
	hours := fs.Int("hours", 24, "how long the link works (1 to 720)")
	pos, code, done := parseFlags(fs, args[1:])
	if done {
		return code
	}
	if len(pos) != 1 || *hours < 1 || *hours > 720 {
		_, _ = fmt.Fprintln(e.Stderr, usage)
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	var out struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(pos[0], "https://"), "http://"), "/")
	path := apiclient.Path("/api/v1/orgs/%s/projects/%s/protection/links", s.org, s.proj.ProjectID)
	if err := s.api.Do(ctx, http.MethodPost, path, map[string]any{"host": host, "hours": *hours}, &out); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, out)
		return ExitOK
	}
	_, _ = fmt.Fprintf(e.Stdout, "Anyone with this link can open %s until %s, without signing in:\n\n  %s\n\n", clean(host), out.ExpiresAt.Local().Format(time.RFC1123), out.URL)
	_, _ = fmt.Fprintln(e.Stdout, "Turning shareable links off in the team's Deployment Protection settings revokes every link.")
	return ExitOK
}
