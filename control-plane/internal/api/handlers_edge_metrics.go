package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/metricstore"
	"transform-deploy/control-plane/internal/ratelimit"
	"transform-deploy/control-plane/internal/store"
)

const (
	maxIngestBody  = 2 << 20
	maxIngestItems = 5000
	// maxCount bounds any one count in a report, so a bug or a forged report cannot overflow the sums.
	maxCount = 1 << 40
)

// edgeTokenPrefix starts every per-edge token.
const edgeTokenPrefix = "edg_"

// NewEdgeToken makes a router credential: 256 random bits. Only its hash is stored.
func NewEdgeToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return edgeTokenPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// HashEdgeToken is what is stored for a router's token.
func HashEdgeToken(token string) []byte { return hashHookToken(token) }

// EdgeMetrics takes the request counts a router reports (POST /internal/edge/metrics), and tells it how many
// routers are alive so that it can take its share of each organization's request limit.
//
// A router proves who it is with its own token, looked up by hash; a revoked or unknown token is a plain 401.
// The old shared token is still accepted unless CP_EDGE_INGEST_LEGACY is off, and each such report is counted.
// A client that keeps failing is refused before its token is looked at, as everywhere else. A report is
// believed no further than the token: each service environment must exist, its organization is read from the
// database, and the time is ours.
func (s *Server) EdgeMetrics(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticateEdge(w, r, ""); !ok {
		return
	}
	var batch metricstore.IngestBatch
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxIngestBody))
	if err := dec.Decode(&batch); err != nil || len(batch.Items) > maxIngestItems {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if s.MetricStore == nil || len(batch.Items) == 0 {
		// Nothing to keep (an idle router still reports, so that it counts as alive).
		s.replyEdgesLive(w, r)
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
	s.replyEdgesLive(w, r)
}

// edgeCaller is a router that proved who it is.
type edgeCaller struct {
	ID   uuid.UUID // zero for the legacy shared token
	Name string    // the router's name ("" for the legacy shared token)
}

// authenticateEdge checks a router's credential on an internal edge route, and its rate on the route's own bucket
// (stream names the bucket: "" for the metrics report, "requests" for the request log, ...). On failure it has answered
// and ok is false.
func (s *Server) authenticateEdge(w http.ResponseWriter, r *http.Request, stream string) (edgeCaller, bool) {
	if blocked, retry := s.Rates.authBlocked(r); blocked {
		s.Rates.count(classAuthFail)
		writeProblem(w, r, tooMany(retry))
		return edgeCaller{}, false
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || got == "" {
		s.Rates.authFailed(r)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return edgeCaller{}, false
	}
	edge, err := s.Store.GetEdgeByTokenHash(r.Context(), HashEdgeToken(got))
	known := err == nil
	if err != nil && !errors.Is(store.NotFound(err), store.ErrNotFound) {
		s.Log.ErrorContext(r.Context(), "edge ingest: look up the router", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return edgeCaller{}, false
	}
	if !known {
		legacy := s.Cfg.Edge.IngestLegacy && s.Cfg.Edge.IngestToken != "" &&
			subtle.ConstantTimeCompare([]byte(got), []byte(s.Cfg.Edge.IngestToken)) == 1
		if !legacy {
			s.Rates.authFailed(r)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return edgeCaller{}, false
		}
		if s.Metrics != nil {
			s.Metrics.edgeLegacy.Inc()
		}
		if s.legacyWarn() {
			s.Log.WarnContext(r.Context(), "a router reports with the shared ingest token; give each router its own with `transform-cp edges add` and set CP_EDGE_INGEST_LEGACY=false")
		}
		return edgeCaller{}, true
	}
	key := edge.ID.String()
	if stream != "" {
		key += ":" + stream
	}
	bucket, class := s.Rates.edgeIngest, "edge_ingest"
	if stream == "wake" {
		bucket, class = s.Rates.edgeWake, "edge_wake"
	}
	if ok, retry := take(r.Context(), bucket, key); !ok {
		s.Rates.count(class)
		writeProblem(w, r, tooMany(retry))
		return edgeCaller{}, false
	}
	if stream == "wake" {
		return edgeCaller{ID: edge.ID, Name: edge.Name}, true // a visitor is waiting; the router's reports say it is alive
	}
	if err := s.Store.TouchEdge(r.Context(), edge.ID); err != nil {
		s.Log.ErrorContext(r.Context(), "edge ingest: record the report", "err", err)
	}
	return edgeCaller{ID: edge.ID, Name: edge.Name}, true
}

// legacyWarn is true at most once a minute, so that the warning about the shared token does not fill the log.
var legacyWarn = ratelimit.Throttle(time.Minute)

func (s *Server) legacyWarn() bool { return legacyWarn() }

// replyEdgesLive answers a report with how many routers have reported lately (at least this one).
func (s *Server) replyEdgesLive(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.CountLiveEdges(r.Context())
	if err != nil {
		s.Log.ErrorContext(r.Context(), "edge metrics: count live routers", "err", err)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]int64{"edges_live": max(n, 1)})
}

func clampCount(v int64) int64 { return max(0, min(v, maxCount)) }
