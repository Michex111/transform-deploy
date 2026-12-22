package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"time"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"

	"github.com/google/uuid"
)

// TXTResolver looks up TXT records. The api uses it to check that someone controls a domain.
type TXTResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// maxCustomDomains is how many hostnames of their own one service environment may claim.
const maxCustomDomains = 10

func (s *Server) txt() TXTResolver {
	if s.TXT != nil {
		return s.TXT
	}
	return net.DefaultResolver
}

func (s *Server) domainView(d db.Domain) apigen.Domain {
	out := apigen.Domain{
		Id: d.ID, Hostname: d.Hostname, Kind: apigen.DomainKind(d.Kind), Verified: d.VerifiedAt != nil,
		CreatedAt: d.CreatedAt, VerifiedAt: d.VerifiedAt, RedirectTo: d.RedirectTo,
	}
	if d.VerifiedAt != nil {
		scheme := "https"
		if s.Cfg.Edge.TLS == "off" {
			scheme = "http"
		}
		u := scheme + "://" + d.Hostname
		out.Url = &u
	} else if d.VerificationToken != nil {
		out.Dns = &apigen.DomainDNS{
			TxtName: edge.ChallengeName(d.Hostname), TxtValue: edge.ChallengeValue(*d.VerificationToken), CnameTarget: s.Cfg.Edge.CNAMETarget,
		}
	}
	return out
}

func (s *Server) ListDomains(ctx context.Context, req apigen.ListDomainsRequestObject) (apigen.ListDomainsResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	rows, err := s.Store.ListDomains(ctx, db.ListDomainsParams{OrgID: a.Org.ID, ServiceEnvID: se.ID})
	if err != nil {
		return nil, err
	}
	items := make([]apigen.Domain, 0, len(rows))
	for _, d := range rows {
		items = append(items, s.domainView(d))
	}
	return apigen.ListDomains200JSONResponse{Items: items}, nil
}

func (s *Server) CreateDomain(ctx context.Context, req apigen.CreateDomainRequestObject) (apigen.CreateDomainResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	se, err := s.serviceEnv(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	if s.Cfg.Edge.Domain == "" {
		return nil, errConflict("edge_not_configured", "this installation does not serve custom domains (CP_EDGE_DOMAIN is not set)")
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(req.Body.Hostname)), ".")
	if err := edge.ValidCustomHostname(host, s.Cfg.Edge.Domain); err != nil {
		return nil, errUnprocessable("invalid_hostname", err.Error())
	}
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])

	var out db.Domain
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.CountCustomDomains(ctx, db.CountCustomDomainsParams{OrgID: a.Org.ID, ServiceEnvID: se.ID})
		if err != nil {
			return err
		}
		if n >= maxCustomDomains {
			return errConflict("too_many_domains", "a service environment can have at most 10 domains of its own")
		}
		// The whole organization's count: certificate authorities limit how many we may ask for.
		all, err := q.CountOrgCustomDomains(ctx, a.Org.ID)
		if err != nil {
			return err
		}
		if err := s.plans().Limit(ctx, a.Org.ID, entitlements.LimitDomains, int(all)+1); err != nil {
			return err
		}
		if out, err = q.InsertCustomDomain(ctx, db.InsertCustomDomainParams{OrgID: a.Org.ID, ServiceEnvID: se.ID, Hostname: host, VerificationToken: &token}); err != nil {
			if isUniqueViolation(err, "") {
				return errConflict("already_claimed", "this service environment has already claimed that hostname")
			}
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "domain.create", "domain", out.ID.String(), map[string]any{"hostname": host})
	})
	if err != nil {
		return nil, err
	}
	return apigen.CreateDomain201JSONResponse(s.domainView(out)), nil
}

func (s *Server) domain(ctx context.Context, org, id uuid.UUID) (db.Domain, error) {
	d, err := s.Store.GetDomain(ctx, db.GetDomainParams{OrgID: org, ID: id})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return d, errNotFound("domain_not_found", "no such domain")
		}
		return d, err
	}
	return d, nil
}

