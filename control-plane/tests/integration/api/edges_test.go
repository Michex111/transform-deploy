package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/cpadmin"
	"transform-deploy/control-plane/tests/support"
)

// edgesCmd runs `transform-cp edges ...` against the app's database, as an operator would.
func edgesCmd(t *testing.T, app *support.App, args ...string) (code int, out, errOut string) {
	t.Helper()
	var so, se bytes.Buffer
	code = cpadmin.Edges(context.Background(), args, func(k string) string {
		if k == "CP_DATABASE_URL" {
			return app.DSN
		}
		return ""
	}, &so, &se)
	return code, so.String(), se.String()
}

var reToken = regexp.MustCompile(`CP_EDGE_INGEST_TOKEN=(\S+)`)

func addEdge(t *testing.T, app *support.App, name string) string {
	t.Helper()
	code, out, e := edgesCmd(t, app, "add", name)
	m := reToken.FindStringSubmatch(out)
	if code != 0 || m == nil {
		t.Fatalf("edges add %s: %d %q %q", name, code, out, e)
	}
	return m[1]
}

func report(app *support.App, token string, items ...map[string]any) *support.Reply {
	h := []string{}
	if token != "" {
		h = append(h, "Authorization", "Bearer "+token)
	}
	return app.Anonymous("POST", "/internal/edge/metrics", map[string]any{"items": items}, h...)
}

func live(t *testing.T, r *support.Reply) int {
	t.Helper()
	var body struct {
		Live int `json:"edges_live"`
	}
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if err := json.Unmarshal([]byte(r.Body), &body); err != nil {
		t.Fatalf("%q: %v", r.Body, err)
	}
	return body.Live
}

func TestARouterReportsWithItsOwnTokenAndLearnsHowManyAreAlive(t *testing.T) {
	app := support.StartApp(t)
	a, b := addEdge(t, app, "edge-a"), addEdge(t, app, "edge-b")
	if !strings.HasPrefix(a, "edg_") || len(a) < 40 || a == b {
		t.Fatalf("tokens: %q %q", a, b)
	}
	if n := live(t, report(app, a)); n != 1 {
		t.Fatalf("the first router alone: %d", n)
	}
	if n := live(t, report(app, b)); n != 2 {
		t.Fatalf("a second router reported: %d alive", n)
	}
	// A router silent for over 90 seconds is gone.
	if _, err := app.Store.Pool.Exec(context.Background(), `update edges set last_seen_at = now() - interval '2 minutes' where name = 'edge-a'`); err != nil {
		t.Fatal(err)
	}
	if n := live(t, report(app, b)); n != 1 {
		t.Fatalf("a silent router still counted: %d", n)
	}
}

func TestOnlyAHashOfTheTokenIsKept(t *testing.T) {
	app := support.StartApp(t)
	token := addEdge(t, app, "edge-a")
	var hash []byte
	var hint string
	if err := app.Store.Pool.QueryRow(context.Background(), `select token_hash, token_hint from edges`).Scan(&hash, &hint); err != nil {
		t.Fatal(err)
	}
	if len(hash) != 32 || bytes.Contains(hash, []byte(token)) || hint != token[len(token)-4:] {
		t.Fatalf("hash %d bytes, hint %q", len(hash), hint)
	}
	_, out, _ := edgesCmd(t, app, "list")
	if strings.Contains(out, token) || !strings.Contains(out, "edge-a") || !strings.Contains(out, "…"+hint) || !strings.Contains(out, "active") {
		t.Fatalf("list must show the hint, never the token:\n%s", out)
	}
}

func TestAnUnknownMissingOrRevokedTokenIsRefused(t *testing.T) {
	app := support.StartApp(t)
	token := addEdge(t, app, "edge-a")
	if r := report(app, ""); r.Status != 401 {
		t.Errorf("no token: %d", r.Status)
	}
	if r := report(app, "edg_"+strings.Repeat("x", 43)); r.Status != 401 {
		t.Errorf("unknown token: %d", r.Status)
	}
	if r := report(app, token); r.Status != 200 {
		t.Fatalf("good token: %d %s", r.Status, r.Body)
	}
	if code, out, e := edgesCmd(t, app, "revoke", "edge-a"); code != 0 || !strings.Contains(out, "revoked") {
		t.Fatalf("revoke: %d %q %q", code, out, e)
	}
	if r := report(app, token); r.Status != 401 {
		t.Fatalf("a revoked token still works: %d", r.Status)
	}
	if code, _, _ := edgesCmd(t, app, "revoke", "edge-a"); code == 0 {
		t.Error("revoking twice must say there is nothing to revoke")
	}
	// The name can be used again, with a different token.
	again := addEdge(t, app, "edge-a")
	if again == token {
		t.Fatal("a new router needs a new token")
	}
	if r := report(app, again); r.Status != 200 {
		t.Fatalf("the new token: %d", r.Status)
	}
	if r := report(app, token); r.Status != 401 {
		t.Fatalf("the old token must stay revoked: %d", r.Status)
	}
	if code, _, _ := edgesCmd(t, app, "add", "edge-a"); code == 0 {
		t.Error("two live routers cannot share a name")
	}
}

