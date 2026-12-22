package api

import (
	"context"
	"crypto/rand"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/protection"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// Deployment protection: the organization's mode and each project's override (stored here, enforced by the routers'
// Protection stage), shareable links, and the page that checks a member for a router (ProtectionAuthorize).

// protectionKeys returns the keys shared with the routers, making the platform's edge key if no one has yet. The key
// never changes once made, so it is read once.
func (s *Server) protectionKeys(ctx context.Context) (protection.Keys, error) {
	s.protMu.Lock()
	defer s.protMu.Unlock()
	if s.protKeys.Valid() {
		return s.protKeys, nil
	}
	raw, err := s.Store.EnsurePlatformKey(ctx, db.EnsurePlatformKeyParams{Name: "edge", Key: protection.NewLinkKey()})
	if err != nil {
		return protection.Keys{}, err
	}
	s.protKeys = protection.NewKeys(raw)
	return s.protKeys, nil
}

func errProtectionPlan(re *entitlements.RequiredError) *Error {
	e := errPlanRequired(re)
	e.Title, e.Detail = "Not in this plan", "Deployment protection is part of Pro."
	return e
}

// needProtection refuses a protecting mode on a plan without deployment protection (off is always allowed).
func (s *Server) needProtection(ctx context.Context, org uuid.UUID, mode string) error {
	if mode == protection.Off || mode == protection.Inherit {
		return nil
	}
	if err := s.plans().Require(ctx, org, entitlements.FeatureDeploymentProtection); err != nil {
		if re, ok := entitlements.IsRequired(err); ok {
			return errProtectionPlan(re)
		}
		return err
	}
	return nil
}

// newPasswordHash checks the password sent for password mode: required when there is none yet, 8 to 64 characters.
// It returns the hash to keep: a new one, the current one, or none for the other modes.
func newPasswordHash(mode string, sent *string, current *string) (*string, error) {
	if mode != protection.Password {
		return nil, nil
	}
	if sent == nil {
		if current == nil {
			return nil, titled(errUnprocessable("password_needed", "Choose a password of 8 to 64 characters."), "Password needed")
		}
		return current, nil
	}
	if n := len([]rune(*sent)); n < 8 || n > 64 {
		return nil, titled(errUnprocessable("bad_password", "A password has 8 to 64 characters."), "Bad password")
	}
	h, err := protection.HashPassword(*sent)
	if err != nil {
		return nil, err
	}
	return &h, nil
}

func orgProtectionView(p db.OrgProtection) apigen.Protection {
	return apigen.Protection{Mode: apigen.ProtectionMode(p.Mode), PasswordSet: p.PasswordHash != nil, ShareableLinks: p.ShareableLinks}
}

// orgProtection is the organization's setting, or the default (off, links on) when it never chose.
func orgProtection(ctx context.Context, q *db.Queries, org uuid.UUID) (db.OrgProtection, bool, error) {
	p, err := q.GetOrgProtection(ctx, org)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.OrgProtection{OrgID: org, Mode: protection.Off, ShareableLinks: true}, false, nil
		}
		return db.OrgProtection{}, false, err
	}
	return p, true, nil
}

