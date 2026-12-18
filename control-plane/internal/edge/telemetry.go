package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/metricstore"
)

// maxPending bounds what is kept for a control plane that cannot be reached: past this many services, a
// failed report is dropped instead of kept for the next one.
const maxPending = 5000

// Telemetry counts what the router serves for each service and reports it to the control plane every
// flush interval. Counting is a lock and a few additions per request; reporting never delays a request.
type Telemetry struct {
	URL   string // the control plane's address
	Token string
	Log   *slog.Logger
	Every time.Duration
	// Client posts the reports; nil means one with a short timeout.
	Client *http.Client

	mu  sync.Mutex
	cur map[uuid.UUID]*metricstore.IngestItem

	sent, failed int64

	// live is how many routers the control plane last said were alive (this one included).
	live atomic.Int64
}

// Live is how many routers share the platform's traffic, as the control plane last reported it; 1 until it has.
func (t *Telemetry) Live() int { return int(max(t.live.Load(), 1)) }

// Record counts one request. status is the HTTP status, in and out the bytes of the request and response bodies.
func (t *Telemetry) Record(serviceEnv uuid.UUID, status int, in, out int64, d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil {
		t.cur = map[uuid.UUID]*metricstore.IngestItem{}
	}
	it := t.cur[serviceEnv]
	if it == nil {
		if len(t.cur) >= maxPending {
			return
		}
		it = &metricstore.IngestItem{ServiceEnvID: serviceEnv}
		t.cur[serviceEnv] = it
	}
	switch {
	case status >= 500:
		it.Status[3]++
	case status >= 400:
		it.Status[2]++
	case status >= 300:
		it.Status[1]++
	default:
		it.Status[0]++
	}
	it.Latency[metricstore.Bucket(d)]++
	if in > 0 {
		it.BytesIn += in
	}
	it.BytesOut += max(out, 0)
}

func (t *Telemetry) take() map[uuid.UUID]*metricstore.IngestItem {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.cur
	t.cur = nil
	return out
}

// putBack returns what could not be reported, to be reported with the next.
func (t *Telemetry) putBack(items map[uuid.UUID]*metricstore.IngestItem) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil {
		t.cur = map[uuid.UUID]*metricstore.IngestItem{}
	}
	for id, it := range items {
		have := t.cur[id]
		if have == nil {
			if len(t.cur) >= maxPending {
				continue
			}
			t.cur[id] = it
			continue
		}
		for i := range have.Status {
			have.Status[i] += it.Status[i]
		}
		for i := range have.Latency {
			have.Latency[i] += it.Latency[i]
		}
		have.BytesIn += it.BytesIn
		have.BytesOut += it.BytesOut
	}
}

// Flush reports what has been counted. On failure the counts are kept for the next report.
func (t *Telemetry) Flush(ctx context.Context) error {
	items := t.take()
	// An idle router still reports: that is how the control plane knows it is alive, and how it learns how many others are.
	batch := metricstore.IngestBatch{Items: make([]metricstore.IngestItem, 0, len(items))}
	for _, it := range items {
		batch.Items = append(batch.Items, *it)
	}
	body, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	if err := t.post(ctx, body); err != nil {
		t.putBack(items)
		t.mu.Lock()
		t.failed++
		t.mu.Unlock()
		return err
	}
	t.mu.Lock()
	t.sent++
	t.mu.Unlock()
	return nil
}

func (t *Telemetry) post(ctx context.Context, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL+"/internal/edge/metrics", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.Token)
	c := t.Client
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the control plane answered %d", resp.StatusCode)
	}
	var reply struct {
		Live int64 `json:"edges_live"`
	}
	if json.Unmarshal(answer, &reply) == nil && reply.Live > 0 {
		t.live.Store(reply.Live)
	}
	return nil
}

// Run reports every interval until ctx ends, and once more on the way out.
func (t *Telemetry) Run(ctx context.Context) {
	every := t.Every
	if every <= 0 {
		every = 10 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	lastWarn := time.Time{}
	for {
		select {
		case <-ctx.Done():
			bg, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = t.Flush(bg)
			cancel()
			return
		case <-tick.C:
		}
		if err := t.Flush(ctx); err != nil && ctx.Err() == nil && time.Since(lastWarn) > time.Minute {
			lastWarn = time.Now()
			t.Log.WarnContext(ctx, "request counts could not be reported; they are kept for the next try", "err", err)
		}
	}
}
