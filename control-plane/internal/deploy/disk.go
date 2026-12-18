package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/spec"
)

// errDiskShrinks is a release that asks for a smaller disk than the data was given.
var errDiskShrinks = errors.New("a disk can be made larger, not smaller")

// diskPlan is what a deployment has to know about the service's disk before it chooses a host.
type diskPlan struct {
	// vol is the service's live volume, if it has one.
	vol *db.Volume
	// pin is set when the release uses the disk and the data is already on a host: the service has to run there.
	pin *db.Volume
}

// diskFor reads the service's volume and what the release asks of it. It runs in start's transaction.
func (d *Deployer) diskFor(ctx context.Context, q *db.Queries, se db.ServiceEnv, rs spec.RuntimeSpec) (diskPlan, error) {
	vol, err := q.GetLiveVolume(ctx, se.ID)
	if err != nil {
		if errors.Is(store.NotFound(err), store.ErrNotFound) {
			return diskPlan{}, nil
		}
		return diskPlan{}, err
	}
	out := diskPlan{vol: &vol}
	if rs.DiskPath == "" {
		return out, nil
	}
	if vol.Status == "active" && rs.DiskBytes < vol.SizeBytes {
		return out, fmt.Errorf("%w: the disk is %s and this release asks for %s", errDiskShrinks, spec.FormatSize(vol.SizeBytes), spec.FormatSize(rs.DiskBytes))
	}
	// A volume that was only ever planned (the first deployment failed before it ran) holds nothing and may still
	// be placed anywhere.
	if vol.UsedAt != nil || se.DeployedReleaseKey != nil || vol.Status != "active" {
		out.pin = &vol
	}
	return out, nil
}

// settleDisk records the outcome of placement in the volume: made on first use, kept for good while a release uses
// it, and given a deadline when a release no longer does. It runs in start's transaction, so a deployment that does
// not start leaves the volume as it was.
func (d *Deployer) settleDisk(ctx context.Context, q *db.Queries, se db.ServiceEnv, rs spec.RuntimeSpec, disk diskPlan, plan []planned) error {
	if rs.DiskPath == "" {
		if disk.vol != nil && disk.vol.Status == "active" && disk.vol.DeleteAfter == nil {
			if err := q.RetainVolume(ctx, db.RetainVolumeParams{ServiceEnvID: se.ID, DeleteAfter: ptrTime(d.now().Add(d.Cfg.DiskRetention))}); err != nil {
				return err
			}
		}
		return nil
	}
	if len(plan) == 0 {
		return nil
	}
	host := plan[0].host.ID
	if disk.vol == nil {
		_, err := q.InsertVolume(ctx, db.InsertVolumeParams{OrgID: se.OrgID, ServiceEnvID: se.ID, HostID: host,
			Name: agentgw.VolumeName(se.ID), MountPath: rs.DiskPath, SizeBytes: rs.DiskBytes})
		return err
	}
	if disk.pin != nil {
		host = disk.pin.HostID
	}
	_, err := q.AttachVolume(ctx, db.AttachVolumeParams{ID: disk.vol.ID, MountPath: rs.DiskPath, SizeBytes: rs.DiskBytes, HostID: host})
	return err
}

// diskHostAway records, once per deployment, that the host holding the disk is why it cannot start.
func (d *Deployer) diskHostAway(ctx context.Context, dep, org, serviceEnv uuid.UUID, why string) {
	has, err := d.Store.HasDeploymentEvent(ctx, db.HasDeploymentEventParams{DeploymentID: dep, Kind: "waiting"})
	if err != nil || has {
		return
	}
	if _, err := events.Record(ctx, d.Store, events.Event{OrgID: org, ServiceEnvID: serviceEnv, Kind: events.DiskHostAway,
		Actor: events.Actor{Kind: "system"}, Payload: map[string]any{"reason": why}}); err != nil {
		d.Log.WarnContext(ctx, "record that a disk's host is away", "err", err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
