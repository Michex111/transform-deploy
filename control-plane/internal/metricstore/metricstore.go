package metricstore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Resolutions, in seconds per point.
const (
	ResRaw    = 0
	ResMinute = 60
	ResHour   = 3600
)

// How long each resolution is kept at least; the hour rollups are kept for the plan's retention.
const (
	KeepRaw    = 24 * time.Hour
	KeepMinute = 7 * 24 * time.Hour
)

// RawStep is the shortest step of a query over raw points: samples come every few seconds.
const RawStep = 5 * time.Second

// MaxPoints is the most points one series has in an answer.
const MaxPoints = 1000

// LatencyBounds are the upper bounds, in seconds, of the first ten latency buckets; the eleventh is
// everything slower. The router counts into these and the percentiles are read back from them.
var LatencyBounds = func() []float64 {
	out := make([]float64, 10)
	b := 0.005
	for i := range out {
		out[i] = b
		b *= 2.5
	}
	return out
}()

// LatencyBuckets is how many buckets a latency histogram has.
const LatencyBuckets = 11

// Store reads and writes metrics.
type Store struct {
	Pool *pgxpool.Pool
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// New returns a Store over the pool.
func New(pool *pgxpool.Pool) *Store { return &Store{Pool: pool} }

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Sample is one reading of one instance of a service.
type Sample struct {
	ServiceEnvID, OrgID uuid.UUID
	Instance            int32
	TS                  time.Time
	CPU                 float64 // percent of one CPU
	Mem, MemLimit       uint64
	NetRx, NetTx        uint64
	Restarts            uint32
}

func clampInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v) //nolint:gosec // bounded above
}

