package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
	"transform-deploy/cli/internal/creds"
	"transform-deploy/cli/internal/oauth"
)

// login signs in with the browser (OAuth with PKCE), or with a token read from standard input.
func (e *Env) login(args []string) int {
	fs := newFlagSet("transform login", e.Stderr)
	server := fs.String("server", "", "the control plane's address")
	noBrowser := fs.Bool("no-browser", false, "print the sign-in address instead of opening a browser")
	withToken := fs.Bool("with-token", false, "read an API key or access token from standard input (for scripts and machines without a browser)")
	var token tokenFlag
	fs.Var(&token, "token", "like --with-token (the dashboard's name for it); --token=VALUE takes the token itself")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform login [--server URL] [--no-browser | --with-token | --token[=VALUE]]")
		return ExitUsage
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := strings.TrimSpace(*server)
	if srv == "" {
		srv = strings.TrimSpace(e.Getenv("TRANSFORM_SERVER"))
	}
	st, err := e.store()
	if err != nil {
		return e.fail(err)
	}
	f, err := st.Load()
	if err != nil {
		return e.fail(err)
	}
	if srv == "" {
		srv = f.Default
	}
	if srv == "" {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform login --server https://your-control-plane")
		return ExitUsage
	}
	srv, err = normalizeServer(srv)
	if err != nil {
		return e.fail(err)
	}
	oc := &oauth.Client{HTTP: e.HTTP, Now: e.now}

	var ent *creds.Entry
	switch {
	case token.value != "":
		ent = &creds.Entry{Kind: creds.KindAPIKey, AccessToken: token.value}
	case *withToken || token.set:
		tok, err := e.readSecretLine("Paste the API key or token, then press Enter: ")
		if err != nil {
			return e.fail(err)
		}
		ent = &creds.Entry{Kind: creds.KindAPIKey, AccessToken: tok}
	default:
		if ent, err = e.browserLogin(ctx, oc, st, f, srv, *noBrowser); err != nil {
			return e.fail(err)
		}
	}

	// Check the sign-in against the server before keeping it.
	api := &apiclient.Client{Server: srv, HTTP: e.HTTP, UserAgent: e.userAgent(), Tokens: staticToken(ent.AccessToken)}
	var me Me
	if err := api.Do(ctx, http.MethodGet, "/api/v1/me", nil, &me); err != nil {
		if apiclient.IsStatus(err, http.StatusUnauthorized) {
			return e.fail(errors.New("the server did not accept that sign-in"))
		}
		return e.fail(err)
	}
	ent.User = me.User.Username
	if err := st.Update(func(f *creds.File) {
		if f.Servers == nil {
			f.Servers = map[string]*creds.Entry{}
		}
		f.Servers[srv] = ent
		f.Default = srv
		if ent.Issuer != "" && ent.ClientID != "" {
			if f.Clients == nil {
				f.Clients = map[string]string{}
			}
			f.Clients[ent.Issuer] = ent.ClientID
		}
	}); err != nil {
		return e.fail(err)
	}
	_, _ = fmt.Fprintf(e.Stdout, "Signed in to %s as %s.\n", srv, who(me))
	return ExitOK
}

type staticToken string

func (s staticToken) Token(context.Context, bool) (string, error) { return string(s), nil }

func who(me Me) string {
	if me.User.Email != nil && *me.User.Email != "" {
		return me.User.Username + " (" + *me.User.Email + ")"
	}
	return me.User.Username
}

func (e *Env) browserLogin(ctx context.Context, oc *oauth.Client, st creds.Store, f *creds.File, srv string, noBrowser bool) (*creds.Entry, error) {
	sc, err := oc.ServerConfig(ctx, srv)
	if err != nil {
		return nil, err
	}
	if err := checkIssuer(sc.Issuer); err != nil {
		return nil, err
	}
	meta, err := oc.Discover(ctx, sc.Issuer)
	if err != nil {
		return nil, err
	}
	clientID := f.Clients[sc.Issuer]
	if clientID == "" {
		if clientID, err = oc.Register(ctx, meta); err != nil {
			return nil, err
		}
		// Keep the registration even if the sign-in is abandoned: registering is rate limited.
		if err := st.Update(func(f *creds.File) {
			if f.Clients == nil {
				f.Clients = map[string]string{}
			}
			f.Clients[sc.Issuer] = clientID
		}); err != nil {
			return nil, err
		}
	}
	p, err := oauth.Begin(ctx, meta, clientID, sc)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	opened := false
	if !noBrowser && e.OpenBrowser != nil {
		opened = e.OpenBrowser(p.URL) == nil
	}
	if opened {
		_, _ = fmt.Fprintln(e.Stderr, "Opening your browser to sign in. If it does not open, go to:")
	} else {
		_, _ = fmt.Fprintln(e.Stderr, "Open this address in a browser on this machine to sign in:")
	}
	_, _ = fmt.Fprintf(e.Stderr, "\n  %s\n\nWaiting for you to finish in the browser...\n", p.URL)

	timeout := e.LoginTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	code, err := p.Wait(wctx)
	if err != nil {
		return nil, err
	}
	tok, err := oc.Exchange(ctx, meta, clientID, code, p, sc.Audience)
	if err != nil {
		return nil, fmt.Errorf("the identity provider did not accept the sign-in: %w", err)
	}
	return &creds.Entry{
		Kind: creds.KindOAuth, Issuer: sc.Issuer, ClientID: clientID,
		AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken, ExpiresAt: tok.ExpiresAt, Scope: tok.Scope,
	}, nil
}

