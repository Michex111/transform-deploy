package deploy_test

import (
	"context"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/retention"
)

func TestADeploymentsHistoryExpiresWithThePlanAndTheDeploymentItselfStays(t *testing.T) {
	w := newWorld(t)
	h := w.addHost("host-1", capacity(8, 16384))
	w.apiRunning(h)
	dep := w.lastDeployment("api")
	total := w.count(`select count(*) from deployment_events where deployment_id = $1`, dep.ID)
	if total < 2 {
		t.Fatalf("a finished deployment has %d events", total)
	}
	// Age the first half past the free plan's 30 days and the rest not at all.
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update deployment_events set created_at = now() - interval '45 days'
		where id in (select id from deployment_events where deployment_id = $1 order by id limit 1)`, dep.ID); err != nil {
		t.Fatal(err)
	}
	bs, err := blob.NewFS(t.TempDir())
	must(t, err)
	run := &retention.Runner{Pool: w.app.Store.Pool, Queries: w.app.Store.Queries, Archive: bs, Plans: entitlements.StoreSource{Q: w.app.Store.Queries}, Log: slogDiscard()}
	rep, err := run.Run(context.Background())
	if err != nil || rep.Deleted < 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	if n := w.count(`select count(*) from deployment_events where deployment_id = $1`, dep.ID); n != total-1 {
		t.Fatalf("%d events left of %d: only the old one goes", n, total)
	}
	if n := w.count(`select count(*) from deployments where id = $1`, dep.ID); n != 1 {
		t.Fatal("the deployment record itself was removed")
	}
	rows := 0
	_, err = retention.Fetch(context.Background(), w.app.Store.Queries, bs, w.org.ID.String(), "deployment_events", time.Unix(0, 0), time.Now(), func([]byte) error { rows++; return nil })
	if err != nil || rows != 1 {
		t.Fatalf("archive: %d rows, %v", rows, err)
	}
}