func (s *Server) GetProtection(ctx context.Context, req apigen.GetProtectionRequestObject) (apigen.GetProtectionResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	p, _, err := orgProtection(ctx, s.Store.Queries, a.Org.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetProtection200JSONResponse(orgProtectionView(p)), nil
}

func (s *Server) SetProtection(ctx context.Context, req apigen.SetProtectionRequestObject) (apigen.SetProtectionResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleOwner)
	if err != nil {
		return nil, err
	}
	mode := string(req.Body.Mode)
	if mode != protection.Off && mode != protection.Members && mode != protection.Password {
		return nil, titled(errUnprocessable("bad_mode", "Protection is off, members or password."), "Bad mode")
	}
	if err := s.needProtection(ctx, a.Org.ID, mode); err != nil {
		return nil, err
	}
	var row db.OrgProtection
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		cur, _, err := orgProtection(ctx, q, a.Org.ID)
		if err != nil {
			return err
		}
		hash, err := newPasswordHash(mode, req.Body.Password, cur.PasswordHash)
		if err != nil {
			return err
		}
		// A new link key whenever links are turned (back) on, so links made before they were turned off stay dead.
		key := cur.LinkKey
		if len(key) == 0 || (req.Body.ShareableLinks && !cur.ShareableLinks) {
			key = protection.NewLinkKey()
		}
		row, err = q.UpsertOrgProtection(ctx, db.UpsertOrgProtectionParams{
			OrgID: a.Org.ID, Mode: mode, PasswordHash: hash, ShareableLinks: req.Body.ShareableLinks, LinkKey: key,
		})
		if err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "protection.changed", "org", a.Org.ID.String(), map[string]any{
			"mode": mode, "shareable_links": req.Body.ShareableLinks, "password_changed": req.Body.Password != nil && mode == protection.Password,
		})
	})
	if err != nil {
		return nil, err
	}
	return apigen.SetProtection200JSONResponse(orgProtectionView(row)), nil
}

// projectOf finds one of the organization's projects; an id that is not one is the project's 404.
func (s *Server) projectOf(ctx context.Context, org uuid.UUID, raw string) (db.Project, error) {
	notFound := titled(errNotFound("project_not_found", "This project does not exist, or was deleted."), "Project not found")
	id, err := uuid.Parse(raw)
	if err != nil {
		return db.Project{}, notFound
	}
	p, err := s.Store.GetProject(ctx, db.GetProjectParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return db.Project{}, notFound
		}
		return db.Project{}, err
	}
	return p, nil
}

func projectProtectionView(p db.ProjectProtection) apigen.ProjectProtection {
	bypass := p.BypassHash != nil
	ips := p.TrustedIps
	if ips == nil {
		ips = []string{}
	}
	return apigen.ProjectProtection{Mode: apigen.ProjectProtectionMode(p.Mode), PasswordSet: p.PasswordHash != nil, BypassSet: &bypass, TrustedIps: &ips}
}

// trustedList checks the addresses and ranges and returns them in one form. A range that holds everything is refused:
// turning protection off says that plainly.
func trustedList(in []string) ([]string, error) {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		n, err := protection.ParseTrusted(s)
		if err != nil || n.Bits() == 0 {
			return nil, titled(errUnprocessable("bad_address", s+" is not an address or a range such as 203.0.113.0/24."), "Bad address")
		}
		out = append(out, n.String())
	}
	return out, nil
}

func (s *Server) GetProjectProtection(ctx context.Context, req apigen.GetProjectProtectionRequestObject) (apigen.GetProjectProtectionResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	pr, err := s.projectOf(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	p, err := s.Store.GetProjectProtection(ctx, pr.ID)
	if err != nil {
		if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, err
		}
		p = db.ProjectProtection{ProjectID: pr.ID, Mode: protection.Inherit}
	}
	return apigen.GetProjectProtection200JSONResponse(projectProtectionView(p)), nil
}

func (s *Server) SetProjectProtection(ctx context.Context, req apigen.SetProjectProtectionRequestObject) (apigen.SetProjectProtectionResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	pr, err := s.projectOf(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	mode := string(req.Body.Mode)
	switch mode {
	case protection.Inherit, protection.Off, protection.Members, protection.Password:
	default:
		return nil, titled(errUnprocessable("bad_mode", "Protection is inherit, off, members or password."), "Bad mode")
	}
	if err := s.needProtection(ctx, a.Org.ID, mode); err != nil {
		return nil, err
	}
	var trusted []string
	if req.Body.TrustedIps != nil {
		if trusted, err = trustedList(*req.Body.TrustedIps); err != nil {
			return nil, err
		}
	}
	var row db.ProjectProtection
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var current *string
		if cur, err := q.GetProjectProtection(ctx, pr.ID); err == nil {
			current = cur.PasswordHash
		} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return err
		}
		hash, err := newPasswordHash(mode, req.Body.Password, current)
		if err != nil {
			return err
		}
		row, err = q.UpsertProjectProtection(ctx, db.UpsertProjectProtectionParams{ProjectID: pr.ID, OrgID: a.Org.ID, Mode: mode, PasswordHash: hash})
		if err != nil {
			return err
		}
		if req.Body.TrustedIps != nil {
			if row, err = q.SetProjectTrustedIPs(ctx, db.SetProjectTrustedIPsParams{ProjectID: pr.ID, TrustedIps: trusted}); err != nil {
				return err
			}
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "protection.changed", "project", pr.ID.String(), map[string]any{
			"mode": mode, "password_changed": req.Body.Password != nil && mode == protection.Password,
		})
	})
	if err != nil {
		return nil, err
	}
	return apigen.SetProjectProtection200JSONResponse(projectProtectionView(row)), nil
}