// checkIssuer refuses an identity provider reached over plain http unless it is on this machine.
func checkIssuer(issuer string) error {
	_, err := normalizeServer(issuer)
	if err != nil {
		return fmt.Errorf("the identity provider address %q is not acceptable: %w", issuer, err)
	}
	return nil
}

// readSecretLine reads one line from standard input. It prompts only when input is a terminal-like
// stream the caller can answer; for a pipe it just reads.
func (e *Env) readSecretLine(prompt string) (string, error) {
	if e.Stdin == nil {
		return "", errors.New("no input to read from")
	}
	if prompt != "" {
		_, _ = fmt.Fprint(e.Stderr, prompt)
	}
	line, err := bufio.NewReader(e.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("nothing was entered")
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return "", errors.New("nothing was entered")
	}
	return line, nil
}

func (e *Env) logout(args []string) int {
	fs := newFlagSet("transform logout", e.Stderr)
	server := fs.String("server", "", "the control plane's address (default: the last login)")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform logout [--server URL]")
		return ExitUsage
	}
	st, err := e.store()
	if err != nil {
		return e.fail(err)
	}
	f, err := st.Load()
	if err != nil {
		return e.fail(err)
	}
	srv := strings.TrimSpace(*server)
	if srv == "" {
		srv = f.Default
	}
	if srv == "" {
		_, _ = fmt.Fprintln(e.Stdout, "You are not signed in.")
		return ExitOK
	}
	if srv, err = normalizeServer(srv); err != nil {
		return e.fail(err)
	}
	ent := f.Servers[srv]
	if ent == nil {
		_, _ = fmt.Fprintf(e.Stdout, "You are not signed in to %s.\n", srv)
		return ExitOK
	}
	// Ask the provider to forget the refresh token; the local copy goes whatever it answers.
	if ent.Kind == creds.KindOAuth && ent.RefreshToken != "" && ent.Issuer != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		oc := &oauth.Client{HTTP: e.HTTP, Now: e.now}
		if meta, err := oc.Discover(ctx, ent.Issuer); err == nil {
			_ = oc.Revoke(ctx, meta, ent.ClientID, ent.RefreshToken)
		}
		cancel()
	}
	if err := st.Update(func(f *creds.File) {
		delete(f.Servers, srv)
		if f.Default == srv {
			f.Default = ""
		}
	}); err != nil {
		return e.fail(err)
	}
	_, _ = fmt.Fprintf(e.Stdout, "Signed out of %s.\n", srv)
	return ExitOK
}

func (e *Env) whoami(args []string) int {
	fs := newFlagSet("transform whoami", e.Stderr)
	var c common
	c.register(fs)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform whoami [--server URL] [--json]")
		return ExitUsage
	}
	ctx := context.Background()
	s, err := e.openServerOnly(&c)
	if err != nil {
		return e.fail(err)
	}
	var me Me
	if err := s.api.Do(ctx, http.MethodGet, "/api/v1/me", nil, &me); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, me)
		return ExitOK
	}
	_, _ = fmt.Fprintf(e.Stdout, "%s on %s\n", who(me), s.server)
	if me.IsPlatformAdmin {
		_, _ = fmt.Fprintln(e.Stdout, "platform administrator")
	}
	var rows [][]string
	for _, m := range me.Orgs {
		rows = append(rows, []string{m.Org.Slug, m.Role, m.Org.Name})
	}
	if len(rows) > 0 {
		table(e.Stdout, []string{"ORGANIZATION", "ROLE", "NAME"}, rows)
	}
	return ExitOK
}

// openServerOnly resolves just the server (no organization), for commands that do not need one.
func (e *Env) openServerOnly(c *common) (*session, error) {
	cc := *c
	link, _ := e.loadLink()
	server := strings.TrimSpace(cc.server)
	if server == "" {
		server = strings.TrimSpace(e.Getenv("TRANSFORM_SERVER"))
	}
	if server == "" && link != nil {
		server = link.Server
	}
	if server == "" {
		st, err := e.store()
		if err != nil {
			return nil, err
		}
		f, err := st.Load()
		if err != nil {
			return nil, err
		}
		server = f.Default
	}
	if server == "" {
		return nil, errors.New("no server known: run transform login --server https://your-control-plane")
	}
	server, err := normalizeServer(server)
	if err != nil {
		return nil, err
	}
	api, err := e.client(server)
	if err != nil {
		return nil, err
	}
	return &session{env: e, server: server, api: api, json: c.json}, nil
}

