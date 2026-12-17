package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/metricstore"
)

const (
	maxIngestBody  = 2 << 20
	maxIngestItems = 5000
	// maxCount bounds any one count in a report, so a bug or a forged report cannot overflow the sums.
	maxCount = 1 << 40
)

// EdgeMetrics takes the request counts a router reports (POST /internal/edge/metrics). The router proves who it
// is with the shared ingest token, and is believed no further than that: each service environment must exist,
// its organization is read from the database, and the time is ours.
func (s *Server) EdgeMetrics(w http.ResponseWriter, r *http.Request) {
	token := s.Cfg.Edge.IngestToken
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" || !ok || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if s.MetricStore == nil {
		http.Error(w, "metrics are not enabled", http.StatusServiceUnavailable)
		return
	}
	var batch metricstore.IngestBatch
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxIngestBody))
	if err := dec.Decode(&batch); err != nil || len(batch.Items) > maxIngestItems {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	ids := make([]uuid.UUID, 0, len(batch.Items))
	for _, it := range batch.Items {
		ids = append(ids, it.ServiceEnvID)
	}
	orgs := map[uuid.UUID]uuid.UUID{}
	rows, err := s.Store.Pool.Query(r.Context(), `select id, org_id from service_envs where id = any($1)`, ids)
	if err != nil {
		s.Log.ErrorContext(r.Context(), "edge metrics: look up service environments", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	for rows.Next() {
		var id, org uuid.UUID
		if err := rows.Scan(&id, &org); err != nil {
			rows.Close()
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		orgs[id] = org
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	now := time.Now().UTC()
	points := make([]metricstore.RequestPoint, 0, len(batch.Items))
	for _, it := range batch.Items {
		org, known := orgs[it.ServiceEnvID]
		if !known {
			continue
		}
		p := metricstore.RequestPoint{ServiceEnvID: it.ServiceEnvID, OrgID: org, TS: now, BytesIn: clampCount(it.BytesIn), BytesOut: clampCount(it.BytesOut)}
		for i, v := range it.Status {
			p.Status[i] = clampCount(v)
		}
		for i, v := range it.Latency {
			p.Latency[i] = clampCount(v)
		}
		points = append(points, p)
	}
	if err := s.MetricStore.AppendRequests(r.Context(), points); err != nil && !errors.Is(err, r.Context().Err()) {
		s.Log.ErrorContext(r.Context(), "edge metrics: store", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func clampCount(v int64) int64 { return max(0, min(v, maxCount)) }
