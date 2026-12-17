package deploy

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
)

// EnsurePlatformDomain gives a service environment its name under the platform domain
// (<service>-<org>.<domain>) if it has none. The name is kept for good: renaming a service later
// does not move it. If another service already holds the name, this one gets the same name with the
// start of its own id added, so names never collide and never depend on who asked first twice.
func (d *Deployer) EnsurePlatformDomain(ctx context.Context, serviceEnvID uuid.UUID) error {
	if d.Edge.Domain == "" {
		return nil
	}
	if _, err := d.Store.GetPlatformDomain(ctx, serviceEnvID); err == nil {
		return nil
	} else if !errors.Is(store.NotFound(err), store.ErrNotFound) {
		return err
	}
	p, err := d.Store.GetPlatformNameParts(ctx, serviceEnvID)
	if err != nil {
		return err
	}
	label := edge.PlatformLabel(p.ServiceName, p.EnvName, p.OrgSlug, p.IsDefault)
	for _, l := range []string{label, edge.WithSuffix(label, serviceEnvID)} {
		_, err := d.Store.InsertPlatformDomain(ctx, db.InsertPlatformDomainParams{OrgID: p.OrgID, ServiceEnvID: serviceEnvID, Hostname: edge.PlatformHostname(l, d.Edge.Domain)})
		if err == nil {
			return nil
		}
		if !errors.Is(store.NotFound(err), store.ErrNotFound) {
			return err
		}
		// No row: the name is taken, or this environment got its name in the meantime.
		if _, err := d.Store.GetPlatformDomain(ctx, serviceEnvID); err == nil {
			return nil
		}
	}
	return fmt.Errorf("no free platform hostname for service environment %s", serviceEnvID)
}

// backfillDomains names service environments that were deployed before names were turned on (or whose
// naming failed after a deployment).
func (d *Deployer) backfillDomains(ctx context.Context) {
	if d.Edge.Domain == "" {
		return
	}
	rows, err := d.Store.ListServiceEnvsWithoutPlatformDomain(ctx, 100)
	if err != nil {
		d.Log.ErrorContext(ctx, "list service environments without a hostname", "err", err)
		return
	}
	for _, r := range rows {
		if err := d.EnsurePlatformDomain(ctx, r.ID); err != nil {
			d.Log.ErrorContext(ctx, "name a service environment", "service_env_id", r.ID.String(), "err", err)
		}
	}
}