func (s *Server) VerifyDomain(ctx context.Context, req apigen.VerifyDomainRequestObject) (apigen.VerifyDomainResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	d, err := s.domain(ctx, a.Org.ID, req.DomainId)
	if err != nil {
		return nil, err
	}
	if d.VerifiedAt != nil {
		return apigen.VerifyDomain200JSONResponse(s.domainView(d)), nil
	}
	if d.VerificationToken == nil {
		return nil, errConflict("not_verifiable", "this name needs no verification")
	}
	name, want := edge.ChallengeName(d.Hostname), edge.ChallengeValue(*d.VerificationToken)
	lctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	records, err := s.txt().LookupTXT(lctx, name)
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return nil, errConflict("verification_failed", "there is no TXT record at "+name+" yet; DNS changes can take a while to spread")
	case err != nil && len(records) == 0:
		return nil, errConflict("dns_unavailable", "the DNS lookup for "+name+" did not work; try again shortly")
	}
	found := false
	for _, r := range records {
		if strings.TrimSpace(r) == want {
			found = true
		}
	}
	if !found {
		return nil, errConflict("verification_failed", name+" has a TXT record, but not the one that was asked for ("+want+")")
	}
	var out db.Domain
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if out, err = q.VerifyDomain(ctx, d.ID); err != nil {
			if isUniqueViolation(err, "") {
				return errConflict("domain_taken", "another service already serves that hostname")
			}
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return errNotFound("domain_not_found", "no such domain")
			}
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "domain.verify", "domain", out.ID.String(), map[string]any{"hostname": out.Hostname})
	})
	if err != nil {
		return nil, err
	}
	return apigen.VerifyDomain200JSONResponse(s.domainView(out)), nil
}

// UpdateDomain sets or clears a hostname's redirect. Only another verified name of the same service can be the
// target, so the platform never becomes an open redirect, and a name that redirects cannot be a target.
func (s *Server) UpdateDomain(ctx context.Context, req apigen.UpdateDomainRequestObject) (apigen.UpdateDomainResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	d, err := s.domain(ctx, a.Org.ID, req.DomainId)
	if err != nil {
		return nil, err
	}
	var target *string
	if req.Body.RedirectTo != nil && *req.Body.RedirectTo != "" {
		host := strings.ToLower(*req.Body.RedirectTo)
		if host == d.Hostname {
			return nil, errUnprocessable("redirect_loop", "a hostname cannot redirect to itself")
		}
		all, err := s.Store.ListDomains(ctx, db.ListDomainsParams{OrgID: a.Org.ID, ServiceEnvID: d.ServiceEnvID})
		if err != nil {
			return nil, err
		}
		ok := false
		for _, o := range all {
			ok = ok || (o.Hostname == host && o.VerifiedAt != nil && o.RedirectTo == nil)
		}
		if !ok {
			return nil, errUnprocessable("invalid_redirect", "the target must be a verified hostname of this service that does not itself redirect")
		}
		n, err := s.Store.CountRedirectsTo(ctx, db.CountRedirectsToParams{ServiceEnvID: d.ServiceEnvID, RedirectTo: &d.Hostname})
		if err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, errConflict("redirect_target", "other hostnames redirect to this one; change them first")
		}
		target = &host
	}
	var out db.Domain
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if out, err = q.SetDomainRedirect(ctx, db.SetDomainRedirectParams{OrgID: a.Org.ID, ID: d.ID, RedirectTo: target}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "domain.redirect", "domain", d.ID.String(), map[string]any{"hostname": d.Hostname, "redirect_to": req.Body.RedirectTo})
	})
	if err != nil {
		return nil, err
	}
	return apigen.UpdateDomain200JSONResponse(s.domainView(out)), nil
}

func (s *Server) DeleteDomain(ctx context.Context, req apigen.DeleteDomainRequestObject) (apigen.DeleteDomainResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	d, err := s.domain(ctx, a.Org.ID, req.DomainId)
	if err != nil {
		return nil, err
	}
	if d.Kind == "platform" {
		return nil, errConflict("platform_domain", "the platform's name for a service cannot be removed")
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if n, err := q.CountRedirectsTo(ctx, db.CountRedirectsToParams{ServiceEnvID: d.ServiceEnvID, RedirectTo: &d.Hostname}); err != nil {
			return err
		} else if n > 0 {
			return errConflict("redirect_target", "other hostnames redirect to this one; change them first")
		}
		if _, err := q.DeleteCustomDomain(ctx, db.DeleteCustomDomainParams{OrgID: a.Org.ID, ID: d.ID}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "domain.delete", "domain", d.ID.String(), map[string]any{"hostname": d.Hostname})
	})
	if err != nil {
		return nil, err
	}
	return apigen.DeleteDomain204Response{}, nil
}
