package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/firewall"
	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// The firewall of a service environment: the live configuration and a draft that changes are staged in, publishing,
// Attack Mode, the traffic and bots it saw (from the request log), its audit log and persistent actions. The routers
// enforce the live configuration (internal/edge's FirewallStage); internal/firewall checks and describes changes.

// firewallWindow is the range a firewall page reads when it does not say (the dashboard's default).
const firewallWindow = 12 * time.Hour

func errServiceEnvNotFound() *Error {
	return titled(errNotFound("service_env_not_found", "This service environment does not exist, or was deleted."), "Service environment not found")
}

// firewallEnv checks the caller's role and that the service environment is the organization's.
func (s *Server) firewallEnv(ctx context.Context, slug string, se uuid.UUID, role auth.Role) (*orgAccess, db.ServiceEnv, error) {
	a, err := s.requireOrg(ctx, slug, role)
	if err != nil {
		return nil, db.ServiceEnv{}, err
	}
	env, err := s.Store.GetServiceEnvForOrg(ctx, db.GetServiceEnvForOrgParams{OrgID: a.Org.ID, ID: se})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, db.ServiceEnv{}, errServiceEnvNotFound()
		}
		return nil, db.ServiceEnv{}, err
	}
	return a, env, nil
}

func emptyFirewallJSON() []byte {
	raw, _ := json.Marshal(firewall.Empty())
	return raw
}

func decodeFirewall(raw []byte) firewall.Config {
	var c firewall.Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return firewall.Empty()
	}
	return c.Normalize()
}

func toFwConfig(c firewall.Config) apigen.FwConfig {
	var out apigen.FwConfig
	raw, _ := json.Marshal(c.Normalize())
	_ = json.Unmarshal(raw, &out)
	return out
}

// firewallState is the API's view of a stored configuration (or of none: everything empty).
func firewallState(row *db.FirewallConfig, now time.Time) apigen.FwState {
	live, draft, at := firewall.Empty(), firewall.Empty(), now
	out := apigen.FwState{Changes: []apigen.FwChange{}}
	if row != nil {
		live, draft, at = decodeFirewall(row.Live), decodeFirewall(row.Draft), row.DraftAt
		if row.AttackEnabled && (row.AttackUntil == nil || row.AttackUntil.After(now)) {
			out.Attack.Enabled, out.Attack.Until = true, row.AttackUntil
		}
	}
	out.Live, out.Draft = toFwConfig(live), toFwConfig(draft)
	for _, c := range firewall.Diff(live, draft) {
		out.Changes = append(out.Changes, apigen.FwChange{Id: c.ID, Text: c.Text, At: at})
	}
	return out
}

func (s *Server) firewallRow(ctx context.Context, q *db.Queries, se uuid.UUID) (*db.FirewallConfig, error) {
	row, err := q.GetFirewallConfig(ctx, se)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// actorName is how the firewall's audit log names the person who made a change.
func (s *Server) actorName(ctx context.Context, q *db.Queries, p *auth.Principal) string {
	if p == nil {
		return "Someone"
	}
	u, err := q.GetUser(ctx, p.UserID)
	if err != nil {
		return "Someone"
	}
	if strings.TrimSpace(u.DisplayName) != "" {
		return u.DisplayName
	}
	return u.Username
}

func (s *Server) GetFirewallConfig(ctx context.Context, req apigen.GetFirewallConfigRequestObject) (apigen.GetFirewallConfigResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	row, err := s.firewallRow(ctx, s.Store.Queries, env.ID)
	if err != nil {
		return nil, err
	}
	return apigen.GetFirewallConfig200JSONResponse(firewallState(row, time.Now())), nil
}

func (s *Server) PutFirewallDraft(ctx context.Context, req apigen.PutFirewallDraftRequestObject) (apigen.PutFirewallDraftResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req.Body.Config)
	if err != nil {
		return nil, err
	}
	var cfg firewall.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, titled(errBadRequest("bad_firewall", "That configuration could not be read."), "Bad configuration")
	}
	cfg = cfg.Normalize()
	plan, err := s.plans().PlanOf(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	l := plan.Limits.Firewall
	if p := firewall.Check(cfg, firewall.Limits{Rules: l.Rules, RateLimits: l.RateLimits, IPBlocks: l.IPBlocks, Bypasses: l.Bypasses}); p != nil {
		if p.Limit {
			return nil, titled(errConflict("plan_limit", p.Detail), p.Title)
		}
		detail := p.Detail
		if detail == "" {
			detail = "That configuration could not be read."
		}
		return nil, titled(errBadRequest("bad_firewall", detail), p.Title)
	}
	draft, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var row db.FirewallConfig
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.EnsureFirewallConfig(ctx, db.EnsureFirewallConfigParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, Live: emptyFirewallJSON()}); err != nil {
			return err
		}
		row, err = q.SetFirewallDraft(ctx, db.SetFirewallDraftParams{ServiceEnvID: env.ID, Draft: draft})
		return err
	})
	if err != nil {
		return nil, err
	}
	return apigen.PutFirewallDraft200JSONResponse(firewallState(&row, time.Now())), nil
}

