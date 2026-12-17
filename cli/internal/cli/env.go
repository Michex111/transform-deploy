package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
	"transform-deploy/cli/internal/creds"
	"transform-deploy/cli/internal/oauth"
	"transform-deploy/cli/internal/version"
)

// Env is everything a command touches outside its own arguments, so tests can replace it.
type Env struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader
	Getenv         func(string) string
	// Dir is the working directory commands that look at a repository start from.
	Dir  string
	HTTP *http.Client
	// OpenBrowser shows a URL to the user; nil prints it only.
	OpenBrowser func(url string) error
	Now         func() time.Time
	// PollEvery is how often a command that waits asks the server (default 1.5 s).
	PollEvery time.Duration
	// LoginTimeout is how long login waits for the browser (default 5 minutes).
	LoginTimeout time.Duration
	// IsTerminal says whether there is a person to ask (default: standard input is a terminal).
	IsTerminal func() bool
	// Context, when set, ends the commands that follow something (events -f, logs -f) as Ctrl-C does.
	Context context.Context
}

// interrupt is the context of a command that runs until the user stops it.
func (e *Env) interrupt() (context.Context, context.CancelFunc) {
	parent := e.Context
	if parent == nil {
		parent = context.Background()
	}
	return signal.NotifyContext(parent, os.Interrupt)
}

// DefaultEnv is the real process.
func DefaultEnv(stdout, stderr io.Writer) *Env {
	dir, _ := os.Getwd()
	return &Env{
		Stdout: stdout, Stderr: stderr, Stdin: os.Stdin, Getenv: os.Getenv, Dir: dir,
		HTTP: NewHTTPClient(), OpenBrowser: openBrowser, Now: time.Now,
	}
}

// NewHTTPClient is the client used for every request: it never follows a redirect to another host
// (so a token cannot be sent somewhere the user did not name).
func NewHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Host != via[0].URL.Host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func (e *Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Env) pollEvery() time.Duration {
	if e.PollEvery > 0 {
		return e.PollEvery
	}
	return 1500 * time.Millisecond
}

func (e *Env) store() (creds.Store, error) {
	dir, err := creds.DefaultDir(e.Getenv)
	if err != nil {
		return creds.Store{}, err
	}
	return creds.Store{Dir: dir}, nil
}

func (e *Env) userAgent() string { return "transform-cli/" + version.Version }

func openBrowser(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u) //nolint:noctx,gosec // a URL the command built itself, for the user's browser
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u) //nolint:noctx,gosec // as above
	default:
		cmd = exec.Command("xdg-open", u) //nolint:noctx,gosec // as above
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// common holds the flags every command that talks to the server accepts.
type common struct {
	server  string
	org     string
	project string
	json    bool
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.server, "server", "", "the control plane's address (default: this repository's link, or the last login)")
	fs.StringVar(&c.org, "org", "", "organization slug (default: this repository's link)")
	fs.StringVar(&c.project, "project", "", "project as owner/repo instead of this repository's link")
	fs.BoolVar(&c.json, "json", false, "print JSON instead of text")
}

// normalizeServer checks and cleans a server address: https, or plain http only to this machine.
func normalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("no server given")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a server address", s)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%q should be just a scheme and host, like https://deploy.example.com", s)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", fmt.Errorf("%q would send your sign-in unencrypted; use https", s)
		}
	default:
		return "", fmt.Errorf("%q: the address must start with https://", s)
	}
	return u.Scheme + "://" + u.Host, nil
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// tokenSource gives the API client its bearer token, refreshing it when needed.
type tokenSource struct {
	env    *Env
	store  creds.Store
	server string
	oauth  *oauth.Client
	meta   *oauth.Metadata
	used   string // the token last handed out
}

