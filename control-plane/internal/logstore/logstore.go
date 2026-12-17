package logstore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"transform-deploy/control-plane/internal/blob"
)

// Stream says where a line came from.
type Stream int16

// Streams. System lines are the platform's own notes in the sequence, like "12 lines were dropped".
const (
	Stdout Stream = 0
	Stderr Stream = 1
	System Stream = 2
)

func (s Stream) String() string {
	switch s {
	case Stderr:
		return "stderr"
	case System:
		return "system"
	}
	return "stdout"
}

// Limits.
const (
	// MaxLine is the longest line kept, in bytes.
	MaxLine = 4096
	// MaxPast is how far back a line may be dated and still be accepted: older ones are refused,
	// because their day's partition is not worth making.
	MaxPast = 7 * 24 * time.Hour
	// futureSlack is how far ahead of the clock a line may be dated; further ahead is clamped to now.
	futureSlack = 5 * time.Minute
	// MaxQueryLimit is the most rows one query returns.
	MaxQueryLimit = 5000
)

// Line is one stored line.
type Line struct {
	ID           int64
	OrgID        uuid.UUID
	ServiceEnvID uuid.UUID
	Instance     int32
	Stream       Stream
	TS           time.Time
	Text         string
}

// Store reads and writes runtime logs.
type Store struct {
	Pool *pgxpool.Pool
	// Archive receives expired days. Nil discards them.
	Archive blob.Store
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu   sync.Mutex
	made map[string]bool // partition names known to exist
}

// New returns a Store over the pool.
func New(pool *pgxpool.Pool) *Store { return &Store{Pool: pool, made: map[string]bool{}} }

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

func partitionName(d time.Time) string { return "runtime_logs_" + d.UTC().Format("20060102") }

// clean makes text storable: valid UTF-8, no NULs, at most MaxLine bytes.
func clean(text string) string {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "�")
	}
	text = strings.ReplaceAll(text, "\x00", "")
	if len(text) > MaxLine {
		cut := MaxLine
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return text
}

// Append stores lines. It returns how many were stored and how many were refused for being dated
// further back than MaxPast.
func (s *Store) Append(ctx context.Context, lines []Line) (stored, refused int, err error) {
	now := s.now()
	floor := day(now.Add(-MaxPast))
	rows := make([][]any, 0, len(lines))
	days := map[time.Time]bool{}
	for _, l := range lines {
		ts := l.TS.UTC()
		if ts.Before(floor) {
			refused++
			continue
		}
		if ts.After(now.Add(futureSlack)) {
			ts = now
		}
		days[day(ts)] = true
		rows = append(rows, []any{l.OrgID, l.ServiceEnvID, l.Instance, int16(l.Stream), ts, clean(l.Text)})
	}
	if len(rows) == 0 {
		return 0, refused, nil
	}
	copyRows := func() (int64, error) {
		return s.Pool.CopyFrom(ctx, pgx.Identifier{"runtime_logs"},
			[]string{"org_id", "service_env_id", "instance", "stream", "ts", "line"}, pgx.CopyFromRows(rows))
	}
	for d := range days {
		if err := s.ensure(ctx, d); err != nil {
			return 0, refused, err
		}
	}
	n, err := copyRows()
	if err != nil && isNoPartition(err) {
		// Dropped between our check and the insert: forget what we knew and make them again.
		s.forget()
		for d := range days {
			if err := s.ensure(ctx, d); err != nil {
				return 0, refused, err
			}
		}
		n, err = copyRows()
	}
	if err != nil {
		return 0, refused, fmt.Errorf("store runtime logs: %w", err)
	}
	return int(n), refused, nil
}

func isNoPartition(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23514" && strings.Contains(pg.Message, "no partition")
}

func (s *Store) forget() {
	s.mu.Lock()
	s.made = map[string]bool{}
	s.mu.Unlock()
}