func (s *Server) PublishFirewall(ctx context.Context, req apigen.PublishFirewallRequestObject) (apigen.PublishFirewallResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	var row db.FirewallConfig
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.EnsureFirewallConfig(ctx, db.EnsureFirewallConfigParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, Live: emptyFirewallJSON()}); err != nil {
			return err
		}
		cur, err := q.LockFirewallConfig(ctx, env.ID)
		if err != nil {
			return err
		}
		changes := firewall.Diff(decodeFirewall(cur.Live), decodeFirewall(cur.Draft))
		if len(changes) == 0 {
			return titled(errConflict("nothing_to_publish", "The draft is the same as what is live."), "Nothing to publish")
		}
		now := time.Now().UTC()
		who := s.actorName(ctx, q, a.P)
		for _, c := range changes {
			if err := q.InsertFirewallAudit(ctx, db.InsertFirewallAuditParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, At: now, Actor: who, Kind: c.Kind(), Text: c.Text}); err != nil {
				return err
			}
		}
		text := fmt.Sprintf("%s published %d change", who, len(changes))
		if len(changes) != 1 {
			text += "s"
		}
		// A moment later, so the publish entry sorts above the changes it published.
		if err := q.InsertFirewallAudit(ctx, db.InsertFirewallAuditParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, At: now.Add(time.Millisecond), Actor: who, Kind: "publish", Text: text}); err != nil {
			return err
		}
		if row, err = q.PublishFirewall(ctx, env.ID); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "firewall.published", "service_env", env.ID.String(), map[string]any{"changes": len(changes), "version": row.Version})
	})
	if err != nil {
		return nil, err
	}
	return apigen.PublishFirewall200JSONResponse(firewallState(&row, time.Now())), nil
}

func (s *Server) DiscardFirewallDraft(ctx context.Context, req apigen.DiscardFirewallDraftRequestObject) (apigen.DiscardFirewallDraftResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	row, err := s.Store.DiscardFirewallDraft(ctx, env.ID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return apigen.DiscardFirewallDraft200JSONResponse(firewallState(nil, time.Now())), nil
		}
		return nil, err
	}
	return apigen.DiscardFirewallDraft200JSONResponse(firewallState(&row, time.Now())), nil
}

func (s *Server) SetAttackMode(ctx context.Context, req apigen.SetAttackModeRequestObject) (apigen.SetAttackModeResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	hours := 0
	if req.Body.Hours != nil {
		hours = *req.Body.Hours
	}
	if req.Body.Enabled && !slices.Contains([]int{0, 1, 6, 24}, hours) {
		return nil, titled(errBadRequest("bad_duration", "hours must be 1, 6, 24 or 0 (until turned off)."), "Bad duration")
	}
	var until *time.Time
	if req.Body.Enabled && hours > 0 {
		t := time.Now().UTC().Add(time.Duration(hours) * time.Hour)
		until = &t
	}
	var row db.FirewallConfig
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.EnsureFirewallConfig(ctx, db.EnsureFirewallConfigParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, Live: emptyFirewallJSON()}); err != nil {
			return err
		}
		if row, err = q.SetAttackMode(ctx, db.SetAttackModeParams{ServiceEnvID: env.ID, AttackEnabled: req.Body.Enabled, AttackUntil: until}); err != nil {
			return err
		}
		who := s.actorName(ctx, q, a.P)
		text := who + " turned Attack Mode off"
		if req.Body.Enabled {
			text = who + " turned Attack Mode on"
			if hours > 0 {
				text += fmt.Sprintf(" for %d hour", hours)
				if hours != 1 {
					text += "s"
				}
			}
		}
		if err := q.InsertFirewallAudit(ctx, db.InsertFirewallAuditParams{ServiceEnvID: env.ID, OrgID: a.Org.ID, At: time.Now().UTC(), Actor: who, Kind: "attack_mode", Text: text}); err != nil {
			return err
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "firewall.attack_mode", "service_env", env.ID.String(), map[string]any{"enabled": req.Body.Enabled, "hours": hours})
	})
	if err != nil {
		return nil, err
	}
	return apigen.SetAttackMode200JSONResponse(firewallState(&row, time.Now())), nil
}