func (s *Server) CreateProtectionLink(ctx context.Context, req apigen.CreateProtectionLinkRequestObject) (apigen.CreateProtectionLinkResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	pr, err := s.projectOf(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	if err := s.needProtection(ctx, a.Org.ID, protection.Members); err != nil {
		return nil, err
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(req.Body.Host), "."))
	target, err := s.Store.GetHostTarget(ctx, db.GetHostTargetParams{OrgID: a.Org.ID, Hostname: host})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, titled(errUnprocessable("bad_host", "That is not a hostname of this project."), "Unknown host")
		}
		return nil, err
	}
	if target.ProjectID != pr.ID {
		return nil, titled(errUnprocessable("bad_host", "That is not a hostname of this project."), "Unknown host")
	}
	if target.IsDefault {
		return nil, titled(errConflict("not_protected", "Production is never protected, so it needs no link."), "Not protected")
	}
	op, _, err := orgProtection(ctx, s.Store.Queries, a.Org.ID)
	if err != nil {
		return nil, err
	}
	mode := op.Mode
	if pp, err := s.Store.GetProjectProtection(ctx, pr.ID); err == nil && pp.Mode != protection.Inherit {
		mode = pp.Mode
	} else if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return nil, err
	}
	if mode == protection.Off {
		return nil, titled(errConflict("not_protected", "This project's deployments are not protected, so they need no link."), "Not protected")
	}
	if !op.ShareableLinks || len(op.LinkKey) == 0 {
		return nil, titled(errConflict("links_off", "Shareable links are turned off for this team."), "Links are off")
	}
	hours := 24
	if req.Body.Hours != nil {
		hours = *req.Body.Hours
	}
	if hours < 1 || hours > protection.MaxLinkHours {
		return nil, titled(errUnprocessable("bad_hours", "A link lasts 1 to 720 hours."), "Bad duration")
	}
	keys, err := s.protectionKeys(ctx)
	if err != nil {
		return nil, err
	}
	expires := time.Now().UTC().Add(time.Duration(hours) * time.Hour).Truncate(time.Second)
	tok, err := keys.Sign(protection.PurposeLink, protection.Claims{Host: host, Expires: expires.Unix(), Mode: "link", Tag: protection.Tag(op.LinkKey)})
	if err != nil {
		return nil, err
	}
	if err := s.audit(ctx, s.Store.Queries, a.Org.ID, a.P, "protection.link_created", "project", pr.ID.String(),
		map[string]any{"host": host, "expires_at": expires}); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "https", Host: host, Path: "/", RawQuery: url.Values{protection.LinkParam: {tok}}.Encode()}
	if s.Cfg.AllowInsecureHTTP { // development: routers without TLS
		u.Scheme = "http"
	}
	return apigen.CreateProtectionLink201JSONResponse(apigen.ProtectionLink{Url: u.String(), ExpiresAt: expires}), nil
}