// AppendSamples stores readings. A reading of the same instance at the same instant is kept once.
func (s *Store) AppendSamples(ctx context.Context, samples []Sample) error {
	if len(samples) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, m := range samples {
		cpu := m.CPU
		if math.IsNaN(cpu) || math.IsInf(cpu, 0) || cpu < 0 {
			cpu = 0
		}
		b.Queue(`insert into service_metrics (service_env_id, org_id, instance, res, ts, cpu_avg, cpu_max, mem_avg, mem_max, mem_limit, net_rx, net_tx, restarts)
			values ($1, $2, $3, 0, $4, $5, $5, $6, $6, $7, $8, $9, $10) on conflict do nothing`,
			m.ServiceEnvID, m.OrgID, m.Instance, m.TS.UTC(), cpu, clampInt64(m.Mem), clampInt64(m.MemLimit), clampInt64(m.NetRx), clampInt64(m.NetTx), int32(min(m.Restarts, math.MaxInt32))) //nolint:gosec // bounded above
	}
	br := s.Pool.SendBatch(ctx, b)
	defer func() { _ = br.Close() }()
	for range samples {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

// RequestPoint is what the router served for one service over one flush window.
type RequestPoint struct {
	ServiceEnvID, OrgID uuid.UUID
	TS                  time.Time
	Status              [4]int64 // 2xx, 3xx, 4xx, 5xx (1xx and anything else count with 2xx and 5xx by the router)
	Latency             [LatencyBuckets]int64
	BytesIn, BytesOut   int64
}

// AppendRequests stores points. Two routers flushing the same service in the same second add up.
func (s *Store) AppendRequests(ctx context.Context, points []RequestPoint) error {
	if len(points) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, p := range points {
		lat := make([]int64, LatencyBuckets)
		for i, v := range p.Latency {
			lat[i] = max(v, 0)
		}
		b.Queue(`insert into request_metrics (service_env_id, org_id, res, ts, c2xx, c3xx, c4xx, c5xx, lat, bytes_in, bytes_out)
			values ($1, $2, 0, $3, $4, $5, $6, $7, $8, $9, $10)
			on conflict (service_env_id, res, ts) do update set c2xx = request_metrics.c2xx + excluded.c2xx, c3xx = request_metrics.c3xx + excluded.c3xx,
				c4xx = request_metrics.c4xx + excluded.c4xx, c5xx = request_metrics.c5xx + excluded.c5xx,
				lat = bigint_array_add(request_metrics.lat, excluded.lat), bytes_in = request_metrics.bytes_in + excluded.bytes_in,
				bytes_out = request_metrics.bytes_out + excluded.bytes_out`,
			p.ServiceEnvID, p.OrgID, p.TS.UTC().Truncate(time.Second), max(p.Status[0], 0), max(p.Status[1], 0), max(p.Status[2], 0), max(p.Status[3], 0), lat, max(p.BytesIn, 0), max(p.BytesOut, 0))
	}
	br := s.Pool.SendBatch(ctx, b)
	defer func() { _ = br.Close() }()
	for range points {
		if _, err := br.Exec(); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------- reading

// Series describes one named series.
type Series struct {
	Name string
	Unit string
	Help string
}

// Catalog lists every series a query can ask for, in the order they are answered.
var Catalog = []Series{
	{"cpu", "percent", "CPU used, in percent of one core (200 is two busy cores); summed over instances"},
	{"memory", "bytes", "Memory in use, without reclaimable cache; summed over instances"},
	{"memory_limit", "bytes", "The memory limit of the containers"},
	{"network_rx", "bytes_per_second", "Network received"},
	{"network_tx", "bytes_per_second", "Network sent"},
	{"restarts", "count", "Container restarts in each step"},
	{"requests", "per_second", "Requests served by the router"},
	{"status_2xx", "per_second", "Requests answered 1xx or 2xx"},
	{"status_3xx", "per_second", "Requests answered 3xx"},
	{"status_4xx", "per_second", "Requests answered 4xx"},
	{"status_5xx", "per_second", "Requests answered 5xx"},
	{"latency_p50", "seconds", "Median time to answer"},
	{"latency_p95", "seconds", "95th percentile time to answer"},
	{"latency_p99", "seconds", "99th percentile time to answer"},
	{"wake_p50", "seconds", "Median time a sleeping service took to wake"},
	{"wake_p95", "seconds", "95th percentile time a sleeping service took to wake"},
	{"wakes", "count", "Times the service was woken in each step"},
}

// Names lists the series names.
func Names() []string {
	out := make([]string, len(Catalog))
	for i, s := range Catalog {
		out[i] = s.Name
	}
	return out
}

func lookup(name string) (Series, bool) {
	for _, s := range Catalog {
		if s.Name == name {
			return s, true
		}
	}
	return Series{}, false
}

// Point is a value at a time; V is nil where nothing was measured.
type Point struct {
	TS time.Time
	V  *float64
}

// Result is a named series with its points, oldest first.
type Result struct {
	Series
	Points []Point
}

// Range selects what to read. OrgID is required: a query never crosses organizations.
type Range struct {
	OrgID, ServiceEnvID uuid.UUID
	From, To            time.Time
	Step                time.Duration
	Instance            *int32
}

// ErrBadRange is returned for a query that cannot be answered as asked.
var ErrBadRange = errors.New("metricstore: bad range")

// Plan is how a Range will be read.
type Plan struct {
	Res  int
	Step time.Duration
	From time.Time
	To   time.Time
}

// Resolve decides the resolution and the step for a range: the finest data that still exists for
// its start, a step that is a whole number of its points and gives at most MaxPoints.
func (s *Store) Resolve(r Range) (Plan, error) {
	if r.OrgID == uuid.Nil || r.ServiceEnvID == uuid.Nil {
		return Plan{}, fmt.Errorf("%w: an organization and a service environment are required", ErrBadRange)
	}
	if !r.To.After(r.From) {
		return Plan{}, fmt.Errorf("%w: the range ends before it starts", ErrBadRange)
	}
	age := s.now().Sub(r.From)
	res, unit := ResRaw, RawStep
	switch {
	case age > KeepMinute:
		res, unit = ResHour, time.Hour
	case age > KeepRaw:
		res, unit = ResMinute, time.Minute
	}
	step := max(r.Step, unit)
	// The first and last steps are partial once aligned, so leave room for two more points.
	if span := r.To.Sub(r.From); span/step > MaxPoints-2 {
		step = span / (MaxPoints - 2)
	}
	step = ((step + unit - 1) / unit) * unit
	from := r.From.UTC().Truncate(step)
	// The step that is still going on is included: what has been measured of it so far is its value.
	to := r.To.UTC().Truncate(step)
	if to.Before(r.To.UTC()) {
		to = to.Add(step)
	}
	if !to.After(from) {
		to = from.Add(step)
	}
	return Plan{Res: res, Step: step, From: from, To: to}, nil
}

func (p Plan) buckets() []time.Time {
	var out []time.Time
	for t := p.From; t.Before(p.To); t = t.Add(p.Step) {
		out = append(out, t)
	}
	return out
}

func (p Plan) index(ts time.Time) int {
	if ts.Before(p.From) || !ts.Before(p.To) {
		return -1
	}
	return int(ts.Sub(p.From) / p.Step)
}

// Query reads the named series (all of them when names is empty).
func (s *Store) Query(ctx context.Context, r Range, names []string) ([]Result, Plan, error) {
	plan, err := s.Resolve(r)
	if err != nil {
		return nil, plan, err
	}
	want := map[string]bool{}
	for _, n := range names {
		if _, ok := lookup(n); !ok {
			return nil, plan, fmt.Errorf("%w: no series called %q", ErrBadRange, n)
		}
		want[n] = true
	}
	if len(want) == 0 {
		for _, n := range Names() {
			want[n] = true
		}
	}
	var out []Result
	resources, requests, wakes := map[string][]*float64{}, map[string][]*float64{}, map[string][]*float64{}
	needResources, needRequests, needWakes := false, false, false
	for n := range want {
		if n == "requests" || strings.HasPrefix(n, "status_") || strings.HasPrefix(n, "latency_") {
			needRequests = true
		} else if isWakeSeries(n) {
			needWakes = true
		} else {
			needResources = true
		}
	}
	if needResources {
		if resources, err = s.resourceSeries(ctx, r, plan); err != nil {
			return nil, plan, err
		}
	}
	if needRequests {
		if requests, err = s.requestSeries(ctx, r, plan); err != nil {
			return nil, plan, err
		}
	}
	if needWakes {
		if wakes, err = s.wakeSeries(ctx, r, plan); err != nil {
			return nil, plan, err
		}
	}
	buckets := plan.buckets()
	for _, info := range Catalog {
		if !want[info.Name] {
			continue
		}
		vals := resources[info.Name]
		if vals == nil {
			vals = requests[info.Name]
		}
		if vals == nil {
			vals = wakes[info.Name]
		}
		res := Result{Series: info, Points: make([]Point, len(buckets))}
		for i, t := range buckets {
			res.Points[i].TS = t
			if vals != nil {
				res.Points[i].V = vals[i]
			}
		}
		out = append(out, res)
	}
	return out, plan, nil
}

func f(v float64) *float64 { return &v }

func isWakeSeries(n string) bool { return n == "wakes" || strings.HasPrefix(n, "wake_") }

// wakeSeries reads the wakes of a range: how many in each step, and their median and 95th percentile in seconds.
// A step without a wake has no time (and zero wakes). A service environment that is not the organization's has
// nothing at all, not even zeros.
func (s *Store) wakeSeries(ctx context.Context, r Range, p Plan) (map[string][]*float64, error) {
	n := len(p.buckets())
	out := map[string][]*float64{"wakes": make([]*float64, n), "wake_p50": make([]*float64, n), "wake_p95": make([]*float64, n)}
	var owned bool
	if err := s.Pool.QueryRow(ctx, `select exists (select 1 from service_envs where id = $1 and org_id = $2)`, r.ServiceEnvID, r.OrgID).Scan(&owned); err != nil {
		return nil, err
	}
	if !owned {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `select woke_at, ms from service_wakes where service_env_id = $1 and org_id = $2 and woke_at >= $3 and woke_at < $4`,
		r.ServiceEnvID, r.OrgID, p.From, p.To)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	per := make([][]float64, n)
	for rows.Next() {
		var ts time.Time
		var ms int32
		if err := rows.Scan(&ts, &ms); err != nil {
			return nil, err
		}
		if i := p.index(ts); i >= 0 && i < n {
			per[i] = append(per[i], float64(ms)/1000)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, xs := range per {
		out["wakes"][i] = f(float64(len(xs)))
		if len(xs) == 0 {
			continue
		}
		slices.Sort(xs)
		at := func(q float64) *float64 { return f(xs[min(len(xs)-1, int(math.Ceil(q*float64(len(xs))))-1)]) }
		out["wake_p50"][i], out["wake_p95"][i] = at(0.5), at(0.95)
	}
	return out, nil
}

type bucketAcc struct {
	cpu, mem, memLimit float64
	n                  int
	rx, tx, restarts   float64
	secs               float64
}

func (s *Store) resourceSeries(ctx context.Context, r Range, p Plan) (map[string][]*float64, error) {
	// One point before the range, so the first step has something to take a difference from.
	args := []any{r.ServiceEnvID, r.OrgID, p.Res, p.From.Add(-p.Step), p.To}
	q := `select instance, ts, cpu_avg, mem_avg, mem_limit, net_rx, net_tx, restarts from service_metrics
		where service_env_id = $1 and org_id = $2 and res = $3 and ts >= $4 and ts < $5`
	if r.Instance != nil {
		q += ` and instance = $6`
		args = append(args, *r.Instance)
	}
	rows, err := s.Pool.Query(ctx, q+` order by instance, ts`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	n := len(p.buckets())
	perInstance := map[int32][]bucketAcc{}
	var (
		cur                   int32 = -1
		have                  bool
		prevTS                time.Time
		prevRx, prevTx, prevR float64
	)
	for rows.Next() {
		var inst int32
		var ts time.Time
		var cpu float64
		var mem, lim, rx, tx int64
		var rs int32
		if err := rows.Scan(&inst, &ts, &cpu, &mem, &lim, &rx, &tx, &rs); err != nil {
			return nil, err
		}
		if inst != cur || !have {
			cur, have = inst, true
			prevTS = time.Time{}
		}
		accs := perInstance[inst]
		if accs == nil {
			accs = make([]bucketAcc, n)
			perInstance[inst] = accs
		}
		if i := p.index(ts); i >= 0 {
			a := &accs[i]
			a.cpu += cpu
			a.mem += float64(mem)
			a.memLimit = float64(lim)
			a.n++
			if !prevTS.IsZero() {
				// A counter that went down is a container that started over: what it counts now is all new.
				a.rx += delta(float64(rx), prevRx)
				a.tx += delta(float64(tx), prevTx)
				a.restarts += math.Max(0, float64(rs)-prevR)
				a.secs += ts.Sub(prevTS).Seconds()
			}
		}
		prevTS, prevRx, prevTx, prevR = ts, float64(rx), float64(tx), float64(rs)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[string][]*float64{}
	for _, name := range []string{"cpu", "memory", "memory_limit", "network_rx", "network_tx", "restarts"} {
		out[name] = make([]*float64, n)
	}
	insts := make([]int32, 0, len(perInstance))
	for k := range perInstance {
		insts = append(insts, k)
	}
	sort.Slice(insts, func(i, j int) bool { return insts[i] < insts[j] })
	for i := range n {
		var cpu, mem, lim, rx, tx, rs float64
		seen := false
		for _, inst := range insts {
			a := perInstance[inst][i]
			if a.n == 0 {
				continue
			}
			seen = true
			cpu += a.cpu / float64(a.n)
			mem += a.mem / float64(a.n)
			lim += a.memLimit
			if a.secs > 0 {
				rx += a.rx / a.secs
				tx += a.tx / a.secs
			}
			rs += a.restarts
		}
		if !seen {
			continue
		}
		out["cpu"][i], out["memory"][i], out["memory_limit"][i] = f(cpu), f(mem), f(lim)
		out["network_rx"][i], out["network_tx"][i], out["restarts"][i] = f(rx), f(tx), f(rs)
	}
	return out, nil
}

// delta is how much a counter grew, counting a drop as a fresh start.
func delta(now, prev float64) float64 {
	if now < prev {
		return now
	}
	return now - prev
}

func (s *Store) requestSeries(ctx context.Context, r Range, p Plan) (map[string][]*float64, error) {
	rows, err := s.Pool.Query(ctx, `select ts, c2xx, c3xx, c4xx, c5xx, lat from request_metrics
		where service_env_id = $1 and org_id = $2 and res = $3 and ts >= $4 and ts < $5 order by ts`,
		r.ServiceEnvID, r.OrgID, p.Res, p.From, p.To)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	n := len(p.buckets())
	type acc struct {
		status [4]float64
		lat    [LatencyBuckets]float64
		any    bool
	}
	accs := make([]acc, n)
	for rows.Next() {
		var ts time.Time
		var c [4]int64
		var lat []int64
		if err := rows.Scan(&ts, &c[0], &c[1], &c[2], &c[3], &lat); err != nil {
			return nil, err
		}
		i := p.index(ts)
		if i < 0 {
			continue
		}
		a := &accs[i]
		a.any = true
		for k := range c {
			a.status[k] += float64(c[k])
		}
		for k := 0; k < len(lat) && k < LatencyBuckets; k++ {
			a.lat[k] += float64(lat[k])
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	secs := p.Step.Seconds()
	out := map[string][]*float64{}
	for _, name := range []string{"requests", "status_2xx", "status_3xx", "status_4xx", "status_5xx", "latency_p50", "latency_p95", "latency_p99"} {
		out[name] = make([]*float64, n)
	}
	for i, a := range accs {
		if !a.any {
			continue
		}
		total := a.status[0] + a.status[1] + a.status[2] + a.status[3]
		out["requests"][i] = f(total / secs)
		for k, name := range []string{"status_2xx", "status_3xx", "status_4xx", "status_5xx"} {
			out[name][i] = f(a.status[k] / secs)
		}
		if total > 0 {
			for name, q := range map[string]float64{"latency_p50": 0.5, "latency_p95": 0.95, "latency_p99": 0.99} {
				out[name][i] = f(Percentile(a.lat[:], q))
			}
		}
	}
	return out, nil
}

// Percentile reads the q-th quantile (0 to 1) from latency bucket counts, interpolating inside the
// bucket it falls in. A quantile in the last bucket, which has no upper bound, is reported as the last bound.
func Percentile(counts []float64, q float64) float64 {
	var total float64
	for _, c := range counts {
		total += c
	}
	if total <= 0 {
		return 0
	}
	rank := q * total
	var seen float64
	for i, c := range counts {
		if c <= 0 {
			continue
		}
		if seen+c >= rank {
			if i >= len(LatencyBounds) {
				return LatencyBounds[len(LatencyBounds)-1]
			}
			lo := 0.0
			if i > 0 {
				lo = LatencyBounds[i-1]
			}
			return lo + (LatencyBounds[i]-lo)*((rank-seen)/c)
		}
		seen += c
	}
	return LatencyBounds[len(LatencyBounds)-1]
}

// Bucket is the latency bucket a duration falls in.
func Bucket(d time.Duration) int {
	sec := d.Seconds()
	for i, b := range LatencyBounds {
		if sec <= b {
			return i
		}
	}
	return len(LatencyBounds)
}
