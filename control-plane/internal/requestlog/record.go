// Package requestlog keeps what the edge routers served, one record per request: the source of observability's
// summaries and queries, firewall traffic, the CDN overview and web analytics.
//
// Records arrive from the routers in batches (POST /internal/edge/requests) and are written by COPY into a table
// partitioned by day, without foreign keys, like runtime_logs. Each record carries a weight `w`: the number of real
// requests it stands for. A router writes 1; older days are thinned by Maintain, which keeps a sample per service and
// hour and raises the weights so that every sum stays exact. So every reader sums `w` and never counts rows. Exact
// totals for the Metrics page stay in request_metrics.
//
// Privacy: no query string, header or cookie is kept, except the five utm_* parameters and the referrer. The client
// address is kept raw, because firewall traffic and persistent actions show it; it goes with the rest of the record
// when the plan's retention ends.
package requestlog

import (
	"time"

	"github.com/google/uuid"
)

// Cache results.
const (
	CacheHit    = "HIT"
	CacheMiss   = "MISS"
	CacheBypass = "BYPASS"
)

// Firewall decisions, as firewall traffic names them.
const (
	Allowed     = "allowed"
	Denied      = "denied"
	Challenged  = "challenged"
	Logged      = "logged"
	RateLimited = "rate_limited"
)

// Record is one request, as the router reports it.
type Record struct {
	// TS is when the request arrived, Unix milliseconds (the router's clock; the store clamps what is implausible).
	TS           int64     `json:"t"`
	ServiceEnvID uuid.UUID `json:"service_env_id"`
	Host         string    `json:"host"`
	Path         string    `json:"path"`
	// Route is the path pattern that matched (`/v1/users/:id`); routers that know nothing better normalise ids away.
	Route    string `json:"route"`
	Method   string `json:"method"`
	Status   int    `json:"status"`
	MS       int    `json:"ms"`   // the whole response
	TTFBMS   int    `json:"ttfb"` // until the first byte of the response
	BytesIn  int64  `json:"bytes_in"`
	BytesOut int64  `json:"bytes_out"`
	Cache    string `json:"cache,omitempty"` // HIT, MISS or BYPASS (default)

	IP          string `json:"ip,omitempty"`
	Country     string `json:"country,omitempty"`
	ASN         int    `json:"asn,omitempty"`
	ASName      string `json:"as_name,omitempty"`
	UA          string `json:"ua,omitempty"`
	BotName     string `json:"bot_name,omitempty"`
	BotCategory string `json:"bot_category,omitempty"`
	BotVerified bool   `json:"bot_verified,omitempty"`
	Referrer    string `json:"referrer,omitempty"`

	UTMSource   string `json:"utm_source,omitempty"`
	UTMMedium   string `json:"utm_medium,omitempty"`
	UTMCampaign string `json:"utm_campaign,omitempty"`
	UTMTerm     string `json:"utm_term,omitempty"`
	UTMContent  string `json:"utm_content,omitempty"`

	FirewallAction string `json:"fw_action,omitempty"` // default allowed
	FirewallRule   string `json:"fw_rule,omitempty"`

	// W is how many requests this record stands for; 0 means 1.
	W int `json:"w,omitempty"`
}

// Batch is what a router posts.
type Batch struct {
	Records []Record `json:"records"`
}

// Limits on what a router may send, and on each field, so a broken or hostile router cannot fill the database.
const (
	MaxBatchRecords = 20000
	maxField        = 512
	maxUA           = 300
)

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// Time returns the record's arrival time.
func (r Record) Time() time.Time { return time.UnixMilli(r.TS).UTC() }