// ProtectionAuthorize is GET /protection/authorize: a router sends a visitor of a members-only deployment here with a
// signed request; a signed-in member of the team that owns it is sent back with a short-lived signed token, anyone
// else is told they are not a member (after signing in, if they were not).
func (s *Server) ProtectionAuthorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	ctx := r.Context()
	keys, err := s.protectionKeys(ctx)
	if err != nil {
		s.Log.ErrorContext(ctx, "protection keys", "err", err)
		protectionPage(w, http.StatusServiceUnavailable, "Sign-in is not available", "Try again in a moment.")
		return
	}
	host := r.URL.Query().Get("host")
	c, err := keys.Verify(protection.PurposeRequest, r.URL.Query().Get("req"), host, time.Now())
	if err != nil {
		protectionPage(w, http.StatusBadRequest, "This sign-in link has expired", "Go back to the deployment and open it again.")
		return
	}
	p := s.browserPrincipal(r)
	if p == nil {
		back := r.URL.Path + "?" + r.URL.RawQuery
		http.Redirect(w, r, "/auth/login?return_to="+url.QueryEscape(auth.SafeReturnTo(back)), http.StatusFound)
		return
	}
	if _, err := s.Store.GetMemberRole(ctx, db.GetMemberRoleParams{OrgID: c.OrgID, UserID: p.UserID}); err != nil {
		protectionPage(w, http.StatusForbidden, "You are not a member of this team",
			"This deployment is open to the members of the team that owns it. Ask one of its admins to add you.")
		return
	}
	tok, err := keys.Sign(protection.PurposeCallback, protection.Claims{
		Host: c.Host, Expires: time.Now().Add(protection.CallbackTTL).Unix(), User: p.UserID, Back: protection.SafeBack(c.Back),
	})
	if err != nil {
		protectionPage(w, http.StatusInternalServerError, "Something went wrong", "Try again in a moment.")
		return
	}
	scheme := "https"
	if c.Scheme == "http" {
		scheme = "http"
	}
	to := url.URL{Scheme: scheme, Host: c.Host, Path: protection.CallbackPath, RawQuery: url.Values{"token": {tok}}.Encode()}
	http.Redirect(w, r, to.String(), http.StatusFound)
}

// browserPrincipal is the person signed in to the dashboard in this browser, or nil.
func (s *Server) browserPrincipal(r *http.Request) *auth.Principal {
	if s.Sessions == nil {
		return nil
	}
	c, err := r.Cookie(s.Sessions.CookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	p, err := s.Sessions.Lookup(r.Context(), c.Value)
	if err != nil {
		return nil
	}
	if u, err := s.Store.GetUser(r.Context(), p.UserID); err != nil || u.DisabledAt != nil {
		return nil
	}
	return p
}

func protectionPage(w http.ResponseWriter, status int, title, text string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width">` +
		`<title>` + html.EscapeString(title) + `</title><style>body{font:16px system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 1rem;color:#222}</style></head>` +
		`<body><h1>` + html.EscapeString(title) + `</h1><p>` + html.EscapeString(text) + `</p></body></html>`))
}

// CreateProtectionBypass makes the secret automation sends to get past protection, replacing any old one.
func (s *Server) CreateProtectionBypass(ctx context.Context, req apigen.CreateProtectionBypassRequestObject) (apigen.CreateProtectionBypassResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	pr, err := s.projectOf(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	secret := "tfb_" + rand.Text() + rand.Text()
	hash := protection.HashBypass(secret)
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.SetProjectBypass(ctx, db.SetProjectBypassParams{ProjectID: pr.ID, OrgID: a.Org.ID, BypassHash: &hash}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "protection.bypass.created", "project", pr.ID.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateProtectionBypass201JSONResponse(apigen.ProtectionBypass{Secret: secret}), nil
}

// DeleteProtectionBypass revokes the bypass secret.
func (s *Server) DeleteProtectionBypass(ctx context.Context, req apigen.DeleteProtectionBypassRequestObject) (apigen.DeleteProtectionBypassResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	pr, err := s.projectOf(ctx, a.Org.ID, req.ProjectId)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.SetProjectBypass(ctx, db.SetProjectBypassParams{ProjectID: pr.ID, OrgID: a.Org.ID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "protection.bypass.revoked", "project", pr.ID.String(), nil)
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteProtectionBypass204Response{}, nil
}
