package agentgw

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/events"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// How long a removal may wait for its host before it counts as failed, and how long to wait before asking again.
const (
	removeDeadline = time.Hour
	removeRetry    = 10 * time.Minute
)

// VolumeLevel is how full a disk counts as: 0 fine, 1 nearly full, 2 full. It rises at 80% and 100% of the size and
// falls only well below them (75% and 95%), so a disk that hovers around a threshold is announced once, not every
// minute. prev is the level it had.
func VolumeLevel(used, size int64, prev int) int {
	if size <= 0 {
		return prev
	}
	lvl := prev
	switch {
	case used >= size:
		lvl = 2
	case lvl == 2 && used*100 < size*95:
		lvl = 1
	}
	if lvl < 1 && used*100 >= size*80 {
		lvl = 1
	}
	if lvl == 1 && used*100 < size*75 {
		lvl = 0
	}
	return lvl
}

// recordVolumes stores what the host says its volumes hold and announces a disk that fills up.
func (g *Gateway) recordVolumes(ctx context.Context, s *session, m *pb.Metrics, now time.Time) {
	var reported int
	for _, c := range m.GetContainers() {
		reported += len(c.GetVolumes())
	}
	if reported == 0 {
		return
	}
	rows, err := g.Store.ListVolumesOnHost(ctx, s.host.ID)
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: list volumes for usage", "err", err)
		return
	}
	byName := make(map[string]db.Volume, len(rows))
	for _, v := range rows {
		byName[v.Name] = v
	}
	for _, c := range m.GetContainers() {
		for _, u := range c.GetVolumes() {
			v, ok := byName[u.GetName()]
			if !ok {
				continue
			}
			used := int64(min(u.GetUsedBytes(), math.MaxInt64))
			level := VolumeLevel(used, v.SizeBytes, int(v.WarnLevel))
			if err := g.Store.SetVolumeUsage(ctx, db.SetVolumeUsageParams{ID: v.ID, UsedBytes: used, UsedAt: &now, WarnLevel: int32(level)}); err != nil { //nolint:gosec // 0..2
				g.Log.ErrorContext(ctx, "agent gateway: store volume usage", "err", err)
				continue
			}
			if level <= int(v.WarnLevel) {
				continue
			}
			kind := events.DiskNearlyFull
			if level == 2 {
				kind = events.DiskFull
			}
			if _, err := events.Record(ctx, g.Store, events.Event{OrgID: v.OrgID, ServiceEnvID: v.ServiceEnvID, Kind: kind, Actor: events.System,
				Payload: map[string]any{"used_bytes": used, "size_bytes": v.SizeBytes}}); err != nil {
				g.Log.ErrorContext(ctx, "agent gateway: record a disk filling up", "err", err)
			}
		}
	}
}

// maintainVolumes sends the removal of data whose time has come, and notes which removals are done. Nothing else ever
// deletes a disk's data. Every replica runs it; a removal that two of them send is harmless (the agent treats a volume
// that is already gone as removed).
func (g *Gateway) maintainVolumes(ctx context.Context) {
	due, err := g.Store.ListVolumesDue(ctx, ptr(g.now()))
	if err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: list disks to remove", "err", err)
		return
	}
	for _, v := range due {
		switch v.Status {
		case "active":
			g.startVolumeRemoval(ctx, v)
		case "removing":
			g.finishVolumeRemoval(ctx, v)
		}
	}
}

func (g *Gateway) startVolumeRemoval(ctx context.Context, v db.Volume) {
	id := "c-" + uuid.NewString()
	// Recorded first: a crash before the command exists is found by finishVolumeRemoval, which asks again.
	if err := g.Store.MarkVolumeRemoving(ctx, db.MarkVolumeRemovingParams{ID: v.ID, RemoveRequest: &id}); err != nil {
		g.Log.ErrorContext(ctx, "agent gateway: mark a disk as being removed", "err", err)
		return
	}
	cmd := &pb.ControlMessage{Payload: &pb.ControlMessage_RemoveVolume{RemoveVolume: &pb.RemoveVolume{Name: v.Name}}}
	if _, err := g.SubmitAs(ctx, v.HostID, id, cmd, g.now().Add(removeDeadline)); err != nil {
		g.Log.WarnContext(ctx, "agent gateway: send the removal of a disk", "err", err)
		_ = g.Store.RetryVolumeRemoval(ctx, db.RetryVolumeRemovalParams{ID: v.ID, DeleteAfter: ptr(g.now().Add(removeRetry))})
	}
}

func (g *Gateway) finishVolumeRemoval(ctx context.Context, v db.Volume) {
	retry := func() {
		if err := g.Store.RetryVolumeRemoval(ctx, db.RetryVolumeRemovalParams{ID: v.ID, DeleteAfter: ptr(g.now().Add(removeRetry))}); err != nil {
			g.Log.ErrorContext(ctx, "agent gateway: retry the removal of a disk", "err", err)
		}
	}
	if v.RemoveRequest == nil {
		retry()
		return
	}
	cmd, err := g.Store.GetCommand(ctx, *v.RemoveRequest)
	switch {
	case errors.Is(store.NotFound(err), store.ErrNotFound):
		retry()
	case err != nil:
		g.Log.ErrorContext(ctx, "agent gateway: look up the removal of a disk", "err", err)
	case cmd.Status == "succeeded":
		if err := g.Store.MarkVolumeRemoved(ctx, v.ID); err != nil {
			g.Log.ErrorContext(ctx, "agent gateway: mark a disk as removed", "err", err)
			return
		}
		if _, err := events.Record(ctx, g.Store, events.Event{OrgID: v.OrgID, ServiceEnvID: v.ServiceEnvID, Kind: events.DiskRemoved, Actor: events.System,
			Payload: map[string]any{"size_bytes": v.SizeBytes}}); err != nil {
			g.Log.ErrorContext(ctx, "agent gateway: record the removal of a disk", "err", err)
		}
	case cmd.Status == "failed" || cmd.Status == "interrupted" || cmd.Status == "canceled" || cmd.Status == "expired":
		// The host refused (the disk may still be mounted by a container that is stopping), lost the command, or never got it.
		retry()
	}
}
