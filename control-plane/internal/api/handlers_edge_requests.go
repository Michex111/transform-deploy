package api

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/requestlog"
)

const (
	// MaxRequestLogBody is how many bytes one request-log batch may take on the wire (it is usually gzipped); the body
	// limit of the rest of the API does not apply to this route.
	MaxRequestLogBody = 16 << 20
	// maxRequestLogExpanded bounds a batch once decompressed.
	maxRequestLogExpanded = 64 << 20
)

// EdgeRequests takes the requests a router served, one record each (POST /internal/edge/requests), for the request log
// behind observability, firewall traffic, the CDN overview and web analytics. The router authenticates as for its
// metrics report, on a rate bucket of its own. A record is believed no further than the token: its service environment
// must exist, and the organization and the router's name come from our database, not from the record.
func (s *Server) EdgeRequests(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.authenticateEdge(w, r, "requests")
	if !ok {
		return
	}
	var body io.Reader = http.MaxBytesReader(w, r.Body, MaxRequestLogBody)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		defer func() { _ = zr.Close() }()
		body = io.LimitReader(zr, maxRequestLogExpanded)
	}
	var batch requestlog.Batch
	if err := json.NewDecoder(body).Decode(&batch); err != nil || len(batch.Records) > requestlog.MaxBatchRecords {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if s.RequestLog == nil || len(batch.Records) == 0 {
		writeJSON(w, http.StatusOK, map[string]int{"stored": 0, "refused": 0})
		return
	}
	seen := map[uuid.UUID]bool{}
	ids := make([]uuid.UUID, 0, 16)
	for _, rec := range batch.Records {
		if !seen[rec.ServiceEnvID] {
			seen[rec.ServiceEnvID] = true
			ids = append(ids, rec.ServiceEnvID)
		}
	}
	orgs, err := s.serviceEnvOrgs(r, ids)
	if err != nil {
		s.Log.ErrorContext(r.Context(), "edge requests: look up service environments", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	stamped := make([]requestlog.Stamped, 0, len(batch.Records))
	unknown := 0
	for _, rec := range batch.Records {
		org, known := orgs[rec.ServiceEnvID]
		if !known {
			unknown++
			continue
		}
		stamped = append(stamped, requestlog.Stamped{Record: rec, OrgID: org, Router: caller.Name})
	}
	stored, refused, err := s.RequestLog.Append(r.Context(), stamped)
	if err != nil && !errors.Is(err, r.Context().Err()) {
		s.Log.ErrorContext(r.Context(), "edge requests: store", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"stored": stored, "refused": refused + unknown})
}

// serviceEnvOrgs maps service environment ids to their organizations; ids that do not exist are left out.
func (s *Server) serviceEnvOrgs(r *http.Request, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := map[uuid.UUID]uuid.UUID{}
	rows, err := s.Store.Pool.Query(r.Context(), `select id, org_id from service_envs where id = any($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, org uuid.UUID
		if err := rows.Scan(&id, &org); err != nil {
			return nil, err
		}
		out[id] = org
	}
	return out, rows.Err()
}

// writeJSON answers a plain (non-generated) route with a JSON body.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
