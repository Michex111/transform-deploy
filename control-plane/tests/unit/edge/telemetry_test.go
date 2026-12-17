package edge_test

import (
	"context"
	"encoding/json"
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
	// What was reported is not reported again, and an empty flush sends nothing.
	got = metricstore.IngestBatch{}
	if err := tel.Flush(context.Background()); err != nil || len(got.Items) != 0 {
		t.Errorf("%v %+v", err, got)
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
