package cli

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

// MetricSeries is one series of a metrics answer. A point is [unix seconds, value], with a null value
// where nothing was measured.
type MetricSeries struct {
	Name   string       `json:"name"`
	Unit   string       `json:"unit"`
	Points [][]*float64 `json:"points"`
}

// Metrics is what the server answers a metrics query with.
type Metrics struct {
	From              int64          `json:"from"`
	To                int64          `json:"to"`
	StepSeconds       int            `json:"step_seconds"`
	ResolutionSeconds int            `json:"resolution_seconds"`
	Series            []MetricSeries `json:"series"`
}

// defaultMetricSeries is what `transform metrics` shows when asked for nothing in particular.
var defaultMetricSeries = []string{"cpu", "memory", "network_rx", "network_tx", "requests", "status_5xx", "latency_p95", "restarts"}

// metricsCmd shows how a service is doing: a row per series with where it is now, its average and its
// peak over the window, and a small chart of the whole window.
func (e *Env) metricsCmd(args []string) int {
	const usage = "usage: transform metrics <service> [--env NAME] [--since 1h] [--until 10m] [--series cpu,memory,...] [--instance N] [--step 30s] [--width N] [--watch [--every 10s]] [--json]"
	fs := newFlagSet("transform metrics", e.Stderr)
	var c common
	c.register(fs)
	env := fs.String("env", "", "the environment")
	since := fs.String("since", "1h", "how far back to look: a span like 30m or 6h, an RFC 3339 time, or a unix time")
	until := fs.String("until", "", "where to stop; default now")
	series := fs.String("series", "", "which series, comma separated (default: "+strings.Join(defaultMetricSeries, ",")+"; 'all' for every one)")
	instance := fs.Int("instance", -1, "only this instance, from 0 (default all, added up)")
	step := fs.Duration("step", 0, "the time one point stands for (default a fiftieth of the window)")
	width := fs.Int("width", 40, "how many characters wide the charts are")
	watch := fs.Bool("watch", false, "keep refreshing until stopped (Ctrl-C)")
	every := fs.Duration("every", 10*time.Second, "how often --watch refreshes")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	bad := func(why string) int {
		_, _ = fmt.Fprintf(e.Stderr, "transform: %s\n%s\n", why, usage)
		return ExitUsage
	}
	if len(pos) != 1 {
		return bad("a service is required")
	}
	if *width < 8 || *width > 200 {
		return bad("--width is from 8 to 200")
	}
	if *step < 0 || *every < time.Second {
		return bad("--step cannot be negative and --every is at least 1s")
	}
	names := defaultMetricSeries
	switch {
	case *series == "all":
		names = nil
	case *series != "":
		names = nil
		for _, n := range strings.Split(*series, ",") {
			if n = strings.TrimSpace(n); n != "" {
				names = append(names, n)
			}
		}
		if len(names) == 0 {
			return bad("--series names nothing")
		}
	}
	now := e.now()
	if _, err := resolveDuration(*since, now); err != nil {
		return bad("--since: " + err.Error())
	}
	if *until != "" {
		if _, err := resolveDuration(*until, now); err != nil {
			return bad("--until: " + err.Error())
		}
	}
	// A span ("1h") slides with the clock when watching; a fixed time does not.
	window := func(now time.Time) (from, to time.Time) {
		to = now
		if *until != "" {
			to, _ = resolveDuration(*until, now)
		}
		from, _ = resolveDuration(*since, now)
		return from, to
	}
	if from, to := window(now); !to.After(from) {
		return bad("--until is not after --since")
	}

	ctx, stop := e.interrupt()
	defer stop()
	s, err := e.open(ctx, &c, true)
	if err != nil {
		return e.fail(err)
	}
	all, err := s.serviceEnvs(ctx)
	if err != nil {
		return e.fail(err)
	}
	se, err := pick(all, pos[0], *env)
	if err != nil {
		return e.fail(err)
	}
	fetch := func(now time.Time) (*Metrics, error) {
		from, to := window(now)
		q := url.Values{"from": {strconv.FormatInt(from.Unix(), 10)}, "to": {strconv.FormatInt(to.Unix(), 10)}}
		if *step > 0 {
			q.Set("step", strconv.Itoa(max(1, int(step.Seconds()))))
		} else {
			q.Set("step", strconv.Itoa(max(1, int(to.Sub(from).Seconds()/50))))
		}
		if len(names) > 0 {
			q.Set("series", strings.Join(names, ","))
		}
		if *instance >= 0 {
			q.Set("instance", strconv.Itoa(*instance))
		}
		var m Metrics
		err := s.api.Do(ctx, "GET", apiclient.Path("/api/v1/orgs/%s/service-envs/%s/metrics", s.org, se.ID)+"?"+q.Encode(), nil, &m)
		return &m, err
	}
	show := func(first bool) (int, bool) {
		m, err := fetch(e.now())
		if err != nil {
			if ctx.Err() != nil {
				return ExitOK, false
			}
			return e.fail(err), false
		}
		if c.json {
			b, _ := json.Marshal(m)
			_, _ = fmt.Fprintf(e.Stdout, "%s\n", b)
			return ExitOK, true
		}
		if !first {
			_, _ = fmt.Fprintln(e.Stdout)
		}
		e.printMetrics(se, m, *width)
		return ExitOK, true
	}
	if code, ok := show(true); !*watch || !ok {
		return code
	}
	tick := time.NewTicker(*every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ExitOK
		case <-tick.C:
		}
		if code, ok := show(false); !ok {
			return code
		}
	}
}

