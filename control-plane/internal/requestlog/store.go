package requestlog

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store writes and reads the request log.
type Store struct {
	Pool *pgxpool.Pool
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu   sync.Mutex
	made map[string]bool
}

// New returns a Store over pool.
func New(pool *pgxpool.Pool) *Store { return &Store{Pool: pool, made: map[string]bool{}} }

// MaxPast is how old a reported request may be; older ones are refused (a router that was cut off for longer has
// nothing useful to add, and partitions that old may be gone).
const MaxPast = 2 * 24 * time.Hour

// futureSlack is how far ahead of our clock a router's clock may be before its times are taken as ours.
const futureSlack = 5 * time.Minute

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func day(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func partitionName(d time.Time) string { return "edge_requests_" + d.UTC().Format("20060102") }

// Stamped is a record with what the control plane knows and the router does not: the organization, which router
// sent it.
type Stamped struct {
	Record
	OrgID  uuid.UUID
	Router string
}

var columns = []string{"ts", "org_id", "service_env_id", "w", "host", "path", "route", "method", "status", "ms", "ttfb_ms",
	"bytes_in", "bytes_out", "cache", "ip", "country", "asn", "as_name", "ua", "bot_name", "bot_category", "bot_verified",
	"referrer", "utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content", "router", "fw_action", "fw_rule"}

// Append stores records. It refuses (and counts) records older than MaxPast and takes the time of records from the
// future as now.
func (s *Store) Append(ctx context.Context, recs []Stamped) (stored, refused int, err error) {
	now := s.now()
	rows := make([][]any, 0, len(recs))
	days := map[time.Time]bool{}
	for _, r := range recs {
		ts := r.Time()
		if ts.Before(now.Add(-MaxPast)) {
			refused++
			continue
		}
		if ts.After(now.Add(futureSlack)) {
			ts = now
		}
		days[day(ts)] = true
		rows = append(rows, row(r, ts))
	}
	if len(rows) == 0 {
		return 0, refused, nil
	}
	for d := range days {
		if err := s.ensure(ctx, d); err != nil {
			return 0, refused, err
		}
	}
	copyIn := func() error {
		_, err := s.Pool.CopyFrom(ctx, pgx.Identifier{"edge_requests"}, columns, pgx.CopyFromRows(rows))
		return err
	}
	if err := copyIn(); err != nil {
		if !isNoPartition(err) {
			return 0, refused, err
		}
		// A partition was dropped behind our back (by Maintain on another replica): make it again once.
		s.forget()
		for d := range days {
			if err := s.ensure(ctx, d); err != nil {
				return 0, refused, err
			}
		}
		if err := copyIn(); err != nil {
			return 0, refused, err
		}
	}
	return len(rows), refused, nil
}

func row(r Stamped, ts time.Time) []any {
	w := max(r.W, 1)
	cache := r.Cache
	if cache != CacheHit && cache != CacheMiss {
		cache = CacheBypass
	}
	var ip *netip.Addr
	if a, err := netip.ParseAddr(r.IP); err == nil {
		a = a.Unmap()
		ip = &a
	}
	action := r.FirewallAction
	switch action {
	case Denied, Challenged, Logged, RateLimited:
	default:
		action = Allowed
	}
	method := strings.ToUpper(clip(r.Method, 16))
	if method == "" {
		method = "GET"
	}
	path := clip(r.Path, maxField)
	if path == "" {
		path = "/"
	}
	route := clip(r.Route, maxField)
	if route == "" {
		route = path
	}
	return []any{
		ts, r.OrgID, r.ServiceEnvID, int32(min(w, 1<<30)), clip(strings.ToLower(r.Host), 253), path, route, method,
		int16(max(0, min(r.Status, 999))), int32(max(0, min(r.MS, 1<<30))), int32(max(0, min(r.TTFBMS, 1<<30))),
		max(r.BytesIn, 0), max(r.BytesOut, 0), cache, ip, clip(strings.ToUpper(r.Country), 2), int32(max(0, min(r.ASN, math.MaxInt32))),
		clip(r.ASName, 120), clip(r.UA, maxUA), clip(r.BotName, 64), clip(r.BotCategory, 32), r.BotVerified,
		clip(r.Referrer, maxField), clip(r.UTMSource, 200), clip(r.UTMMedium, 200), clip(r.UTMCampaign, 200),
		clip(r.UTMTerm, 200), clip(r.UTMContent, 200), clip(r.Router, 63), action, clip(r.FirewallRule, 120),
	}
}

func isNoPartition(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23514" && strings.Contains(pe.Message, "no partition")
}

func (s *Store) forget() {
	s.mu.Lock()
	s.made = map[string]bool{}
	s.mu.Unlock()
}

// ensure makes the partition for day d if it does not exist.
func (s *Store) ensure(ctx context.Context, d time.Time) error {
	name := partitionName(d)
	s.mu.Lock()
	if s.made == nil {
		s.made = map[string]bool{}
	}
	ok := s.made[name]
	s.mu.Unlock()
	if ok {
		return nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('edge_requests_partitions'))`); err != nil {
		return err
	}
	from, to := d.Format("2006-01-02 15:04:05+00"), d.AddDate(0, 0, 1).Format("2006-01-02 15:04:05+00")
	// The name and bounds are built from a date: nothing here comes from a caller's text.
	ddl := fmt.Sprintf(`create table if not exists %s partition of edge_requests for values from ('%s') to ('%s')`, name, from, to)
	if _, err := tx.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("make partition %s: %w", name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.made[name] = true
	s.mu.Unlock()
	return nil
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