func TestTheSharedTokenStillWorksUntilItIsTurnedOff(t *testing.T) {
	const shared = "the-old-shared-secret-1234"
	app := support.StartApp(t, support.WithEnv("CP_EDGE_INGEST_TOKEN", shared))
	if r := report(app, shared); r.Status != 200 {
		t.Fatalf("legacy token: %d %s", r.Status, r.Body)
	}
	fams, err := app.App.Metrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := gauge(t, fams, "cp_edge_ingest_legacy_total", ""); !ok || v != 1 {
		t.Errorf("legacy reports are counted: %v %v", v, ok)
	}
	off := support.StartApp(t, support.WithEnv("CP_EDGE_INGEST_TOKEN", shared), support.WithEnv("CP_EDGE_INGEST_LEGACY", "false"))
	if r := report(off, shared); r.Status != 401 {
		t.Fatalf("legacy turned off: %d", r.Status)
	}
	// A router's own token works either way, and does not count as legacy.
	own := addEdge(t, off, "edge-a")
	if r := report(off, own); r.Status != 200 {
		t.Fatalf("own token with legacy off: %d", r.Status)
	}
}

func TestWithNoSharedTokenConfiguredNoSharedTokenWorks(t *testing.T) {
	app := support.StartApp(t)
	if r := report(app, ""); r.Status != 401 {
		t.Fatalf("%d", r.Status)
	}
	// An empty configured secret must never match an empty or missing one.
	if r := app.Anonymous("POST", "/internal/edge/metrics", map[string]any{}, "Authorization", "Bearer "); r.Status != 401 {
		t.Fatalf("empty bearer: %d", r.Status)
	}
}

func TestAClientThatKeepsSendingBadTokensIsRefusedBeforeItsTokenIsLooked(t *testing.T) {
	app := support.StartApp(t, slow("AUTH_FAIL", 3)...)
	good := addEdge(t, app, "edge-a")
	for i := range 3 {
		if r := report(app, "edg_"+strings.Repeat("y", 43)); r.Status != 401 {
			t.Fatalf("guess %d: %d", i, r.Status)
		}
	}
	if r := report(app, good); r.Status != 429 {
		t.Fatalf("a good token from an address that keeps guessing: %d", r.Status)
	}
}

func TestEachRouterIsLimitedToItsOwnReportingRate(t *testing.T) {
	app := support.StartApp(t)
	a, b := addEdge(t, app, "edge-a"), addEdge(t, app, "edge-b")
	refused := 0
	for range 30 {
		if r := report(app, a); r.Status == 429 {
			refused++
		}
	}
	if refused < 15 {
		t.Fatalf("a router reporting 30 times in an instant was refused only %d times", refused)
	}
	if r := report(app, b); r.Status != 200 {
		t.Fatalf("another router has its own allowance: %d", r.Status)
	}
}

func TestAReportIsNotTouchedMoreOftenThanEveryTwentySeconds(t *testing.T) {
	app := support.StartApp(t)
	a := addEdge(t, app, "edge-a")
	ctx := context.Background()
	report(app, a)
	var first, second, third string
	q := `select last_seen_at::text from edges where name = 'edge-a'`
	if err := app.Store.Pool.QueryRow(ctx, q).Scan(&first); err != nil {
		t.Fatal(err)
	}
	report(app, a)
	if err := app.Store.Pool.QueryRow(ctx, q).Scan(&second); err != nil || second != first {
		t.Fatalf("a second report within seconds rewrote the row: %q then %q (%v)", first, second, err)
	}
	if _, err := app.Store.Pool.Exec(ctx, `update edges set last_seen_at = now() - interval '30 seconds'`); err != nil {
		t.Fatal(err)
	}
	report(app, a)
	if err := app.Store.Pool.QueryRow(ctx, q).Scan(&third); err != nil || third == second {
		t.Fatalf("a report after 30 s must refresh it: %q (%v)", third, err)
	}
}
