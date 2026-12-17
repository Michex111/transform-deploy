// Package githubauth handles the browser flows that involve a GitHub account:
// signing in with GitHub, linking GitHub to an existing account, and installing
// the GitHub App for an organization.
//
// All three share one callback URL (/auth/github/callback). What a callback is
// for, and which browser started it, is carried by a sealed, short-lived,
// single-use cookie, so a callback only completes in the browser that began it.
//
// GitHub user tokens are used once to learn who the user is and which
// installations they may access, and are then dropped. They are never stored or
// logged.
package githubauth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Purposes of a GitHub round trip.
const (
	purposeLogin   = "login"
	purposeLink    = "link"
	purposeInstall = "install"
)

// Flows serves the GitHub account routes.
type Flows struct {
	Provider    gitprovider.Provider
	Store       *store.Store
	Sessions    *auth.Sessions
	Secret      []byte
	CallbackURL string // https://<public>/auth/github/callback
	StateTTL    time.Duration
	Secure      bool
	Log         *slog.Logger
	Now         func() time.Time
}

const (
	stateCookie   = "cp_gh_state"
	pendingCookie = "cp_gh_pending"
)

type state struct {
	Purpose  string    `json:"p"`
	State    string    `json:"s"`
	UserID   uuid.UUID `json:"u"` // the signed-in user who started a link or install
	OrgID    uuid.UUID `json:"o"`
	ReturnTo string    `json:"r"`
	Expires  int64     `json:"e"`
}

// pending remembers a GitHub identity that proved itself but has no account yet,
// while the browser signs in through transform-identity.
type pending struct {
	GitHubID int64  `json:"g"`
	Login    string `json:"l"`
	ReturnTo string `json:"r"`
	Expires  int64  `json:"e"`
}

func (f *Flows) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *Flows) sealer(purpose string) auth.Sealer {
	return auth.Sealer{Secret: f.Secret, Purpose: purpose}
}

func (f *Flows) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the https public URL; plain http is allowed only in development
		Name: name, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: f.Secure, SameSite: http.SameSiteLaxMode, // Lax: it must survive the redirect back from GitHub
	})
}

func random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// signedIn returns the user behind the session cookie, or nil.
func (f *Flows) signedIn(r *http.Request) *auth.Principal {
	c, err := r.Cookie(f.Sessions.CookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	p, err := f.Sessions.Lookup(r.Context(), c.Value)
	if err != nil {
		return nil
	}
	u, err := f.Store.GetUser(r.Context(), p.UserID)
	if err != nil || u.DisabledAt != nil {
		return nil
	}
	return p
}

// needLogin sends an anonymous browser through sign-in and back to where it was going.
func (f *Flows) needLogin(w http.ResponseWriter, r *http.Request) {
	back := r.URL.Path
	if r.URL.RawQuery != "" {
		back += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, "/auth/login?return_to="+url.QueryEscape(auth.SafeReturnTo(back)), http.StatusFound)
}

func (f *Flows) begin(w http.ResponseWriter, r *http.Request, st state, redirect func(state string) string) {
	st.State = random(24)
	st.Expires = f.now().Add(f.StateTTL).Unix()
	sealed, err := f.sealer(stateCookie).Seal(st)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	f.setCookie(w, stateCookie, sealed, int(f.StateTTL.Seconds()))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, redirect(st.State), http.StatusFound)
}

// Login handles GET /auth/github/login[?return_to=/path]: sign in with GitHub.
func (f *Flows) Login(w http.ResponseWriter, r *http.Request) {
	f.begin(w, r, state{Purpose: purposeLogin, ReturnTo: auth.SafeReturnTo(r.URL.Query().Get("return_to"))},
		func(s string) string { return f.Provider.AuthorizeURL(s, f.CallbackURL) })
}

// Link handles GET /auth/github/link[?return_to=/path]: attach a GitHub account to the signed-in user.
func (f *Flows) Link(w http.ResponseWriter, r *http.Request) {
	p := f.signedIn(r)
	if p == nil {
		f.needLogin(w, r)
		return
	}
	f.begin(w, r, state{Purpose: purposeLink, UserID: p.UserID, ReturnTo: auth.SafeReturnTo(r.URL.Query().Get("return_to"))},
		func(s string) string { return f.Provider.AuthorizeURL(s, f.CallbackURL) })
}

// Install handles GET /auth/github/install?org=<slug>[&return_to=/path]: install the
// GitHub App for an organization the user administers.
func (f *Flows) Install(w http.ResponseWriter, r *http.Request) {
	p := f.signedIn(r)
	if p == nil {
		f.needLogin(w, r)
		return
	}
	org, err := f.Store.GetOrgBySlug(r.Context(), r.URL.Query().Get("org"))
	if err == nil && !f.canConnect(r.Context(), org.ID, p.UserID) {
		err = store.ErrNotFound // like everywhere else: a stranger learns nothing about the organization
	}
	if err != nil {
		http.Error(w, "organization not found", http.StatusNotFound)
		return
	}
	f.begin(w, r, state{Purpose: purposeInstall, UserID: p.UserID, OrgID: org.ID, ReturnTo: auth.SafeReturnTo(r.URL.Query().Get("return_to"))},
		f.Provider.InstallURL)
}

