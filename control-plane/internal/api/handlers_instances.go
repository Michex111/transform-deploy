package api

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/compute"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
)

// GetServiceEnvInstances implements apigen.StrictServerInterface.
func (s *Server) GetServiceEnvInstances(ctx context.Context, req apigen.GetServiceEnvInstancesRequestObject) (apigen.GetServiceEnvInstancesResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.detail(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	out := apigen.InstancesState{Deployed: int(se.DeployedInstances), Instances: []apigen.ServiceInstance{}}
	if out.Sleep, err = s.sleepState(ctx, se); err != nil {
		return nil, err
	}

	// What the live release asked for: its size and, when explicit, its limits.
	var live spec.RuntimeSpec
	if se.CurrentDeploymentID.Valid {
		dep, err := s.Store.GetDeployment(ctx, se.CurrentDeploymentID.UUID)
		if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return nil, err
		}
		if err == nil {
			live, _ = spec.ParseRuntimeSpec(dep.RuntimeSpec)
		}
	}
	if live.InstanceType != "" {
		out.InstanceType = &live.InstanceType
		if t, ok := s.catalog().Get(live.InstanceType); ok {
			cpu, mem := float32(t.CPU), t.Memory
			if live.NanoCPUs > 0 {
				cpu = float32(float64(live.NanoCPUs) / 1e9)
			}
			if live.MemoryBytes > 0 {
				mem = live.MemoryBytes
			}
			out.Cpu, out.MemoryBytes = &cpu, &mem
		}
	} else if live.NanoCPUs > 0 || live.MemoryBytes > 0 {
		if live.NanoCPUs > 0 {
			cpu := float32(float64(live.NanoCPUs) / 1e9)
			out.Cpu = &cpu
		}
		if live.MemoryBytes > 0 {
			mem := live.MemoryBytes
			out.MemoryBytes = &mem
		}
	}

	if active, err := s.Store.ActiveDeploymentOfServiceEnv(ctx, se.ID); err == nil {
		id := active.ID
		out.DeploymentId = &id
		if rs, err := spec.ParseRuntimeSpec(active.RuntimeSpec); err == nil {
			n := rs.Count()
			out.Desired = &n
		}
	} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return nil, err
	}
	if !se.CurrentDeploymentID.Valid {
		return apigen.GetServiceEnvInstances200JSONResponse(out), nil
	}

	targets, err := s.Store.ListDeploymentTargets(ctx, se.CurrentDeploymentID.UUID)
	if err != nil {
		return nil, err
	}
	hosts := map[uuid.UUID]db.Host{}
	apps := map[uuid.UUID]map[string]string{}
	for _, t := range targets {
		if _, ok := hosts[t.HostID]; ok {
			continue
		}
		h, err := s.Store.GetHost(ctx, t.HostID)
		if err != nil {
			return nil, err
		}
		hosts[t.HostID] = h
		rows, err := s.Store.ListHostApps(ctx, t.HostID)
		if err != nil {
			return nil, err
		}
		m := map[string]string{}
		for _, r := range rows {
			m[r.App] = r.State
		}
		apps[t.HostID] = m
	}
	readings := map[int32]db.LatestInstanceMetricsRow{}
	if rows, err := s.Store.LatestInstanceMetrics(ctx, se.ID); err == nil {
		for _, r := range rows {
			readings[r.Instance] = r
		}
	}
	for _, t := range targets {
		h := hosts[t.HostID]
		app := ""
		if t.App != nil {
			app = *t.App
		}
		inst := apigen.ServiceInstance{Instance: int(t.Instance), App: app, Host: t.HostName, HostId: t.HostID, Draining: t.DrainingAt != nil, RunningSince: t.FinishedAt}
		if t.Port.Valid {
			p := int(t.Port.Int32)
			inst.Port = &p
		}
		// What is known of a container is what its host last said: the list it gave when it connected, and the
		// readings it sends every few seconds while the container runs. A reading is the fresher of the two.
		reading, measured := readings[t.Instance]
		fresh := measured && time.Since(reading.Ts) < 2*time.Minute
		switch seen, listed := apps[t.HostID][app]; {
		case h.Status != "online":
			inst.State = "host_offline"
		case t.DrainingAt != nil:
			inst.State = "draining"
		case se.SleptAt != nil:
			inst.State = "sleeping"
		case fresh || (listed && seen == "running"):
			inst.State = "running"
		case listed:
			inst.State = "stopped"
		default:
			inst.State = "unknown"
		}
		if measured {
			r := reading
			restarts, cpu, mem := int(r.Restarts), float32(r.CpuAvg), r.MemAvg
			inst.Restarts, inst.CpuPct, inst.MemoryBytes = &restarts, &cpu, &mem
		}
		out.Instances = append(out.Instances, inst)
	}
	return apigen.GetServiceEnvInstances200JSONResponse(out), nil
}

func (s *Server) catalog() *compute.Catalog {
	if s.Instances != nil {
		return s.Instances
	}
	return compute.Default()
}