// link connects this repository to a project.
func (e *Env) link(args []string) int {
	fs := newFlagSet("transform link", e.Stderr)
	var c common
	c.register(fs)
	show := fs.Bool("show", false, "print the current link and exit")
	remove := fs.Bool("remove", false, "remove this repository's link")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform link [owner/repo] [--org SLUG] [--server URL]")
		return ExitUsage
	}
	ctx := context.Background()
	if *show || *remove {
		l, err := e.loadLink()
		if err != nil {
			return e.fail(err)
		}
		if *remove {
			p, _ := e.linkPath()
			if l == nil {
				_, _ = fmt.Fprintln(e.Stdout, "This repository is not linked.")
				return ExitOK
			}
			if err := removeFile(p); err != nil {
				return e.fail(err)
			}
			_, _ = fmt.Fprintf(e.Stdout, "Unlinked from %s.\n", l.FullName)
			return ExitOK
		}
		if l == nil {
			_, _ = fmt.Fprintln(e.Stdout, "This repository is not linked; run: transform link")
			return ExitOK
		}
		if c.json {
			printJSON(e.Stdout, l)
		} else {
			_, _ = fmt.Fprintf(e.Stdout, "%s on %s, organization %s\n", l.FullName, l.Server, l.Org)
		}
		return ExitOK
	}

	full := ""
	if len(pos) == 1 {
		full = pos[0]
	} else {
		remote, err := e.git("remote", "get-url", "origin")
		if err != nil {
			return e.fail(errors.New("cannot tell which repository this is: it has no \"origin\" remote; name it: transform link owner/repo"))
		}
		var ok bool
		if full, ok = repoFromRemote(remote); !ok {
			return e.fail(fmt.Errorf("cannot make out a repository from the remote %q; name it: transform link owner/repo", redactRemote(remote)))
		}
	}
	if strings.Count(full, "/") != 1 {
		_, _ = fmt.Fprintln(e.Stderr, "usage: transform link [owner/repo]")
		return ExitUsage
	}
	s, err := e.openServerOnly(&c)
	if err != nil {
		return e.fail(err)
	}
	var me Me
	if err := s.api.Do(ctx, http.MethodGet, "/api/v1/me", nil, &me); err != nil {
		return e.fail(err)
	}
	orgs := []string{}
	for _, m := range me.Orgs {
		if c.org == "" || m.Org.Slug == c.org {
			orgs = append(orgs, m.Org.Slug)
		}
	}
	if len(orgs) == 0 {
		return e.fail(errors.New("you are not a member of that organization"))
	}
	var found []Link
	for _, slug := range orgs {
		ss := &session{env: e, server: s.server, api: s.api, org: slug}
		p, err := ss.findProject(ctx, full)
		if errors.Is(err, errNoProject) {
			continue
		}
		if err != nil {
			return e.fail(err)
		}
		found = append(found, Link{Server: s.server, Org: slug, ProjectID: p.ID, FullName: p.FullName})
	}
	switch len(found) {
	case 0:
		return e.fail(fmt.Errorf("%s is not connected to %s; connect it in the dashboard first", full, strings.Join(orgs, " or ")))
	case 1:
	default:
		var slugs []string
		for _, l := range found {
			slugs = append(slugs, l.Org)
		}
		return e.fail(fmt.Errorf("%s is connected in several organizations (%s); choose one with --org", full, strings.Join(slugs, ", ")))
	}
	if err := e.saveLink(&found[0]); err != nil {
		return e.fail(err)
	}
	if c.json {
		printJSON(e.Stdout, found[0])
	} else {
		_, _ = fmt.Fprintf(e.Stdout, "Linked to %s (organization %s) on %s.\n", found[0].FullName, found[0].Org, found[0].Server)
	}
	return ExitOK
}

// redactRemote drops credentials from a remote URL before it is shown.
func redactRemote(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if j := strings.Index(rest, "@"); j >= 0 && !strings.Contains(rest[:j], "/") {
			return u[:i+3] + rest[j+1:]
		}
	}
	return u
}

// tokenFlag is --token: alone it reads the token from standard input, like --with-token; --token=VALUE takes it.
type tokenFlag struct {
	set   bool
	value string
}

func (f *tokenFlag) String() string   { return "" }
func (f *tokenFlag) IsBoolFlag() bool { return true }
func (f *tokenFlag) Set(v string) error {
	f.set = true
	if v != "true" {
		f.value = strings.TrimSpace(v)
	}
	return nil
}