// fwWindow is a firewall page's range: to (default now) and from (default 12 hours before it), which must come first.
func fwWindow(from, to *int64) (time.Time, time.Time, error) {
	end := time.Now().UTC()
	if to != nil {
		end = time.Unix(*to, 0).UTC()
	}
	start := end.Add(-firewallWindow)
	if from != nil {
		start = time.Unix(*from, 0).UTC()
	}
	if !end.After(start) {
		return start, end, titled(errBadRequest("bad_range", "to must be after from"), "Bad range")
	}
	if end.Sub(start) > 92*24*time.Hour {
		return start, end, titled(errBadRequest("bad_range", "A range is at most 92 days."), "Bad range")
	}
	return start, end, nil
}

func (s *Server) GetFirewallTraffic(ctx context.Context, req apigen.GetFirewallTrafficRequestObject) (apigen.GetFirewallTrafficResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	from, to, err := fwWindow(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	group := "ip"
	if req.Params.Group != nil && *req.Params.Group != "" {
		group = *req.Params.Group
	}
	if _, ok := requestlog.FirewallDimensions[group]; !ok {
		return nil, titled(errBadRequest("bad_group", "group must be one of ip, ua, path, host, as_name, country, rule"), "Unknown group")
	}
	var actions []string
	if req.Params.Action != nil {
		for _, x := range strings.Split(*req.Params.Action, ",") {
			if x = strings.TrimSpace(x); slices.Contains(requestlog.Decisions, x) {
				actions = append(actions, x)
			}
		}
	}
	var filters []requestlog.Filter
	if req.Params.Filter != nil {
		for _, part := range strings.Split(*req.Params.Filter, ",") {
			dim, value, ok := strings.Cut(part, ":")
			if _, known := requestlog.FirewallDimensions[dim]; !ok || !known {
				continue // the dashboard ignores what it does not know, and so does this
			}
			if v, err := url.QueryUnescape(value); err == nil {
				value = v
			}
			filters = append(filters, requestlog.Filter{Dim: dim, Value: value})
		}
	}
	out := apigen.FwTraffic{From: from.Unix(), To: to.Unix(), Group: group, Series: []struct {
		Allowed     int64 `json:"allowed"`
		Challenged  int64 `json:"challenged"`
		Denied      int64 `json:"denied"`
		Logged      int64 `json:"logged"`
		RateLimited int64 `json:"rate_limited"`
		T           int64 `json:"t"`
	}{}, Totals: map[string]int64{}, Groups: []struct {
		Count  int64   `json:"count"`
		Key    string  `json:"key"`
		Series []int64 `json:"series"`
	}{}}
	if s.RequestLog == nil {
		return nil, errUnavailable("the request log is not configured on this control plane")
	}
	tr, err := s.RequestLog.FirewallTraffic(ctx, requestlog.Scope{OrgID: a.Org.ID, ServiceEnvIDs: []uuid.UUID{env.ID}}, from, to, group, actions, filters)
	if err != nil {
		return nil, err
	}
	out.Step = int(tr.Step.Seconds())
	for _, b := range tr.Series {
		out.Series = append(out.Series, struct {
			Allowed     int64 `json:"allowed"`
			Challenged  int64 `json:"challenged"`
			Denied      int64 `json:"denied"`
			Logged      int64 `json:"logged"`
			RateLimited int64 `json:"rate_limited"`
			T           int64 `json:"t"`
		}{Allowed: b.Counts["allowed"], Challenged: b.Counts["challenged"], Denied: b.Counts["denied"], Logged: b.Counts["logged"], RateLimited: b.Counts["rate_limited"], T: b.T})
	}
	out.Totals = tr.Totals
	for _, g := range tr.Groups {
		out.Groups = append(out.Groups, struct {
			Count  int64   `json:"count"`
			Key    string  `json:"key"`
			Series []int64 `json:"series"`
		}{Count: g.Count, Key: g.Key, Series: g.Series[:]})
	}
	return apigen.GetFirewallTraffic200JSONResponse(out), nil
}

func (s *Server) GetFirewallBots(ctx context.Context, req apigen.GetFirewallBotsRequestObject) (apigen.GetFirewallBotsResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	from, to, err := fwWindow(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	if s.RequestLog == nil {
		return nil, errUnavailable("the request log is not configured on this control plane")
	}
	b, err := s.RequestLog.FirewallBots(ctx, requestlog.Scope{OrgID: a.Org.ID, ServiceEnvIDs: []uuid.UUID{env.ID}}, from, to)
	if err != nil {
		return nil, err
	}
	// The generated types are anonymous structs; JSON is the shortest way between them and what the store returns.
	type bot struct {
		Name     string  `json:"name"`
		Category string  `json:"category"`
		Count    int64   `json:"count"`
		Series   []int64 `json:"series"`
	}
	type bucket struct {
		T        int64 `json:"t"`
		Requests int64 `json:"requests"`
		Bots     int64 `json:"bots"`
	}
	view := struct {
		Total       int64    `json:"total"`
		BotRequests int64    `json:"bot_requests"`
		Series      []bucket `json:"series"`
		Verified    []bot    `json:"verified"`
		Unknown     []bot    `json:"unknown"`
	}{Total: b.Total, BotRequests: b.BotRequests, Series: []bucket{}, Verified: []bot{}, Unknown: []bot{}}
	for _, x := range b.Series {
		view.Series = append(view.Series, bucket{T: x.T, Requests: x.Requests, Bots: x.Bots})
	}
	for _, x := range b.Bots {
		v := bot{Name: x.Name, Category: x.Category, Count: x.Count, Series: x.Series[:]}
		if x.Verified {
			view.Verified = append(view.Verified, v)
		} else {
			view.Unknown = append(view.Unknown, v)
		}
	}
	raw, err := json.Marshal(view)
	if err != nil {
		return nil, err
	}
	var out apigen.FwBots
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return apigen.GetFirewallBots200JSONResponse(out), nil
}

func (s *Server) ListFirewallAudit(ctx context.Context, req apigen.ListFirewallAuditRequestObject) (apigen.ListFirewallAuditResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	from, to, err := fwWindow(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	arg := db.ListFirewallAuditParams{ServiceEnvID: env.ID, At: from, At_2: to}
	if req.Params.Kind != nil {
		k := string(*req.Params.Kind)
		arg.Kind = &k
	}
	rows, err := s.Store.ListFirewallAudit(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := apigen.ListFirewallAudit200JSONResponse{Items: []apigen.FwAuditEntry{}}
	for _, r := range rows {
		out.Items = append(out.Items, apigen.FwAuditEntry{Id: r.ID.String(), At: r.At, Actor: r.Actor, Kind: apigen.FwAuditEntryKind(r.Kind), Text: r.Text})
	}
	return out, nil
}

func (s *Server) ListPersistentActions(ctx context.Context, req apigen.ListPersistentActionsRequestObject) (apigen.ListPersistentActionsResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	from, to, err := fwWindow(req.Params.From, req.Params.To)
	if err != nil {
		return nil, err
	}
	arg := db.ListPersistentParams{ServiceEnvID: env.ID, EndsAt: from, StartedAt: to}
	if req.Params.Type != nil {
		t := string(*req.Params.Type)
		arg.Type = &t
	}
	if req.Params.Action != nil {
		x := string(*req.Params.Action)
		arg.Action = &x
	}
	if req.Params.Q != nil {
		arg.Q = strings.TrimSpace(*req.Params.Q)
	}
	rows, err := s.Store.ListPersistent(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := apigen.ListPersistentActions200JSONResponse{Items: []apigen.PersistentAction{}}
	for _, r := range rows {
		end := r.EndsAt
		if r.RemovedAt != nil && r.RemovedAt.Before(end) {
			end = *r.RemovedAt
		}
		out.Items = append(out.Items, apigen.PersistentAction{
			Id: r.ID.String(), Type: apigen.PersistentActionType(r.Type), Action: apigen.PersistentActionAction(r.Action),
			Host: r.Host, Ip: r.Ip.String(), Start: r.StartedAt, End: end, Requests: r.Requests,
		})
	}
	return out, nil
}

func (s *Server) RemovePersistentAction(ctx context.Context, req apigen.RemovePersistentActionRequestObject) (apigen.RemovePersistentActionResponseObject, error) {
	a, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	notFound := titled(errNotFound("persistent_action_not_found", "This persistent action does not exist."), "Persistent action not found")
	id, err := uuid.Parse(req.ActionId)
	if err != nil {
		return nil, notFound
	}
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		n, err := q.RemovePersistent(ctx, db.RemovePersistentParams{ServiceEnvID: env.ID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			if c, err := q.PersistentExists(ctx, db.PersistentExistsParams{ServiceEnvID: env.ID, ID: id}); err != nil || c == 0 {
				if err != nil {
					return err
				}
				return notFound
			}
			return nil // already over
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "firewall.persistent_removed", "service_env", env.ID.String(), map[string]any{"action_id": id})
	})
	if err != nil {
		return nil, err
	}
	return apigen.RemovePersistentAction204Response{}, nil
}

// EdgeFirewall takes a persistent action a router started (POST /internal/edge/firewall), so that every router
// enforces it and the dashboard lists it.
func (s *Server) EdgeFirewall(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateEdge(w, r, "firewall"); !ok {
		return
	}
	var rep struct {
		ServiceEnvID uuid.UUID `json:"service_env_id"`
		RuleID       string    `json:"rule_id"`
		RuleName     string    `json:"rule_name"`
		Type         string    `json:"type"`
		Action       string    `json:"action"`
		Host         string    `json:"host"`
		IP           string    `json:"ip"`
		Start        time.Time `json:"start"`
		End          time.Time `json:"end"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&rep); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ip, err := netip.ParseAddr(rep.IP)
	now := time.Now()
	if err != nil || (rep.Type != "rate_limit" && rep.Type != "rule") || (rep.Action != "deny" && rep.Action != "challenge") ||
		len(rep.Host) > 253 || len(rep.RuleID) > 64 || len(rep.RuleName) > 100 || !rep.End.After(rep.Start) ||
		rep.End.Sub(rep.Start) > 7*24*time.Hour || rep.Start.After(now.Add(time.Minute)) || rep.End.Before(now.Add(-time.Hour)) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	orgs, err := s.serviceEnvOrgs(r, []uuid.UUID{rep.ServiceEnvID})
	if err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	org, known := orgs[rep.ServiceEnvID]
	if !known {
		writeJSON(w, http.StatusOK, map[string]bool{"stored": false})
		return
	}
	if err := s.Store.InsertPersistent(r.Context(), db.InsertPersistentParams{
		ServiceEnvID: rep.ServiceEnvID, OrgID: org, Type: rep.Type, Action: rep.Action, RuleID: rep.RuleID, RuleName: rep.RuleName,
		Host: strings.ToLower(rep.Host), Ip: ip, StartedAt: rep.Start, EndsAt: rep.End,
	}); err != nil {
		s.Log.ErrorContext(r.Context(), "edge firewall: store", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"stored": true})
}

// RegisterFirewallTasks adds the firewall's periodic work.
func (s *Server) RegisterFirewallTasks(r *background.Runner) {
	r.Add(background.Task{Name: "firewall-prune", Every: time.Hour, Run: s.PruneFirewall})
}

// PruneFirewall forgets firewall audit entries and persistent actions after 90 days.
func (s *Server) PruneFirewall(ctx context.Context) error {
	return s.Store.PruneFirewall(ctx, time.Now().Add(-90*24*time.Hour))
}
