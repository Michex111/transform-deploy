package metricstore

import "github.com/google/uuid"

// IngestBatch is what the router reports to the control plane: the requests it served since its last report.
type IngestBatch struct {
	Items []IngestItem `json:"items"`
}

// IngestItem is one service environment's share of a report.
type IngestItem struct {
	ServiceEnvID uuid.UUID `json:"service_env_id"`
	// Status counts requests answered 1xx or 2xx, 3xx, 4xx and 5xx (and anything else).
	Status   [4]int64              `json:"status"`
	Latency  [LatencyBuckets]int64 `json:"latency"`
	BytesIn  int64                 `json:"bytes_in"`
	BytesOut int64                 `json:"bytes_out"`
}
