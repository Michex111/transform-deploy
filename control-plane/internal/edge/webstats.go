package edge

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/webstats"
)

// Speed Insights at the router: on a service whose Speed Insights is on, /_transform/insights.js is the beacon script
// and /_transform/vitals takes its reports, which go to the control plane with the next telemetry flush.

// WebPolicy is part "web" of a service environment's configuration.
type WebPolicy struct{ Insights bool }

// WebSource loads which service environments have Speed Insights on.
type WebSource struct{}

// Name implements ConfigSource.
func (WebSource) Name() string { return "web" }

// Load implements ConfigSource.
func (WebSource) Load(ctx context.Context, st *store.Store) (map[uuid.UUID]any, error) {
	ids, err := st.ListInsightsEnabled(ctx)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	out := make(map[uuid.UUID]any, len(ids))
	on := &WebPolicy{Insights: true}
	for _, id := range ids {
		out[id] = on
	}
	return out, nil
}

// BeaconStage serves the script and takes the beacon.
type BeaconStage struct {
	// Report keeps a report for the control plane; nil drops them.
	Report func(webstats.Vital)
	Now    func() time.Time
}

// Serve implements Stage.
func (b *BeaconStage) Serve(x *Exchange) bool {
	r := x.R
	if r.URL.Path != webstats.ScriptPath && r.URL.Path != webstats.BeaconPath {
		return false
	}
	pol, _ := x.Route.Env.Part("web").(*WebPolicy)
	if pol == nil || !pol.Insights {
		return false // the service's own paths, as if the router were not there
	}
	w := x.W
	x.RoutePattern = r.URL.Path
	if r.URL.Path == webstats.ScriptPath {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, webstats.Script)
		}
		return true
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, webstats.MaxBeaconBytes))
	device := webstats.DeviceOf(r.UserAgent())
	if err == nil && device != "" && x.Facts.Bot.Name == "" {
		if path, nav, vals, err := webstats.ParseBeacon(body); err == nil && b.Report != nil {
			now := time.Now()
			if b.Now != nil {
				now = b.Now()
			}
			b.Report(webstats.Vital{ServiceEnvID: x.Route.ServiceEnvID, TS: now.UnixMilli(), Route: RoutePattern(path), Path: path,
				Country: x.Facts.Country, Device: device, Nav: nav, Values: vals})
		}
	}
	w.WriteHeader(http.StatusNoContent) // a beacon gets no answer, whatever it held
	return true
}

// maxVitals bounds the reports waiting to be sent.
const maxVitals = 20000

// AddVital keeps a Speed Insights report for the next flush (dropped when too many are waiting).
func (t *Telemetry) AddVital(v webstats.Vital) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.vitals) >= maxVitals {
		t.dropped.Add(1)
		return
	}
	t.vitals = append(t.vitals, v)
}

// flushVitals sends the waiting reports, gzipped; on failure they are dropped (they are samples).
func (t *Telemetry) flushVitals(ctx context.Context) error {
	t.mu.Lock()
	vs := t.vitals
	t.vitals = nil
	t.mu.Unlock()
	if len(vs) == 0 {
		return nil
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(webstats.Batch{Vitals: vs}); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return t.post(ctx, "/internal/edge/vitals", buf.Bytes(), true)
}