func (e *Env) printMetrics(se ServiceEnv, m *Metrics, width int) {
	from, to := time.Unix(m.From, 0), time.Unix(m.To, 0)
	how := "as measured"
	switch m.ResolutionSeconds {
	case 60:
		how = "averages of a minute"
	case 3600:
		how = "averages of an hour"
	}
	_, _ = fmt.Fprintf(e.Stdout, "%s (%s)  %s to %s, one point per %s, %s\n", clean(se.ServiceName), clean(se.EnvironmentName),
		stamp(e.now(), from), stamp(e.now(), to), (time.Duration(m.StepSeconds) * time.Second).String(), how)
	rows := make([][]string, 0, len(m.Series))
	for _, s := range m.Series {
		vals := seriesValues(s)
		if len(vals) == 0 {
			rows = append(rows, []string{clean(s.Name), "-", "-", "-", strings.Repeat(" ", min(width, 8)) + "no data"})
			continue
		}
		var sum, peak float64
		for _, v := range vals {
			sum += v
			peak = math.Max(peak, v)
		}
		last := "-"
		if p := s.Points[len(s.Points)-1]; len(p) == 2 && p[1] != nil {
			last = formatMetric(s.Unit, *p[1])
		}
		rows = append(rows, []string{clean(s.Name), last, formatMetric(s.Unit, sum/float64(len(vals))), formatMetric(s.Unit, peak), sparkline(s, width)})
	}
	table(e.Stdout, []string{"SERIES", "NOW", "AVG", "MAX", "OVER THE WINDOW"}, rows)
}

// seriesValues are the values that were measured.
func seriesValues(s MetricSeries) []float64 {
	var out []float64
	for _, p := range s.Points {
		if len(p) == 2 && p[1] != nil && !math.IsNaN(*p[1]) && !math.IsInf(*p[1], 0) {
			out = append(out, *p[1])
		}
	}
	return out
}

var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

// sparkline draws a series in `width` characters, each the mean of the points it stands for. Where nothing was
// measured it leaves a gap; a series that never changes is drawn level, at the bottom if it is zero.
func sparkline(s MetricSeries, width int) string {
	n := len(s.Points)
	if n == 0 || width <= 0 {
		return ""
	}
	cells := make([]*float64, 0, width)
	for i := range min(width, n) {
		lo, hi := i*n/min(width, n), (i+1)*n/min(width, n)
		var sum float64
		count := 0
		for _, p := range s.Points[lo:hi] {
			if len(p) == 2 && p[1] != nil && !math.IsNaN(*p[1]) && !math.IsInf(*p[1], 0) {
				sum += *p[1]
				count++
			}
		}
		if count == 0 {
			cells = append(cells, nil)
			continue
		}
		v := sum / float64(count)
		cells = append(cells, &v)
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, v := range cells {
		if v != nil {
			lo, hi = math.Min(lo, *v), math.Max(hi, *v)
		}
	}
	var b strings.Builder
	for _, v := range cells {
		switch {
		case v == nil:
			b.WriteRune(' ')
		case hi == lo && *v == 0:
			b.WriteRune(sparkBlocks[0])
		case hi == lo:
			b.WriteRune(sparkBlocks[len(sparkBlocks)/2-1])
		default:
			b.WriteRune(sparkBlocks[int(math.Round((*v-lo)/(hi-lo)*float64(len(sparkBlocks)-1)))])
		}
	}
	return b.String()
}

// formatMetric writes a value with its unit the way a person reads it.
func formatMetric(unit string, v float64) string {
	switch unit {
	case "percent":
		return fmt.Sprintf("%.1f%%", v)
	case "bytes":
		return formatBytes(v)
	case "bytes_per_second":
		return formatBytes(v) + "/s"
	case "per_second":
		switch {
		case v >= 100:
			return fmt.Sprintf("%.0f/s", v)
		case v >= 1:
			return fmt.Sprintf("%.1f/s", v)
		}
		return fmt.Sprintf("%.2f/s", v)
	case "seconds":
		switch {
		case v >= 1:
			return fmt.Sprintf("%.2fs", v)
		case v >= 0.001:
			return fmt.Sprintf("%.0fms", v*1000)
		}
		return fmt.Sprintf("%.0fus", v*1e6)
	case "count":
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

func formatBytes(v float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", v)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