func (f *Flows) canConnect(ctx context.Context, orgID, userID uuid.UUID) bool {
	role, err := f.Store.GetMemberRole(ctx, db.GetMemberRoleParams{OrgID: orgID, UserID: userID})
	if err != nil {
		return false
	}
	return auth.Role(role).AtLeast(auth.RoleAdmin)
}

// Callback handles GET /auth/github/callback for every purpose.
func (f *Flows) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	f.setCookie(w, stateCookie, "", -1) // single use, whatever happens next

	c, err := r.Cookie(stateCookie)
	if err != nil {
		f.fail(w, r, "", "no GitHub flow in progress", "failed")
		return
	}
	var st state
	if err := f.sealer(stateCookie).Open(c.Value, &st); err != nil || f.now().Unix() > st.Expires {
		f.fail(w, r, "", "GitHub flow state invalid or expired", "failed")
		return
	}
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(st.State)) != 1 {
		f.fail(w, r, st.Purpose, "state mismatch", "failed")
		return
	}
	if e := q.Get("error"); e != "" {
		code := "failed"
		if e == "access_denied" {
			code = "access_denied"
		}
		f.fail(w, r, st.Purpose, "GitHub returned an error: "+e, code)
		return
	}
	// Linking and installing act on the account that started them. If the browser
	// signed in as someone else in between, stop.
	if st.Purpose != purposeLogin {
		if p := f.signedIn(r); p == nil || p.UserID != st.UserID {
			f.fail(w, r, st.Purpose, "session changed during the GitHub flow", "failed")
			return
		}
	}
	var installationID int64
	if st.Purpose == purposeInstall {
		installationID, _ = strconv.ParseInt(q.Get("installation_id"), 10, 64)
		if installationID <= 0 {
			// An organization owner has to approve the installation first.
			f.fail(w, r, st.Purpose, "no installation id (awaiting approval?)", "install_pending")
			return
		}
	}
	code := q.Get("code")
	if code == "" || len(code) > 2048 {
		f.fail(w, r, st.Purpose, "missing code", "failed")
		return
	}
	token, err := f.Provider.ExchangeCode(r.Context(), code, f.CallbackURL)
	if err != nil {
		f.fail(w, r, st.Purpose, "code exchange failed", "failed")
		return
	}
	gh, err := f.Provider.User(r.Context(), token)
	if err != nil || gh.ID <= 0 {
		f.fail(w, r, st.Purpose, "could not read the GitHub account", "failed")
		return
	}

	switch st.Purpose {
	case purposeLogin:
		f.finishLogin(w, r, st, gh)
	case purposeLink:
		f.finishLink(w, r, st, gh)
	case purposeInstall:
		f.finishInstall(w, r, st, gh, token, installationID)
	default:
		f.fail(w, r, st.Purpose, "unknown purpose", "failed")
	}
}

