package edge_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/metricstore"
)

func TestTelemetryCountsByStatusClassLatencyAndBytes(t *testing.T) {
	var got metricstore.IngestBatch
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	tel := &edge.Telemetry{URL: srv.URL, Token: "a-long-shared-secret", Log: nil}
	a, b := uuid.New(), uuid.New()
	tel.Record(a, 200, 10, 100, 3*time.Millisecond)
	tel.Record(a, 101, -1, 0, time.Millisecond)
	tel.Record(a, 302, 0, 0, time.Millisecond)
	tel.Record(a, 404, 5, 50, 20*time.Millisecond)
	tel.Record(a, 503, 0, 7, 2*time.Minute)
	tel.Record(b, 200, 0, 1, time.Millisecond)
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer a-long-shared-secret" {
		t.Errorf("authorization %q", auth)
	}
	byID := map[uuid.UUID]metricstore.IngestItem{}
	for _, it := range got.Items {
		byID[it.ServiceEnvID] = it
	}
	ia := byID[a]
	if ia.Status != [4]int64{2, 1, 1, 1} {
		t.Errorf("status classes %v", ia.Status)
	}
	if ia.BytesIn != 15 || ia.BytesOut != 157 {
		t.Errorf("bytes in %d out %d (an unknown request length counts nothing)", ia.BytesIn, ia.BytesOut)
	}
	var total int64
	for _, n := range ia.Latency {
		total += n
	}
	if total != 5 || ia.Latency[10] != 1 || ia.Latency[0] != 3 {
		t.Errorf("latency %v", ia.Latency)
	}
	if byID[b].Status[0] != 1 {
		t.Errorf("%v", byID[b])
	}
	// What was reported is not reported again. An idle router still reports, with nothing in it: that is how
	// the control plane knows it is alive.
	got = metricstore.IngestBatch{}
	if err := tel.Flush(context.Background()); err != nil || len(got.Items) != 0 {
		t.Errorf("%v %+v", err, got)
	}
}

func TestAnIdleRouterStillReportsAndLearnsHowManyRoutersAreAlive(t *testing.T) {
	var posts atomic.Int32
	var live atomic.Int64
	live.Store(3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"edges_live": %d}`, live.Load()))
	}))
	defer srv.Close()
	tel := &edge.Telemetry{URL: srv.URL, Token: "a-long-shared-secret"}
	if tel.Live() != 1 {
		t.Fatalf("before any report a router assumes it is alone: %d", tel.Live())
	}
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 1 || tel.Live() != 3 {
		t.Fatalf("an empty flush must still report: posts=%d live=%d", posts.Load(), tel.Live())
	}
	live.Store(2)
	if err := tel.Flush(context.Background()); err != nil || tel.Live() != 2 {
		t.Fatalf("the count follows the control plane: %v live=%d", err, tel.Live())
	}
	// An old control plane answers 204 with no body: the router keeps what it knew, never less than 1.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	if err := tel.Flush(context.Background()); err != nil || tel.Live() != 2 {
		t.Fatalf("%v live=%d", err, tel.Live())
	}
}

func TestACountThatCouldNotBeReportedIsKeptForTheNextReport(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	var got metricstore.IngestBatch
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	tel := &edge.Telemetry{URL: srv.URL, Token: "a-long-shared-secret"}
	id := uuid.New()
	tel.Record(id, 200, 0, 10, time.Millisecond)
	if err := tel.Flush(context.Background()); err == nil {
		t.Fatal("a refused report was not an error")
	}
	tel.Record(id, 500, 0, 20, time.Millisecond) // arrives while the control plane is down
	fail.Store(false)
	if err := tel.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].Status != [4]int64{1, 0, 0, 1} || got.Items[0].BytesOut != 30 {
		t.Fatalf("%+v", got)
	}
}

func TestTelemetryNeverFollowsARedirectWithItsToken(t *testing.T) {
	var elsewhere atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Store(true) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	tel := &edge.Telemetry{URL: srv.URL, Token: "a-long-shared-secret"}
	tel.Record(uuid.New(), 200, 0, 0, time.Millisecond)
	if err := tel.Flush(context.Background()); err == nil {
		t.Error("a redirect counted as success")
	}
	if elsewhere.Load() {
		t.Fatal("the token was sent to the redirect's target")
	}
}
