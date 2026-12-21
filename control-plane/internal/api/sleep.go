package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/background"
	"transform-deploy/control-plane/internal/deploy"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/control-plane/internal/webhooks"
	"transform-deploy/core/spec"
)

// Sleep and wake. The sleep task pauses container services that have been idle longer than their run.sleep.after (and
// whose run.sleep.enabled is on, which a plan without always-on cannot turn off); Wake resumes one, for its next
// request (the routers ask through POST /internal/edge/wake) or for wakeServiceEnv. Wake is the only clock of wake time.

// wakeTimeout is how long a wake waits for the hosts to resume the containers.
const wakeTimeout = 30 * time.Second

// errNotAsleep is a wake of a service that is awake.
var errNotAsleep = errors.New("not asleep")

// sleepOf is a service's effective sleep: its settings, with the plan's caps.
func (s *Server) sleepOf(ctx context.Context, org uuid.UUID, serviceName string, base, overrides []byte) (bool, int, error) {
	var svc spec.Service
	if err := json.Unmarshal(base, &svc); err != nil {
		return false, 0, err
	}
	ov := map[string]string{}
	if len(overrides) > 0 {
		if err := json.Unmarshal(overrides, &ov); err != nil {
			return false, 0, err
		}
	}
	eff, err := spec.ApplyOverrides(serviceName, &svc, ov)
	if err != nil {
		eff = &svc // overrides that no longer apply (the base changed) do not stop sleep
	}
	enabled, after := eff.SleepConfig()
	p, err := s.plans().PlanOf(ctx, org)
	if err != nil {
		return false, 0, err
	}
	if !p.Limits.AlwaysOn {
		enabled = true
	}
	if m := p.Limits.SleepAfterMaxMin; m > 0 && after > m {
		after = m
	}
	return enabled, after, nil
}

// RegisterSleepTasks adds the idle check, every minute.
func (s *Server) RegisterSleepTasks(r *background.Runner) {
	r.Add(background.Task{Name: "sleep", Every: time.Minute, Run: s.SleepIdle})
}

// SleepIdle puts every service to sleep that has been idle past its time.
func (s *Server) SleepIdle(ctx context.Context) error {
	if s.Gateway == nil {
		return nil
	}
	rows, err := s.Store.ListSleepCandidates(ctx)
	if err != nil {
		return err
	}
	var errs []error
	now := time.Now()
	for _, r := range rows {
		enabled, after, err := s.sleepOf(ctx, r.OrgID, r.ServiceName, r.BaseSpec, r.Overrides)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.ID, err))
			continue
		}
		if !enabled || now.Sub(r.BusyAt) < time.Duration(after)*time.Minute {
			continue
		}
		if err := s.Sleep(ctx, r.ID); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Sleep marks a service asleep (the routers start holding its requests) and tells its hosts to pause it.
func (s *Server) Sleep(ctx context.Context, id uuid.UUID) error {
	var se db.ServiceEnv
	err := s.Store.WithTx(ctx, func(q *db.Queries) error {
		var err error
		if se, err = q.MarkAsleep(ctx, id); err != nil {
			return err
		}
		return webhooks.Emit(ctx, q, webhooks.Event{OrgID: se.OrgID, Kind: webhooks.ServiceSleeping, ProjectID: se.ProjectID, ServiceEnvID: se.ID,
			Payload: map[string]any{"service_env_id": se.ID.String()}})
	})
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil // woke, suspended or deleted meanwhile
		}
		return err
	}
	targets, err := s.Store.ListTargetsOfDeployment(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if t.DrainingAt != nil {
			continue
		}
		cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_SleepContainer{SleepContainer: &pb.SleepContainer{App: deploy.InstanceApp(se.ID, int(t.Instance))}}}
		if _, err := s.Gateway.SubmitAs(ctx, t.HostID, "c-"+uuid.NewString(), cmd, time.Now().Add(wakeTimeout)); err != nil {
			s.Log.WarnContext(ctx, "sleep: pause an instance", "service_env_id", se.ID, "instance", t.Instance, "err", err)
		}
	}
	s.Log.InfoContext(ctx, "service asleep", "service_env_id", se.ID)
	return nil
}