func (f *Flows) finishLogin(w http.ResponseWriter, r *http.Request, st state, gh gitprovider.User) {
	u, err := f.Store.GetUserByGitHubID(r.Context(), &gh.ID)
	if err != nil {
		if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			f.Log.ErrorContext(r.Context(), "github login: lookup", "err", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		// Not linked to any account yet. Every account is a transform identity, so
		// sign in (or register) there first and link when that completes.
		sealed, err := f.sealer(pendingCookie).Seal(pending{
			GitHubID: gh.ID, Login: gh.Login, ReturnTo: st.ReturnTo, Expires: f.now().Add(f.StateTTL).Unix()})
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		f.setCookie(w, pendingCookie, sealed, int(f.StateTTL.Seconds()))
		http.Redirect(w, r, "/auth/login?return_to="+url.QueryEscape("/auth/github/complete"), http.StatusFound)
		return
	}
	if u.DisabledAt != nil {
		f.fail(w, r, st.Purpose, "account disabled", "access_denied")
		return
	}
	_, _ = f.Store.LinkGitHubAccount(r.Context(), db.LinkGitHubAccountParams{ID: u.ID, GithubUserID: &gh.ID, GithubLogin: &gh.Login}) // keep the login name fresh
	token, expires, err := f.Sessions.Create(r.Context(), u.ID, r.UserAgent())
	if err != nil {
		f.Log.ErrorContext(r.Context(), "github login: create session", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	f.Sessions.SetCookie(w, token, expires)
	http.Redirect(w, r, st.ReturnTo, http.StatusFound)
}

// Complete handles GET /auth/github/complete: the browser signed in through
// identity after "sign in with GitHub" found no account, so link it now.
func (f *Flows) Complete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c, err := r.Cookie(pendingCookie)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	f.setCookie(w, pendingCookie, "", -1)
	p := f.signedIn(r)
	if p == nil {
		f.needLogin(w, r)
		return
	}
	var pd pending
	if err := f.sealer(pendingCookie).Open(c.Value, &pd); err != nil || f.now().Unix() > pd.Expires {
		f.fail(w, r, purposeLogin, "pending GitHub link invalid or expired", "failed")
		return
	}
	f.link(w, r, p.UserID, pd.GitHubID, pd.Login, pd.ReturnTo, purposeLogin)
}

func (f *Flows) finishLink(w http.ResponseWriter, r *http.Request, st state, gh gitprovider.User) {
	f.link(w, r, st.UserID, gh.ID, gh.Login, st.ReturnTo, st.Purpose)
}

// link attaches a GitHub account to a user, refusing to move it between users.
func (f *Flows) link(w http.ResponseWriter, r *http.Request, userID uuid.UUID, ghID int64, login, returnTo, purpose string) {
	n, err := f.Store.LinkGitHubAccount(r.Context(), db.LinkGitHubAccountParams{ID: userID, GithubUserID: &ghID, GithubLogin: &login})
	switch {
	case isUnique(err):
		f.fail(w, r, purpose, "GitHub account already linked to another user", "github_taken")
	case err != nil:
		f.Log.ErrorContext(r.Context(), "github link", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	case n == 0:
		f.fail(w, r, purpose, "user is already linked to a different GitHub account", "github_conflict")
	default:
		f.Log.InfoContext(r.Context(), "github account linked", "user_id", userID.String())
		http.Redirect(w, r, returnTo, http.StatusFound)
	}
}

func (f *Flows) finishInstall(w http.ResponseWriter, r *http.Request, st state, gh gitprovider.User, userToken string, installationID int64) {
	ctx := r.Context()
	// The installation id comes from the query string, which anyone can edit. Only
	// installations this GitHub user can actually access may be bound to an
	// organization; otherwise any member could claim another company's installation.
	mine, err := f.Provider.UserInstallations(ctx, userToken)
	if err != nil {
		f.fail(w, r, st.Purpose, "could not list the user's installations", "failed")
		return
	}
	var info *gitprovider.InstallationInfo
	for i := range mine {
		if mine[i].ID == installationID {
			info = &mine[i]
		}
	}
	if info == nil {
		f.fail(w, r, st.Purpose, "user cannot access the installation", "not_authorized")
		return
	}
	// Re-check the role now: it may have changed while the user was at GitHub.
	if !f.canConnect(ctx, st.OrgID, st.UserID) {
		f.fail(w, r, st.Purpose, "user is no longer an admin of the organization", "not_authorized")
		return
	}
	if real, err := f.Provider.Installation(ctx, installationID); err == nil {
		info = &real // the app's own view is authoritative for the account name
	}

	existing, err := f.Store.GetInstallationByProviderID(ctx, db.GetInstallationByProviderIDParams{Provider: "github", InstallationID: installationID})
	switch {
	case err == nil && existing.OrgID != st.OrgID:
		f.fail(w, r, st.Purpose, "installation is connected to another organization", "installation_taken")
		return
	case err == nil:
		_, err = f.Store.ReviveInstallation(ctx, db.ReviveInstallationParams{
			OrgID: st.OrgID, InstallationID: installationID, AccountLogin: info.AccountLogin, AccountType: info.AccountType})
	case errors.Is(store.NotFound(err), store.ErrNotFound):
		_, err = f.Store.CreateInstallation(ctx, db.CreateInstallationParams{
			OrgID: st.OrgID, Provider: "github", InstallationID: installationID, AccountLogin: info.AccountLogin, AccountType: info.AccountType})
		if errors.Is(store.NotFound(err), store.ErrNotFound) { // lost a race with another connect: ON CONFLICT DO NOTHING
			f.fail(w, r, st.Purpose, "installation was connected concurrently", "installation_taken")
			return
		}
	}
	if err != nil {
		f.Log.ErrorContext(ctx, "github install: store", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Remember which GitHub account this user is, when it is free to be linked. A
	// conflict here does not undo a legitimate installation.
	if _, err := f.Store.LinkGitHubAccount(ctx, db.LinkGitHubAccountParams{ID: st.UserID, GithubUserID: &gh.ID, GithubLogin: &gh.Login}); err != nil && !isUnique(err) {
		f.Log.WarnContext(ctx, "github install: link account", "err", err)
	}
	f.Log.InfoContext(ctx, "github installation connected", "org_id", st.OrgID.String(), "installation_id", installationID, "user_id", st.UserID.String())
	http.Redirect(w, r, st.ReturnTo, http.StatusFound)
}

// fail logs the reason (never shown to the browser) and sends the user back to the app.
func (f *Flows) fail(w http.ResponseWriter, r *http.Request, purpose, reason, code string) {
	f.Log.WarnContext(r.Context(), "github flow rejected", "purpose", purpose, "reason", reason)
	http.Redirect(w, r, "/?github_error="+url.QueryEscape(code), http.StatusFound)
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}
