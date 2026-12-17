package apiclient

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Event is one server-sent event.
type Event struct {
	ID   string
	Name string // "message" when the server named none
	Data string
}

// EventsOptions say where a followed stream starts and how it behaves when the connection drops.
type EventsOptions struct {
	// After is the id of the last event already seen; the stream continues after it. Empty means
	// whatever the server does for a new client (for the control plane's timeline: only new events).
	After string
	// Retry is the pause before the first reconnect (default 1 s); it doubles up to 15 s and starts
	// again after a connection delivered something.
	Retry time.Duration
	// OnRetry is told why a connection was lost, before the pause. May be nil.
	OnRetry func(err error)
}

const maxEventLine = 1 << 20

// Events follows a server-sent-events endpoint, calling fn with each event, until ctx is done
// (which is not an error) or fn returns an error. A dropped connection, a server error (5xx) and a
// stream the server ended on purpose are all followed by a reconnect that sends the last event id
// it saw as Last-Event-ID, so nothing is missed and nothing is repeated. An answer that says the
// request itself is wrong (4xx other than 408 and 429) ends it with that error.
func (c *Client) Events(ctx context.Context, path string, opt EventsOptions, fn func(Event) error) error {
	last := opt.After
	base := opt.Retry
	if base <= 0 {
		base = time.Second
	}
	wait := base
	for {
		progressed, err := c.eventsOnce(ctx, path, &last, fn)
		if ctx.Err() != nil {
			return nil
		}
		var fe *fnError
		if errors.As(err, &fe) {
			return fe.err
		}
		var ae *Error
		if errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500 && ae.Status != http.StatusRequestTimeout && ae.Status != http.StatusTooManyRequests {
			return err
		}
		if progressed {
			wait = base
		}
		if err != nil && opt.OnRetry != nil {
			opt.OnRetry(err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		if wait *= 2; wait > 15*time.Second {
			wait = 15 * time.Second
		}
	}
}

// fnError marks an error returned by the caller's function, which must not be retried.
type fnError struct{ err error }

func (e *fnError) Error() string { return e.err.Error() }

// eventsOnce makes one connection. It reports whether it delivered anything.
func (c *Client) eventsOnce(ctx context.Context, path string, last *string, fn func(Event) error) (bool, error) {
	var extra http.Header
	if *last != "" {
		extra = http.Header{"Last-Event-Id": {*last}}
	}
	resp, err := c.sendAs(ctx, http.MethodGet, path, nil, "text/event-stream", extra)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		return false, problem(resp)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		return false, fmt.Errorf("the server did not answer with an event stream (%q)", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), maxEventLine)
	var ev Event
	var data []string
	progressed := false
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if len(data) > 0 {
				ev.Data = strings.Join(data, "\n")
				if ev.Name == "" {
					ev.Name = "message"
				}
				if ev.ID != "" {
					*last = ev.ID
				}
				progressed = true
				// "end" is the server closing a long stream; the reconnect continues it.
				if ev.Name != "end" {
					if err := fn(ev); err != nil {
						return progressed, &fnError{err}
					}
				}
			}
			ev, data = Event{}, nil
		case strings.HasPrefix(line, ":"):
			// A comment. The control plane announces where a new stream starts, so a stream that
			// delivered nothing before it dropped still resumes from the right place.
			if rest, ok := strings.CutPrefix(line, ": open after "); ok && *last == "" {
				*last = strings.TrimSpace(rest)
			}
		default:
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "id":
				if !strings.ContainsRune(value, 0) {
					ev.ID = value
				}
			case "event":
				ev.Name = value
			case "data":
				data = append(data, value)
			}
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return progressed, err
	}
	return progressed, nil
}
