package metricstore_test

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/internal/metricstore"
)

func TestEverySeriesIsInTheAPIAndTheOtherWayRound(t *testing.T) {
	spec, err := apigen.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	var api []string
	for _, v := range spec.Components.Schemas["MetricSeriesName"].Value.Enum {
		api = append(api, v.(string))
	}
	code := metricstore.Names()
	slices.Sort(api)
	slices.Sort(code)
	if !slices.Equal(api, code) {
		t.Fatalf("api/openapi.yaml MetricSeriesName and internal/metricstore disagree:\n api:  %v\n code: %v", api, code)
	}
	for _, s := range metricstore.Catalog {
		if s.Unit == "" || s.Help == "" {
			t.Errorf("%s has no unit or help", s.Name)
		}
	}
}

func TestADurationFallsInTheBucketWhoseBoundItDoesNotExceed(t *testing.T) {
	b := metricstore.LatencyBounds
	if len(b) != metricstore.LatencyBuckets-1 || !slices.IsSorted(b) {
		t.Fatalf("%v", b)
	}
	for _, c := range []struct {
		d    time.Duration
		want int
	}{
		{0, 0}, {5 * time.Millisecond, 0}, {6 * time.Millisecond, 1}, {time.Second, 6}, {time.Duration(b[9] * float64(time.Second)), 9},
		{time.Duration(b[9]*float64(time.Second)) + time.Millisecond, 10}, {time.Hour, 10},
	} {
		if got := metricstore.Bucket(c.d); got != c.want {
			t.Errorf("%v is in bucket %d, want %d", c.d, got, c.want)
		}
	}
}

func TestPercentilesAreReadFromBucketCounts(t *testing.T) {
	counts := make([]float64, metricstore.LatencyBuckets)
	if got := metricstore.Percentile(counts, 0.5); got != 0 {
		t.Errorf("no requests: %v", got)
	}
	// Everything in the second bucket (5ms to 12.5ms): the median is halfway through it.
	counts[1] = 100
	b := metricstore.LatencyBounds
	if got, want := metricstore.Percentile(counts, 0.5), b[0]+(b[1]-b[0])/2; math.Abs(got-want) > 1e-9 {
		t.Errorf("median %v, want %v", got, want)
	}
	// 90 fast and 10 slow: p50 is in the fast bucket, p99 in the slow one.
	counts = make([]float64, metricstore.LatencyBuckets)
	counts[0], counts[5] = 90, 10
	if got := metricstore.Percentile(counts, 0.5); got > b[0] {
		t.Errorf("p50 %v is above the fast bucket", got)
	}
	if got := metricstore.Percentile(counts, 0.99); got <= b[4] || got > b[5] {
		t.Errorf("p99 %v is not in the slow bucket (%v, %v]", got, b[4], b[5])
	}
	// Slower than every bound: reported as the last bound, not made up.
	counts = make([]float64, metricstore.LatencyBuckets)
	counts[10] = 5
	if got := metricstore.Percentile(counts, 0.95); got != b[9] {
		t.Errorf("%v", got)
	}
}

func TestTheStepAndTheResolutionFollowTheRangeAndWhatDataExists(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 30, 0, time.UTC)
	s := &metricstore.Store{Now: func() time.Time { return now }}
	r := func(ago, span, step time.Duration) metricstore.Range {
		return metricstore.Range{OrgID: uuid.New(), ServiceEnvID: uuid.New(), From: now.Add(-ago), To: now.Add(-ago + span), Step: step}
	}
	for _, c := range []struct {
		name      string
		in        metricstore.Range
		res       int
		step      time.Duration
		pointsMax int
	}{
		{"the last hour is read raw, at least every 5s", r(time.Hour, time.Hour, time.Second), metricstore.ResRaw, 5 * time.Second, 720},
		{"a step is rounded up to what the data has", r(time.Hour, time.Hour, 7*time.Second), metricstore.ResRaw, 10 * time.Second, 360},
		{"two days back there are only minutes", r(48*time.Hour, 2*time.Hour, 10*time.Second), metricstore.ResMinute, time.Minute, 120},
		{"a month back there are only hours", r(30*24*time.Hour, 24*time.Hour, time.Minute), metricstore.ResHour, time.Hour, 24},
		{"a long range is cut to at most 1000 points", r(24*time.Hour, 24*time.Hour, 0), metricstore.ResRaw, 90 * time.Second, 1000},
	} {
		p, err := s.Resolve(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if p.Res != c.res || p.Step != c.step {
			t.Errorf("%s: resolution %d step %v, want %d %v", c.name, p.Res, p.Step, c.res, c.step)
		}
		if n := int(p.To.Sub(p.From) / p.Step); n > c.pointsMax+1 || n < 1 {
			t.Errorf("%s: %d points", c.name, n)
		}
		if p.From.UnixNano()%int64(p.Step) != 0 {
			t.Errorf("%s: the first point %v is not on a step", c.name, p.From)
		}
	}
}

func TestARangeThatCannotBeAnsweredIsRefused(t *testing.T) {
	s := &metricstore.Store{}
	now := time.Now()
	for name, r := range map[string]metricstore.Range{
		"no organization": {ServiceEnvID: uuid.New(), From: now.Add(-time.Hour), To: now},
		"no service":      {OrgID: uuid.New(), From: now.Add(-time.Hour), To: now},
		"backwards":       {OrgID: uuid.New(), ServiceEnvID: uuid.New(), From: now, To: now.Add(-time.Hour)},
		"empty":           {OrgID: uuid.New(), ServiceEnvID: uuid.New(), From: now, To: now},
	} {
		if _, err := s.Resolve(r); !errors.Is(err, metricstore.ErrBadRange) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := s.Query(t.Context(), metricstore.Range{OrgID: uuid.New(), ServiceEnvID: uuid.New(), From: now.Add(-time.Hour), To: now}, []string{"cpu", "nonsense"}); !errors.Is(err, metricstore.ErrBadRange) {
		t.Errorf("an unknown series: %v", err)
	}
}

func TestTheStepThatIsStillGoingOnIsInTheRange(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 37, 0, time.UTC)
	s := &metricstore.Store{Now: func() time.Time { return now }}
	p, err := s.Resolve(metricstore.Range{OrgID: uuid.New(), ServiceEnvID: uuid.New(), From: now.Add(-10 * time.Minute), To: now, Step: 15 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	// 12:00:37 is in the step that starts at 12:00:30: it is the last one, not left out for being unfinished.
	if want := time.Date(2026, 6, 1, 12, 0, 45, 0, time.UTC); !p.To.Equal(want) {
		t.Fatalf("the range ends at %v, want %v", p.To, want)
	}
	if last := p.To.Add(-p.Step); last.After(now) || !now.Before(p.To) {
		t.Fatalf("the last step %v does not hold now", last)
	}
}
