package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/auth"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
)

// diskKeys are the settings that make up a disk.
var diskKeys = []string{"run.disk.mount_path", "run.disk.size"}

// effectiveDisk is the disk the service is configured to have, and which layer says so.
func effectiveDisk(se db.GetServiceEnvDetailRow, overrides map[string]string) (d *spec.Disk, origin string) {
	if se.BaseSpec == nil {
		return nil, ""
	}
	var base spec.Service
	if json.Unmarshal(se.BaseSpec, &base) != nil {
		return nil, ""
	}
	eff, err := spec.ApplyOverrides(se.ServiceName, &base, overrides)
	if err != nil || eff.Run.Disk == nil {
		return nil, ""
	}
	origin = "transform.yaml"
	for _, k := range diskKeys {
		if _, ok := overrides[k]; ok {
			origin = "override"
		}
	}
	return eff.Run.Disk, origin
}

func (s *Server) overridesOf(ctx context.Context, org, id uuid.UUID) (map[string]string, error) {
	out := map[string]string{}
	row, err := s.Store.GetServiceEnvSettings(ctx, db.GetServiceEnvSettingsParams{OrgID: org, ServiceEnvID: id})
	switch {
	case err == nil:
		if err := json.Unmarshal(row.Overrides, &out); err != nil {
			return nil, err
		}
	case !errors.Is(store.NotFound(err), store.ErrNotFound):
		return nil, err
	}
	return out, nil
}

func (s *Server) diskState(ctx context.Context, org uuid.UUID, se db.GetServiceEnvDetailRow) (apigen.DiskState, error) {
	out := apigen.DiskState{Driver: "local", Limit: apigen.DiskStateLimitSoft}
	overrides, err := s.overridesOf(ctx, org, se.ID)
	if err != nil {
		return out, err
	}
	if d, origin := effectiveDisk(se, overrides); d != nil {
		out.Attached = true
		o := apigen.DiskStateOrigin(origin)
		out.Origin = &o
		out.MountPath = &d.MountPath
		if n, err := spec.ParseMemory(d.Size); err == nil {
			out.SizeBytes = &n
		}
	}
	vol, err := s.Store.GetLiveVolume(ctx, se.ID)
	switch {
	case errors.Is(store.NotFound(err), store.ErrNotFound):
		return out, nil
	case err != nil:
		return out, err
	}
	if !out.Attached {
		// Detached: what is left is the data, as it was.
		out.MountPath, out.SizeBytes = &vol.MountPath, &vol.SizeBytes
	} else if vol.SizeBytes > ptrOr(out.SizeBytes, 0) {
		out.SizeBytes = &vol.SizeBytes
	}
	st := apigen.DiskStateStatus(vol.Status)
	out.Status, out.DeleteAfter = &st, vol.DeleteAfter
	if vol.UsedAt != nil {
		out.UsedBytes, out.UsedAt = &vol.UsedBytes, vol.UsedAt
	}
	if h, err := s.Store.GetHost(ctx, vol.HostID); err == nil {
		out.Host = &h.Name
	}
	switch vol.WarnLevel {
	case 1:
		w := apigen.DiskStateWarningNearlyFull
		out.Warning = &w
	case 2:
		w := apigen.DiskStateWarningFull
		out.Warning = &w
	}
	return out, nil
}

func ptrOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

func (s *Server) GetServiceEnvDisk(ctx context.Context, req apigen.GetServiceEnvDiskRequestObject) (apigen.GetServiceEnvDiskResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleViewer)
	if err != nil {
		return nil, err
	}
	se, err := s.detail(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	out, err := s.diskState(ctx, a.Org.ID, se)
	if err != nil {
		return nil, err
	}
	return apigen.GetServiceEnvDisk200JSONResponse(out), nil
}

func (s *Server) DeleteServiceEnvDisk(ctx context.Context, req apigen.DeleteServiceEnvDiskRequestObject) (apigen.DeleteServiceEnvDiskResponseObject, error) {
	a, err := s.requireOrg(ctx, req.Org, auth.RoleAdmin)
	if err != nil {
		return nil, err
	}
	se, err := s.detail(ctx, a.Org.ID, req.ServiceEnvId)
	if err != nil {
		return nil, err
	}
	err = s.Store.WithPgxTx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if _, err := q.LockServiceEnv(ctx, se.ID); err != nil {
			return err
		}
		// Read in the transaction, behind the lock a deployment takes: no release can attach the disk between this check and
		// the change.
		row, err := q.GetServiceEnvSettings(ctx, db.GetServiceEnvSettingsParams{OrgID: a.Org.ID, ServiceEnvID: se.ID})
		overrides := map[string]string{}
		switch {
		case err == nil:
			if err := json.Unmarshal(row.Overrides, &overrides); err != nil {
				return err
			}
		case !errors.Is(store.NotFound(err), store.ErrNotFound):
			return err
		}
		if d, _ := effectiveDisk(se, overrides); d != nil {
			return errConflict("disk_attached", "the service is configured to have a disk; detach it first (remove run.disk from transform.yaml or unset the run.disk settings)")
		}
		vol, err := q.GetLiveVolume(ctx, se.ID)
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return errNotFound("no_disk", "the service has no disk data")
		}
		if err != nil {
			return err
		}
		if vol.Status == "active" {
			if _, err := q.DeleteVolumeNow(ctx, se.ID); err != nil {
				return err
			}
		}
		return s.audit(ctx, q, a.Org.ID, a.P, "disk.delete", "service_env", se.ID.String(), map[string]any{"size_bytes": vol.SizeBytes})
	})
	if err != nil {
		return nil, err
	}
	out, err := s.diskState(ctx, a.Org.ID, se)
	if err != nil {
		return nil, err
	}
	return apigen.DeleteServiceEnvDisk200JSONResponse(out), nil
}

// retainDisk and keepDisk are what deleting and restoring a service do to its disk's data: it is kept for the
// retention period, and a restored service has it back.
func (s *Server) retainDisk(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	var keep time.Duration
	if s.Deploys != nil {
		keep = s.Deploys.Cfg.DiskRetention
	}
	return q.RetainVolume(ctx, db.RetainVolumeParams{ServiceEnvID: id, DeleteAfter: ptrTime(time.Now().Add(keep))})
}

func ptrTime(t time.Time) *time.Time { return &t }

// diskNotSmaller refuses an edit that would shrink a disk that has data: the host cannot take space back from files.
func (s *Server) diskNotSmaller(ctx context.Context, q *db.Queries, id uuid.UUID, eff *spec.Service) error {
	if eff.Run.Disk == nil {
		return nil
	}
	want, err := spec.ParseMemory(eff.Run.Disk.Size)
	if err != nil {
		return nil
	}
	vol, err := q.GetLiveVolume(ctx, id)
	if errors.Is(store.NotFound(err), store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if vol.Status == "active" && want < vol.SizeBytes {
		return errUnprocessable("invalid_settings", "a disk can be made larger, not smaller: it is "+spec.FormatSize(vol.SizeBytes)+" and this asks for "+spec.FormatSize(want))
	}
	return nil
}