// wakes are the wakes in progress on this replica, so the requests that arrive together share one.
var wakes = struct {
	sync.Mutex
	m map[uuid.UUID]*wakeCall
}{m: map[uuid.UUID]*wakeCall{}}

type wakeCall struct {
	done chan struct{}
	ms   int
	err  error
}

// Wake resumes a sleeping service and answers when its hosts say it runs again; it returns how long that took.
func (s *Server) Wake(ctx context.Context, id uuid.UUID, trigger string) (int, error) {
	wakes.Lock()
	if c, ok := wakes.m[id]; ok {
		wakes.Unlock()
		select {
		case <-c.done:
			return c.ms, c.err
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	c := &wakeCall{done: make(chan struct{})}
	wakes.m[id] = c
	wakes.Unlock()
	c.ms, c.err = s.wake(context.WithoutCancel(ctx), id, trigger)
	wakes.Lock()
	delete(wakes.m, id)
	wakes.Unlock()
	close(c.done)
	return c.ms, c.err
}

func (s *Server) wake(ctx context.Context, id uuid.UUID, trigger string) (int, error) {
	if s.Gateway == nil {
		return 0, errUnavailable("deployments are not configured on this control plane")
	}
	start := time.Now()
	se, err := s.Store.GetServiceEnvByID(ctx, id)
	if err != nil {
		return 0, err
	}
	if se.SleptAt == nil {
		return 0, errNotAsleep
	}
	targets, err := s.Store.ListTargetsOfDeployment(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return 0, err
	}
	var ids []string
	for _, t := range targets {
		if t.DrainingAt != nil {
			continue
		}
		cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_WakeContainer{WakeContainer: &pb.WakeContainer{App: deploy.InstanceApp(se.ID, int(t.Instance))}}}
		rid, err := s.Gateway.SubmitAs(ctx, t.HostID, "c-"+uuid.NewString(), cmd, time.Now().Add(wakeTimeout))
		if err != nil {
			return 0, err
		}
		ids = append(ids, rid)
	}
	wctx, cancel := context.WithTimeout(ctx, wakeTimeout)
	defer cancel()
	for _, rid := range ids {
		c, err := s.Gateway.Await(wctx, rid)
		if err != nil {
			if wctx.Err() != nil {
				return 0, errors.New("the hosts did not resume the service in time")
			}
			return 0, err
		}
		if c.Status != "succeeded" {
			return 0, fmt.Errorf("a host could not resume the service (%s)", c.Status)
		}
	}
	ms := int(time.Since(start).Milliseconds())
	err = s.Store.WithTx(ctx, func(q *db.Queries) error {
		if _, err := q.MarkAwake(ctx, id); err != nil {
			if errors.Is(store.NotFound(err), store.ErrNotFound) {
				return nil // another replica's wake got there first
			}
			return err
		}
		if err := q.InsertWake(ctx, db.InsertWakeParams{ServiceEnvID: id, OrgID: se.OrgID, Ms: int32(min(ms, 1<<30)), Trigger: trigger}); err != nil { //nolint:gosec // bounded
			return err
		}
		return webhooks.Emit(ctx, q, webhooks.Event{OrgID: se.OrgID, Kind: webhooks.ServiceWoke, ProjectID: se.ProjectID, ServiceEnvID: id,
			Payload: map[string]any{"service_env_id": id.String(), "woke_in_ms": ms, "trigger": trigger}})
	})
	if err != nil {
		return 0, err
	}
	s.Log.InfoContext(ctx, "service woke", "service_env_id", id, "ms", ms, "trigger", trigger)
	return ms, nil
}

// EdgeWake is POST /internal/edge/wake: a router holds requests for a sleeping service and asks for it to wake. With
// "wait": true it answers when the hosts have resumed the service, {"awake": true, "woke_in_ms": n}, and the router
// sends the requests on at once; without, it answers 202 and the router waits for its route table to say so.
func (s *Server) EdgeWake(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateEdge(w, r, "wake"); !ok {
		return
	}
	var body struct {
		ServiceEnvID uuid.UUID `json:"service_env_id"`
		Wait         bool      `json:"wait"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil || body.ServiceEnvID == uuid.Nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	wake := func(ctx context.Context) (int, error) {
		ms, err := s.Wake(ctx, body.ServiceEnvID, "request")
		if err != nil && !errors.Is(err, errNotAsleep) && !errors.Is(store.NotFound(err), store.ErrNotFound) {
			s.Log.WarnContext(ctx, "wake for a request", "service_env_id", body.ServiceEnvID, "err", err)
		}
		return ms, err
	}
	if !body.Wait {
		bg := context.WithoutCancel(r.Context())
		go func() {
			ctx, cancel := context.WithTimeout(bg, wakeTimeout+5*time.Second)
			defer cancel()
			_, _ = wake(ctx)
		}()
		w.WriteHeader(http.StatusAccepted)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), wakeTimeout+5*time.Second)
	defer cancel()
	ms, err := wake(ctx)
	switch {
	case err == nil, errors.Is(err, errNotAsleep): // awake, by this wake or another
	case errors.Is(store.NotFound(err), store.ErrNotFound):
		http.Error(w, "no such service", http.StatusNotFound)
		return
	default:
		http.Error(w, "the service could not be woken", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"awake": true, "woke_in_ms": ms})
}

func (s *Server) WakeServiceEnv(ctx context.Context, req apigen.WakeServiceEnvRequestObject) (apigen.WakeServiceEnvResponseObject, error) {
	_, env, err := s.firewallEnv(ctx, req.Org, req.ServiceEnvId, auth.RoleDeveloper)
	if err != nil {
		return nil, err
	}
	switch {
	case env.DeletedAt != nil:
		return nil, titled(errConflict("deleted", "This service was deleted; restore it instead."), "Deleted")
	case env.SuspendedAt != nil:
		return nil, titled(errConflict("suspended", "This service is suspended; resume it instead."), "Suspended")
	case env.SleptAt == nil:
		return nil, titled(errConflict("not_asleep", "This service is awake."), "Not asleep")
	}
	ms, err := s.Wake(ctx, env.ID, "api")
	if err != nil {
		if errors.Is(err, errNotAsleep) {
			return nil, titled(errConflict("not_asleep", "This service is awake."), "Not asleep")
		}
		var e *Error
		if errors.As(err, &e) {
			return nil, e
		}
		return nil, errUnavailable("the service could not be woken: " + err.Error())
	}
	return apigen.WakeServiceEnv200JSONResponse{WokeInMs: ms}, nil
}

// sleepState is what the instances page shows of a container service's sleep.
func (s *Server) sleepState(ctx context.Context, se db.GetServiceEnvDetailRow) (*apigen.SleepState, error) {
	if se.ServiceType != spec.TypeContainer {
		return nil, nil
	}
	var overrides []byte
	if row, err := s.Store.GetServiceEnvSettings(ctx, db.GetServiceEnvSettingsParams{OrgID: se.OrgID, ServiceEnvID: se.ID}); err == nil {
		overrides = row.Overrides
	} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return nil, err
	}
	out := &apigen.SleepState{Sleeping: se.SleptAt != nil, SleptAt: se.SleptAt}
	if se.BaseSpec != nil {
		enabled, after, err := s.sleepOf(ctx, se.OrgID, se.ServiceName, se.BaseSpec, overrides)
		if err != nil {
			return nil, err
		}
		out.Enabled, out.AfterMin = enabled, after
	} else {
		out.Enabled, out.AfterMin = true, spec.DefaultSleepAfterMin
	}
	st, err := s.Store.WakeStats(ctx, se.ID)
	if err != nil {
		return nil, err
	}
	out.Wakes24h = int(st.Wakes)
	if st.P50 >= 0 {
		p := int(st.P50)
		out.WakeP50Ms = &p
	}
	return out, nil
}