func (t *tokenSource) Token(ctx context.Context, force bool) (string, error) {
	if tok := strings.TrimSpace(t.env.Getenv("TRANSFORM_TOKEN")); tok != "" {
		return tok, nil
	}
	f, err := t.store.Load()
	if err != nil {
		return "", err
	}
	ent := f.Servers[t.server]
	if ent == nil || ent.AccessToken == "" {
		return "", fmt.Errorf("%w to %s; run: transform login --server %s", apiclient.ErrNoLogin, t.server, t.server)
	}
	fresh := !ent.ExpiresAt.IsZero() && t.env.now().Add(30*time.Second).Before(ent.ExpiresAt)
	if ent.Kind == creds.KindAPIKey || ent.ExpiresAt.IsZero() && ent.RefreshToken == "" {
		return ent.AccessToken, nil
	}
	// Another run of the command may have refreshed already: use that unless the server refused it.
	if fresh && (!force || ent.AccessToken != t.used) {
		t.used = ent.AccessToken
		return ent.AccessToken, nil
	}
	if ent.RefreshToken == "" {
		return "", fmt.Errorf("your sign-in to %s has expired; run: transform login --server %s", t.server, t.server)
	}
	if t.meta == nil {
		if t.meta, err = t.oauth.Discover(ctx, ent.Issuer); err != nil {
			return "", err
		}
	}
	sc, err := t.oauth.ServerConfig(ctx, t.server)
	if err != nil {
		return "", err
	}
	tok, err := t.oauth.Refresh(ctx, t.meta, ent.ClientID, ent.RefreshToken, sc.Audience)
	if err != nil {
		if oauth.IsInvalidGrant(err) {
			return "", fmt.Errorf("your sign-in to %s has expired; run: transform login --server %s", t.server, t.server)
		}
		return "", err
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = ent.RefreshToken
	}
	updated := *ent
	updated.AccessToken, updated.RefreshToken, updated.ExpiresAt = tok.AccessToken, tok.RefreshToken, tok.ExpiresAt
	if err := t.store.Update(func(f *creds.File) {
		if f.Servers == nil {
			f.Servers = map[string]*creds.Entry{}
		}
		f.Servers[t.server] = &updated
	}); err != nil {
		return "", fmt.Errorf("cannot save the refreshed sign-in: %w", err)
	}
	t.used = tok.AccessToken
	return tok.AccessToken, nil
}

// client builds the API client for a server.
func (e *Env) client(server string) (*apiclient.Client, error) {
	st, err := e.store()
	if err != nil {
		return nil, err
	}
	return &apiclient.Client{
		Server: server, HTTP: e.HTTP, UserAgent: e.userAgent(),
		Tokens: &tokenSource{env: e, store: st, server: server, oauth: &oauth.Client{HTTP: e.HTTP, Now: e.now}},
	}, nil
}

// session is a command's resolved context: which server, as whom, for which organization and project.
type session struct {
	env    *Env
	server string
	api    *apiclient.Client
	org    string
	proj   *Link // nil when the command needs no project
	json   bool
}

// open works out the server (flag, TRANSFORM_SERVER, this repository's link, the last login), then the
// organization and, when needed, the project.
func (e *Env) open(ctx context.Context, c *common, needProject bool) (*session, error) {
	link, lerr := e.loadLink()
	if lerr != nil && needProject && c.project == "" {
		return nil, lerr
	}
	server := strings.TrimSpace(c.server)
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
	s := &session{env: e, server: server, api: api, json: c.json}
	if link != nil && link.Server != server {
		link = nil // it was made for another server
	}
	org := strings.TrimSpace(c.org)
	if org == "" {
		org = strings.TrimSpace(e.Getenv("TRANSFORM_ORG"))
	}
	if org == "" && link != nil {
		org = link.Org
	}
	if org == "" {
		if org, err = s.onlyOrg(ctx); err != nil {
			return nil, err
		}
	}
	s.org = org
	if !needProject {
		return s, nil
	}
	switch {
	case c.project != "":
		p, err := s.findProject(ctx, c.project)
		if err != nil {
			return nil, err
		}
		s.proj = &Link{Server: server, Org: org, ProjectID: p.ID, FullName: p.FullName}
	case link != nil && (c.org == "" || c.org == link.Org):
		s.proj = link
	default:
		return nil, errors.New("this repository is not linked to a project; run: transform link")
	}
	return s, nil
}

// onlyOrg is the organization to use when none was named: the user's only one.
func (s *session) onlyOrg(ctx context.Context) (string, error) {
	var me Me
	if err := s.api.Do(ctx, http.MethodGet, "/api/v1/me", nil, &me); err != nil {
		return "", err
	}
	switch len(me.Orgs) {
	case 0:
		return "", errors.New("you are not a member of any organization yet")
	case 1:
		return me.Orgs[0].Org.Slug, nil
	}
	var slugs []string
	for _, m := range me.Orgs {
		slugs = append(slugs, m.Org.Slug)
	}
	return "", fmt.Errorf("you belong to several organizations (%s); name one with --org", strings.Join(slugs, ", "))
}