// ensure makes the partition for a day if it is not there. Replicas racing to make the same one
// take turns on an advisory lock.
func (s *Store) ensure(ctx context.Context, d time.Time) error {
	name := partitionName(d)
	s.mu.Lock()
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
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('runtime_logs_partitions'))`); err != nil {
		return err
	}
	from, to := d.Format("2006-01-02 15:04:05+00"), d.AddDate(0, 0, 1).Format("2006-01-02 15:04:05+00")
	// The name is built from a date and the bounds from the same date: nothing here comes from a caller's text.
	ddl := fmt.Sprintf(`create table if not exists %s partition of runtime_logs for values from ('%s') to ('%s')`, name, from, to)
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

// ---------------------------------------------------------------- reading

// Cursor is a place in the history, ordered by time and then by arrival.
type Cursor struct {
	TS time.Time
	ID int64
}

// String is the form clients send back.
func (c Cursor) String() string {
	return strconv.FormatInt(c.TS.UnixNano(), 10) + "." + strconv.FormatInt(c.ID, 10)
}

// ParseCursor reads what String wrote.
func ParseCursor(s string) (Cursor, error) {
	a, b, ok := strings.Cut(s, ".")
	if !ok {
		return Cursor{}, errors.New("not a cursor")
	}
	ns, err1 := strconv.ParseInt(a, 10, 64)
	id, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil || id < 0 {
		return Cursor{}, errors.New("not a cursor")
	}
	return Cursor{TS: time.Unix(0, ns).UTC(), ID: id}, nil
}

// CursorOf is where a line is in the history.
func CursorOf(l Line) Cursor { return Cursor{TS: l.TS, ID: l.ID} }

// Query selects lines of one service environment. OrgID is required: a query never crosses
// organizations.
type Query struct {
	OrgID, ServiceEnvID uuid.UUID
	Since, Until        time.Time // zero = open; Since is inclusive, Until exclusive
	Instance            *int32
	Stream              *Stream
	Contains            string // case-insensitive substring
	// Newest returns the newest Limit matches, oldest first. Without it, matches come oldest first
	// starting after After.
	Newest bool
	After  *Cursor
	// AfterID, when above zero, selects lines that arrived after that id, in arrival order (following).
	AfterID int64
	Limit   int
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// Query runs q. Rows come back oldest first (or in arrival order for AfterID).
func (s *Store) Query(ctx context.Context, q Query) ([]Line, error) {
	if q.OrgID == uuid.Nil || q.ServiceEnvID == uuid.Nil {
		return nil, errors.New("logstore: a query needs an organization and a service environment")
	}
	limit := q.Limit
	if limit <= 0 || limit > MaxQueryLimit {
		limit = MaxQueryLimit
	}
	args := []any{q.OrgID, q.ServiceEnvID}
	where := []string{"org_id = $1", "service_env_id = $2"}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	if !q.Since.IsZero() {
		where = append(where, "ts >= "+arg(q.Since.UTC()))
	}
	if !q.Until.IsZero() {
		where = append(where, "ts < "+arg(q.Until.UTC()))
	}
	if q.Instance != nil {
		where = append(where, "instance = "+arg(*q.Instance))
	}
	if q.Stream != nil {
		where = append(where, "stream = "+arg(int16(*q.Stream)))
	}
	if q.Contains != "" {
		where = append(where, `line ilike `+arg("%"+escapeLike(q.Contains)+"%")+` escape '\'`)
	}
	order := "ts, id"
	switch {
	case q.AfterID > 0:
		where = append(where, "id > "+arg(q.AfterID))
		order = "id"
	case q.Newest:
		order = "ts desc, id desc"
	case q.After != nil:
		where = append(where, "(ts, id) > ("+arg(q.After.TS.UTC())+", "+arg(q.After.ID)+")")
	}
	sql := `select id, org_id, service_env_id, instance, stream, ts, line from runtime_logs where ` +
		strings.Join(where, " and ") + ` order by ` + order + ` limit ` + strconv.Itoa(limit)
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Line
	for rows.Next() {
		var l Line
		var st int16
		if err := rows.Scan(&l.ID, &l.OrgID, &l.ServiceEnvID, &l.Instance, &st, &l.TS, &l.Text); err != nil {
			return nil, err
		}
		l.Stream = Stream(st)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if q.Newest {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}

// LatestID is the id of the newest stored line of a service environment, or 0.
func (s *Store) LatestID(ctx context.Context, org, serviceEnv uuid.UUID) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx,
		`select coalesce(max(id), 0) from runtime_logs where org_id = $1 and service_env_id = $2 and ts >= $3`,
		org, serviceEnv, s.now().Add(-MaxPast)).Scan(&id)
	return id, err
}
