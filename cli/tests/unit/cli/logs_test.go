package cli_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const logsPath = "/api/v1/orgs/acme/service-envs/" + apiProd + "/logs"

func TestLogsSearchAndRangeBecomeTheServersQuery(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET "+logsPath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, `{"id":1,"stream":"stdout","instance":0,"data":"hit\n"}`)
		_, _ = fmt.Fprintln(w, `{"done":true,"ok":true,"search":"substring"}`)
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("logs", "api", "--since", "2h", "--until", "30m", "--grep", "Time Out", "--stream", "stderr", "--instance", "2", "--deploy", "d-1")
	if code != 0 || !strings.Contains(out, "hit") {
		t.Fatalf("%d %s %s", code, out, e)
	}
	q, err := url.ParseQuery(cp.Requests("GET", logsPath)[0].Query)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"q": "Time Out", "stream": "stderr", "instance": "2", "deployment_id": "d-1"} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q (%v)", k, q.Get(k), want, q)
		}
	}
	// Narrowing leaves "the last 100" out: a search wants every match.
	if q.Has("tail") {
		t.Errorf("tail was sent with a search: %v", q)
	}
	since, until := q.Get("since"), q.Get("until")
	if since == "" || until == "" || since >= until {
		t.Errorf("the range is %s to %s", since, until)
	}
}

func TestLogsWithNothingElseAsksForTheLastHundredAndAnExplicitTailWins(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET "+logsPath, func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, `{"done":true,"ok":true}`) })
	_, _, _ = r.Run("link")
	r.Run("logs", "api")
	r.Run("logs", "api", "--grep", "x", "--tail", "5")
	r.Run("logs", "api", "--since", "5m")
	got := cp.Requests("GET", logsPath)
	if got[0].Query != "tail=100" || !strings.Contains(got[1].Query, "tail=5") || strings.Contains(got[2].Query, "tail") {
		t.Fatalf("%q %q %q", got[0].Query, got[1].Query, got[2].Query)
	}
}

func TestLogsFollowsThePagesTheServerOffers(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET "+logsPath, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Query().Get("cursor") {
		case "":
			_, _ = fmt.Fprintln(w, `{"id":1,"stream":"stdout","data":"one\n"}`)
			_, _ = fmt.Fprintln(w, `{"done":true,"ok":true,"next":"100.1"}`)
		case "100.1":
			_, _ = fmt.Fprintln(w, `{"id":2,"stream":"stdout","data":"two\n"}`)
			_, _ = fmt.Fprintln(w, `{"done":true,"ok":true,"next":"200.2"}`)
		default:
			_, _ = fmt.Fprintln(w, `{"id":3,"stream":"stdout","data":"three\n"}`)
			_, _ = fmt.Fprintln(w, `{"done":true,"ok":true}`)
		}
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("logs", "api", "--grep", "x")
	if code != 0 || out != "one\ntwo\nthree\n" {
		t.Fatalf("%d %q %s", code, out, e)
	}
	got := cp.Requests("GET", logsPath)
	if len(got) != 3 || !strings.Contains(got[1].Query, "cursor=100.1") || !strings.Contains(got[2].Query, "cursor=200.2") {
		t.Fatalf("%v", got)
	}
	// As JSON, every line comes through and the page ends are not shown.
	_, out, _ = r.Run("logs", "api", "--grep", "x", "--json")
	if strings.Count(out, "\n") != 4 || strings.Contains(out, "next") {
		t.Fatalf("%q", out)
	}
}

func TestLogsKeepsThePlatformsNotesApartFromTheProgramsOutput(t *testing.T) {
	r, cp := shop(t)
	cp.Mux.HandleFunc("GET "+logsPath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, `{"id":1,"stream":"stdout","data":"app output\n"}`)
		_, _ = fmt.Fprintln(w, `{"id":2,"stream":"system","data":"[transform] 12 log lines were dropped here\n"}`)
		_, _ = fmt.Fprintln(w, `{"done":true,"ok":true}`)
	})
	_, _, _ = r.Run("link")
	code, out, e := r.Run("logs", "api")
	if code != 0 || out != "app output\n" || !strings.Contains(e, "12 log lines were dropped") {
		t.Fatalf("%d out=%q err=%q", code, out, e)
	}
}

func TestLogsRefusesWhatCannotWorkBeforeAskingTheServer(t *testing.T) {
	r, cp := shop(t)
	_, _, _ = r.Run("link")
	for _, args := range [][]string{
		{"logs", "api", "--stream", "both"},
		{"logs", "api", "--since", "yesterday-ish"},
		{"logs", "api", "--until", "never"},
		{"logs", "api", "--since", "1h", "--until", "2h"},
		{"logs", "api", "--live", "--grep", "x"},
		{"logs", "api", "--grep", strings.Repeat("a", 201)},
		{"logs", "api", "--tail", "-1"},
	} {
		if code, _, e := r.Run(args...); code != 2 || e == "" {
			t.Errorf("%v: %d %q", args, code, e)
		}
	}
	if n := len(cp.Requests("GET", logsPath)); n != 0 {
		t.Fatalf("%d requests went out for commands that could not work", n)
	}
	// --live asks for the container itself.
	cp.Mux.HandleFunc("GET "+logsPath, func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, `{"done":true,"ok":true}`) })
	r.Run("logs", "api", "--live")
	if q := cp.Requests("GET", logsPath)[0].Query; !strings.Contains(q, "source=live") {
		t.Fatalf("%s", q)
	}
}
