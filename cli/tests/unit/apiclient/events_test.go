package apiclient_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"transform-deploy/cli/internal/apiclient"
)

func client(srv *httptest.Server) *apiclient.Client {
	return &apiclient.Client{Server: srv.URL, HTTP: srv.Client()}
}

func sse(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	_, _ = fmt.Fprint(w, body)
	w.(http.Flusher).Flush()
}

func collect(t *testing.T, c *apiclient.Client, opt apiclient.EventsOptions, stopAfter int) ([]apiclient.Event, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []apiclient.Event
	err := c.Events(ctx, "/events", opt, func(e apiclient.Event) error {
		got = append(got, e)
		if len(got) >= stopAfter {
			cancel()
		}
		return nil
	})
	return got, err
}

func TestEventsParsesFieldsCommentsAndMultilineData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("Accept: %q", r.Header.Get("Accept"))
		}
		sse(w, "retry: 3000\n: open after 4\n\nid: 5\nevent: event\ndata: {\"a\":1}\n\n: keep-alive\n\ndata: one\ndata: two\n\nid: 6\n\n")
		<-r.Context().Done()
	}))
	defer srv.Close()
	got, err := collect(t, client(srv), apiclient.EventsOptions{Retry: time.Millisecond}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != (apiclient.Event{ID: "5", Name: "event", Data: `{"a":1}`}) || got[1] != (apiclient.Event{Name: "message", Data: "one\ntwo"}) {
		t.Fatalf("%+v", got)
	}
}

func TestEventsReconnectsWithTheLastEventIDAndSkipsNothing(t *testing.T) {
	var mu sync.Mutex
	var headers []string
	var conns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers = append(headers, r.Header.Get("Last-Event-ID"))
		mu.Unlock()
		switch conns.Add(1) {
		case 1:
			sse(w, ": open after 9\n\nid: 10\ndata: a\n\nid: 11\ndata: b\n\n") // then the connection drops
		case 2:
			sse(w, "id: 12\ndata: c\n\nevent: end\ndata: {\"after\":12}\n\n") // a stream the server ended on purpose
		default:
			sse(w, "id: 13\ndata: d\n\n")
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	var retried atomic.Int32
	got, err := collect(t, client(srv), apiclient.EventsOptions{Retry: time.Millisecond, OnRetry: func(error) { retried.Add(1) }}, 4)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range got {
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, ",") != "10,11,12,13" {
		t.Fatalf("events: %v", ids)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(headers, "|") != "|11|12" {
		t.Fatalf("Last-Event-ID sent: %q", headers)
	}
}

func TestEventsResumesFromTheAnnouncedStartWhenNothingArrivedBeforeTheDrop(t *testing.T) {
	var conns atomic.Int32
	var second atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conns.Add(1) == 1 {
			sse(w, "retry: 3000\n: open after 41\n\n") // the server's way of saying where a new stream began
			return
		}
		second.Store(r.Header.Get("Last-Event-ID"))
		sse(w, "id: 42\ndata: x\n\n")
		<-r.Context().Done()
	}))
	defer srv.Close()
	if _, err := collect(t, client(srv), apiclient.EventsOptions{Retry: time.Millisecond}, 1); err != nil {
		t.Fatal(err)
	}
	if second.Load() != "41" {
		t.Fatalf("resumed from %v", second.Load())
	}
}

func TestEventsRetriesServerErrorsButNotARefusal(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		sse(w, "id: 1\ndata: ok\n\n")
		<-r.Context().Done()
	}))
	defer srv.Close()
	var reasons []string
	var mu sync.Mutex
	got, err := collect(t, client(srv), apiclient.EventsOptions{Retry: time.Millisecond, OnRetry: func(err error) {
		mu.Lock()
		reasons = append(reasons, err.Error())
		mu.Unlock()
	}}, 1)
	if err != nil || len(got) != 1 || len(reasons) != 1 {
		t.Fatalf("%v %v %v", got, err, reasons)
	}

	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(403)
		_, _ = fmt.Fprint(w, `{"title":"Forbidden","detail":"not a member","code":"forbidden"}`)
	}))
	defer refuse.Close()
	_, err = collect(t, client(refuse), apiclient.EventsOptions{Retry: time.Millisecond}, 1)
	var ae *apiclient.Error
	if !errors.As(err, &ae) || ae.Status != 403 || ae.Code != "forbidden" {
		t.Fatalf("a refusal should end the stream with the server's error, got %v", err)
	}
}

func TestEventsStopsWhenTheCallerFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, "id: 1\ndata: a\n\n")
		<-r.Context().Done()
	}))
	defer srv.Close()
	boom := errors.New("boom")
	err := client(srv).Events(context.Background(), "/events", apiclient.EventsOptions{Retry: time.Millisecond}, func(apiclient.Event) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("%v", err)
	}
}

func TestEventsRefusesAnAnswerThatIsNotAStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, "<html>a proxy's login page</html>")
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var seen []error
	var mu sync.Mutex
	_ = client(srv).Events(ctx, "/events", apiclient.EventsOptions{Retry: 20 * time.Millisecond, OnRetry: func(err error) {
		mu.Lock()
		seen = append(seen, err)
		mu.Unlock()
	}}, func(apiclient.Event) error {
		t.Error("delivered an event from a page that is not a stream")
		return nil
	})
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || !strings.Contains(seen[0].Error(), "did not answer with an event stream") {
		t.Fatalf("%v", seen)
	}
}

func TestPlanRefusalFieldsAreKept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(402)
		_, _ = fmt.Fprint(w, `{"title":"Plan upgrade required","detail":"shell is not on the free plan; the starter plan includes it","code":"plan_required","feature":"shell","required_plan":"starter"}`)
	}))
	defer srv.Close()
	err := client(srv).Do(context.Background(), http.MethodGet, "/x", nil, nil)
	var ae *apiclient.Error
	if !errors.As(err, &ae) || ae.Status != 402 || ae.Feature != "shell" || ae.RequiredPlan != "starter" || apiclient.Code(err) != "plan_required" {
		t.Fatalf("%+v", ae)
	}
}
