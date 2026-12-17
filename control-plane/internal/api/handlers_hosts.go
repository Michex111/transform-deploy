package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// requirePlatformAdmin gates the host endpoints: hosts belong to the platform, not to an organization.
func (s *Server) requirePlatformAdmin(ctx context.Context) error {
	p, err := principal(ctx)
	if err != nil {
		return err
	}
	ok, err := s.Store.IsPlatformAdmin(ctx, p.UserID)
	if err != nil {
		return err
	}
	if !ok {
		return errForbidden("platform_admin_required", "this needs a platform administrator")
	}
	return nil
}

func toHost(h db.Host) apigen.Host {
	caps := h.Capabilities
	if caps == nil {
		caps = []string{}
	}
	labels := map[string]string{}
	_ = json.Unmarshal(h.Labels, &labels)
	var cpus *int
	if h.Cpus.Valid {
		c := int(h.Cpus.Int32)
		cpus = &c
	}
	var ip *string
	if h.PrivateIp != nil {
		v := h.PrivateIp.String()
		ip = &v
	}
	overrides := make([]apigen.HostOverrides, 0, len(h.Overridden))
	for _, f := range h.Overridden {
		overrides = append(overrides, apigen.HostOverrides(f))
	}
	return apigen.Host{
		Cpus: cpus, PrivateIp: ip, Labels: &labels, Overrides: &overrides,
		Id: h.ID, Name: h.Name, AgentId: h.AgentID, Status: apigen.HostStatus(h.Status), AgentVersion: h.AgentVersion,
		Hostname: h.Hostname, Capabilities: caps, MemTotal: h.MemTotal, LastSeenAt: h.LastSeenAt,
		CertExpiresAt: h.CertExpiresAt, CreatedAt: h.CreatedAt,
	}
}

func (s *Server) ListHosts(ctx context.Context, _ apigen.ListHostsRequestObject) (apigen.ListHostsResponseObject, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	rows, err := s.Store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := apigen.HostList{Items: make([]apigen.Host, 0, len(rows))}
	for _, h := range rows {
		out.Items = append(out.Items, toHost(h))
	}
	return apigen.ListHosts200JSONResponse(out), nil
}

func (s *Server) host(ctx context.Context, id uuid.UUID) (db.Host, error) {
	h, err := s.Store.GetHost(ctx, id)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return h, errNotFound("host_not_found", "no such host")
		}
		return h, err
	}
	return h, nil
}

func (s *Server) GetHost(ctx context.Context, req apigen.GetHostRequestObject) (apigen.GetHostResponseObject, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	h, err := s.host(ctx, req.HostId)
	if err != nil {
		return nil, err
	}
	apps, err := s.Store.ListHostApps(ctx, h.ID)
	if err != nil {
		return nil, err
	}
	events, err := s.Store.ListHostEvents(ctx, db.ListHostEventsParams{HostID: h.ID, Limit: 20})
	if err != nil {
		return nil, err
	}
	out := apigen.HostDetail{Host: toHost(h), Apps: make([]apigen.HostApp, 0, len(apps)), Events: make([]apigen.HostEvent, 0, len(events))}
	for _, a := range apps {
		out.Apps = append(out.Apps, apigen.HostApp{App: a.App, Image: a.Image, State: a.State})
	}
	for _, e := range events {
		d := map[string]any{}
		_ = json.Unmarshal(e.Detail, &d)
		out.Events = append(out.Events, apigen.HostEvent{Id: e.ID, Kind: e.Kind, Detail: d, CreatedAt: e.CreatedAt})
	}
	if m, err := s.Store.LatestHostMetrics(ctx, h.ID); err == nil {
		var payload map[string]any
		if json.Unmarshal(m.Payload, &payload) == nil {
			out.Metrics, out.MetricsAt = &payload, &m.CollectedAt
		}
	}
	return apigen.GetHost200JSONResponse(out), nil
}

func (s *Server) setHostDisabled(ctx context.Context, id uuid.UUID, disable bool) (db.Host, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return db.Host{}, err
	}
	p, _ := principal(ctx)
	if _, err := s.host(ctx, id); err != nil {
		return db.Host{}, err
	}
	var h db.Host
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if h, err = q.SetHostDisabled(ctx, db.SetHostDisabledParams{ID: id, Column2: disable}); err != nil {
			return err
		}
		action := "host.enable"
		if disable {
			action = "host.disable"
		}
		// Platform actions have no organization; the audit log keeps them with the actor.
		return s.audit(ctx, q, uuid.Nil, p, action, "host", id.String(), map[string]any{"name": h.Name})
	})
	if err != nil {
		return db.Host{}, err
	}
	if disable && s.Gateway != nil {
		s.Gateway.Kick(ctx, id) // the session also ends by itself at its next heartbeat check
	}
	return h, nil
}

func (s *Server) DisableHost(ctx context.Context, req apigen.DisableHostRequestObject) (apigen.DisableHostResponseObject, error) {
	h, err := s.setHostDisabled(ctx, req.HostId, true)
	if err != nil {
		return nil, err
	}
	return apigen.DisableHost200JSONResponse(toHost(h)), nil
}

func (s *Server) EnableHost(ctx context.Context, req apigen.EnableHostRequestObject) (apigen.EnableHostResponseObject, error) {
	h, err := s.setHostDisabled(ctx, req.HostId, false)
	if err != nil {
		return nil, err
	}
	return apigen.EnableHost200JSONResponse(toHost(h)), nil
}
