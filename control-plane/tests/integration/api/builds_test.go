package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/blob"
	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/tests/support"
)

type buildWorld struct {
	*world
	blobDir            string
	alphaSvc, bravoSvc uuid.UUID
	alphaOrg, bravoOrg uuid.UUID
}

func newBuildWorld(t *testing.T) *buildWorld {
	t.Helper()
	dir := t.TempDir()
	w := newWorldWith(t, support.WithEnv("CP_BLOB_DIR", dir), support.WithEnv("CP_REGISTRY_ADDR", "registry.test:5000"))
	bw := &buildWorld{world: w, blobDir: dir}
	ctx := context.Background()
	for slug, dst := range map[string]*[2]uuid.UUID{"alpha": {}, "bravo": {}} {
		var org, svc uuid.UUID
		if err := w.app.Store.Pool.QueryRow(ctx, `select o.id, s.id from orgs o join services s on s.org_id = o.id where o.slug = $1`, slug).Scan(&org, &svc); err != nil {
			t.Fatal(err)
		}
		dst[0], dst[1] = org, svc
		if slug == "alpha" {
			bw.alphaOrg, bw.alphaSvc = org, svc
		} else {
			bw.bravoOrg, bw.bravoSvc = org, svc
		}
	}
	return bw
}

// newBuild inserts a build row in the given status.
func (w *buildWorld) newBuild(t *testing.T, org, svc uuid.UUID, status string, mutate ...string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := w.app.Store.Pool.QueryRow(context.Background(),
		`insert into builds (org_id, service_id, content_key, sha, build_spec) values ($1,$2,$3,$4,'{}') returning id`,
		org, svc, uuid.NewString(), strings.Repeat("a", 40)).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	mutate = append([]string{"status = '" + status + "'"}, mutate...)
	if status == "succeeded" && !strings.Contains(strings.Join(mutate, ","), "image_digest") {
		mutate = append(mutate, "image_digest = 'sha256:"+strings.Repeat("c", 64)+"'")
	}
	if _, err := w.app.Store.Pool.Exec(context.Background(), "update builds set "+strings.Join(mutate, ", ")+" where id = $1", id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (w *buildWorld) addLogs(t *testing.T, id uuid.UUID, from, to int) {
	t.Helper()
	for i := from; i <= to; i++ {
		if _, err := w.app.Store.Pool.Exec(context.Background(),
			`insert into build_logs (build_id, seq, stream, line) values ($1,$2,'out',$3)`, id, i, fmt.Sprintf("line %d", i)); err != nil {
			t.Fatal(err)
		}
	}
}

type buildJSON struct {
	ID              uuid.UUID `json:"id"`
	Status          string    `json:"status"`
	Image           *string   `json:"image"`
	ImageDigest     *string   `json:"image_digest"`
	Failure         *string   `json:"failure"`
	Error           *string   `json:"error"`
	CancelRequested bool      `json:"cancel_requested"`
	StartedAt       *string   `json:"started_at"`
}

func TestBuildsAreReadableByMembersOnly(t *testing.T) {
	w := newBuildWorld(t)
	digest := "sha256:" + strings.Repeat("b", 64)
	ok := w.newBuild(t, w.alphaOrg, w.alphaSvc, "succeeded", "image_digest = '"+digest+"', image_size = 100, finished_at = now(), started_at = now()")
	bad := w.newBuild(t, w.alphaOrg, w.alphaSvc, "failed", "failure = 'build', error = 'exit code: 2'")
	foreign := w.newBuild(t, w.bravoOrg, w.bravoSvc, "queued")

	var got buildJSON
	r := w.viewer.Do("GET", "/api/v1/orgs/alpha/builds/"+ok.String(), nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r.JSON(&got)
	if got.Status != "succeeded" || got.ImageDigest == nil || *got.ImageDigest != digest || got.Image == nil ||
		*got.Image != "registry.test:5000/"+w.alphaOrg.String()+"/"+w.alphaSvc.String()+"@"+digest {
		t.Fatalf("%+v %s", got, r.Body)
	}
	for _, leak := range []string{"worker", "heartbeat", "log_key", "build_spec", "payload"} {
		if strings.Contains(r.Body, leak) {
			t.Errorf("the build response exposes %q: %s", leak, r.Body)
		}
	}
	var f buildJSON
	w.viewer.Do("GET", "/api/v1/orgs/alpha/builds/"+bad.String(), nil).JSON(&f)
	if f.Failure == nil || *f.Failure != "build" || f.Error == nil || *f.Error != "exit code: 2" || f.Image != nil {
		t.Fatalf("%+v", f)
	}

	// Another organization's build is invisible, however it is asked for.
	for name, tc := range map[string]struct {
		who  *actor
		path string
	}{
		"through our org slug":        {w.viewer, "/api/v1/orgs/alpha/builds/" + foreign.String()},
		"as an outsider":              {w.outsider, "/api/v1/orgs/alpha/builds/" + ok.String()},
		"another org's owner":         {w.otherOwner, "/api/v1/orgs/alpha/builds/" + ok.String()},
		"through the other org slug":  {w.otherOwner, "/api/v1/orgs/bravo/builds/" + ok.String()},
		"a build that does not exist": {w.viewer, "/api/v1/orgs/alpha/builds/" + uuid.NewString()},
	} {
		if r := tc.who.Do("GET", tc.path, nil); r.Status != 404 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := w.app.Anonymous("GET", "/api/v1/orgs/alpha/builds/"+ok.String(), nil); r.Status != 401 {
		t.Fatalf("anonymous: %d", r.Status)
	}
	if r := w.viewer.Do("GET", "/api/v1/orgs/alpha/builds/not-a-uuid", nil); r.Status != 400 {
		t.Fatalf("a malformed id: %d", r.Status)
	}

	// Listing is per service, newest first, and limited.
	var list struct{ Items []buildJSON }
	w.viewer.Do("GET", "/api/v1/orgs/alpha/services/"+w.alphaSvc.String()+"/builds?limit=1", nil).JSON(&list)
	if len(list.Items) != 1 || list.Items[0].ID != bad {
		t.Fatalf("newest first: %+v", list.Items)
	}
	list.Items = nil
	w.viewer.Do("GET", "/api/v1/orgs/alpha/services/"+w.alphaSvc.String()+"/builds", nil).JSON(&list)
	if len(list.Items) != 3 { // the two above and the one every test world starts with
		t.Fatalf("%+v", list.Items)
	}
	if r := w.otherOwner.Do("GET", "/api/v1/orgs/bravo/services/"+w.alphaSvc.String()+"/builds", nil); r.Status != 200 || strings.Contains(r.Body, ok.String()) {
		t.Fatalf("another organization's service listed through ours: %d %s", r.Status, r.Body)
	}
}

func TestOnlyDevelopersCancelBuilds(t *testing.T) {
	w := newBuildWorld(t)
	queued := w.newBuild(t, w.alphaOrg, w.alphaSvc, "queued")
	running := w.newBuild(t, w.alphaOrg, w.alphaSvc, "running", "worker = 'w1', heartbeat_at = now(), started_at = now()")
	done := w.newBuild(t, w.alphaOrg, w.alphaSvc, "succeeded")
	cancel := func(a *actor, org string, id uuid.UUID) *support.Reply {
		return a.Do("POST", "/api/v1/orgs/"+org+"/builds/"+id.String()+"/cancel", nil)
	}

	if r := cancel(w.viewer, "alpha", queued); r.Status != 403 {
		t.Fatalf("viewer: %d", r.Status)
	}
	for _, a := range []*actor{w.outsider, w.otherOwner} {
		if r := cancel(a, "alpha", queued); r.Status != 404 {
			t.Fatalf("outsider: %d", r.Status)
		}
	}
	if r := cancel(w.otherOwner, "bravo", queued); r.Status != 404 {
		t.Fatalf("through the other org: %d", r.Status)
	}
	if r := w.app.Anonymous("POST", "/api/v1/orgs/alpha/builds/"+queued.String()+"/cancel", nil); r.Status != 401 {
		t.Fatalf("anonymous: %d", r.Status)
	}
	var st string
	_ = w.app.Store.Pool.QueryRow(context.Background(), `select status from builds where id = $1`, queued).Scan(&st)
	if st != "queued" {
		t.Fatalf("a refused cancel changed the build: %s", st)
	}

	var b buildJSON
	r := cancel(w.dev, "alpha", queued)
	r.JSON(&b)
	if r.Status != 200 || b.Status != "canceled" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// A running build is asked to stop; its worker does the rest.
	r = cancel(w.dev, "alpha", running)
	b = buildJSON{}
	r.JSON(&b)
	if r.Status != 200 || b.Status != "running" || !b.CancelRequested {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Asking again is harmless, and a finished build cannot be canceled.
	if r := cancel(w.admin, "alpha", running); r.Status != 200 {
		t.Fatalf("repeat: %d %s", r.Status, r.Body)
	}
	for _, id := range []uuid.UUID{done, queued} {
		if r := cancel(w.owner, "alpha", id); r.Status != 409 || r.Code() != "build_finished" {
			t.Fatalf("finished: %d %s", r.Status, r.Body)
		}
	}
	if r := cancel(w.owner, "alpha", uuid.New()); r.Status != 404 {
		t.Fatalf("unknown: %d", r.Status)
	}
	if r := w.owner.Do("GET", "/api/v1/orgs/alpha/audit", nil); !strings.Contains(r.Body, "build.cancel") {
		t.Fatalf("not audited: %s", r.Body)
	}
}

// stream opens a log request and returns the lines of its body as they arrive.
func stream(t *testing.T, w *buildWorld, a *actor, path string, headers ...string) (streamHead, <-chan string) {
	t.Helper()
	return streamApp(t, w.app, a, path, headers...)
}

// streamApp is stream for any app.
func streamApp(t *testing.T, app *support.App, a *actor, path string, headers ...string) (streamHead, <-chan string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, app.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+a.Token)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	lines := make(chan string, 1000)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	return streamHead{Status: res.StatusCode, Header: res.Header}, lines
}

type streamHead struct {
	Status int
	Header http.Header
}

func TestBuildLogsAsLines(t *testing.T) {
	w := newBuildWorld(t)
	id := w.newBuild(t, w.alphaOrg, w.alphaSvc, "running", "worker = 'w', heartbeat_at = now()")
	w.addLogs(t, id, 1, 5)
	path := "/api/v1/orgs/alpha/builds/" + id.String() + "/logs"

	res, lines := stream(t, w, w.viewer, path+"?after=2")
	if res.Status != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/x-ndjson") || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", res.Status, res.Header)
	}
	var seqs []int64
	for l := range lines {
		var e build.Entry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			t.Fatalf("%q", l)
		}
		seqs = append(seqs, e.Seq)
	}
	if fmt.Sprint(seqs) != "[3 4 5]" {
		t.Fatalf("a running build without follow returns what exists after the cursor, got %v", seqs)
	}

	for name, tc := range map[string]struct {
		who  *actor
		path string
		want int
	}{
		"outsider":         {w.outsider, path, 404},
		"other org owner":  {w.otherOwner, path, 404},
		"through bravo":    {w.otherOwner, "/api/v1/orgs/bravo/builds/" + id.String() + "/logs", 404},
		"bad cursor":       {w.viewer, path + "?after=-1", 400},
		"cursor not a num": {w.viewer, path + "?after=x", 400},
	} {
		if r := tc.who.Do("GET", tc.path, nil); r.Status != tc.want {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := w.app.Anonymous("GET", path, nil); r.Status != 401 {
		t.Fatalf("anonymous: %d", r.Status)
	}
}

func TestFollowingALogLiveWithServerSentEvents(t *testing.T) {
	w := newBuildWorld(t)
	id := w.newBuild(t, w.alphaOrg, w.alphaSvc, "running", "worker = 'w', heartbeat_at = now()")
	w.addLogs(t, id, 1, 2)
	path := "/api/v1/orgs/alpha/builds/" + id.String() + "/logs"

	res, lines := stream(t, w, w.viewer, path, "Accept", "text/event-stream")
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("%v", res.Header)
	}
	next := func() string {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the stream ended")
			}
			return l
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for the next event line")
		}
		return ""
	}
	event := func() (id, name, data string) {
		for {
			l := next()
			switch {
			case l == "":
				return
			case strings.HasPrefix(l, "id: "):
				id = strings.TrimPrefix(l, "id: ")
			case strings.HasPrefix(l, "event: "):
				name = strings.TrimPrefix(l, "event: ")
			case strings.HasPrefix(l, "data: "):
				data = strings.TrimPrefix(l, "data: ")
			}
		}
	}
	for want := 1; want <= 2; want++ {
		i, n, d := event()
		if i != strconv.Itoa(want) || n != "log" || !strings.Contains(d, fmt.Sprintf("line %d", want)) {
			t.Fatalf("event %d: %q %q %q", want, i, n, d)
		}
	}

	// Lines written while the client is connected arrive without a new request.
	go func() {
		time.Sleep(300 * time.Millisecond)
		w.addLogs(t, id, 3, 4)
		time.Sleep(300 * time.Millisecond)
		if _, err := w.app.Store.Pool.Exec(context.Background(),
			`update builds set status = 'succeeded', image_digest = 'sha256:`+strings.Repeat("d", 64)+`', finished_at = now(), log_bytes = 40 where id = $1`, id); err != nil {
			t.Error(err)
		}
	}()
	for want := 3; want <= 4; want++ {
		if i, _, d := event(); i != strconv.Itoa(want) || !strings.Contains(d, fmt.Sprintf("line %d", want)) {
			t.Fatalf("live event %d: %q %q", want, i, d)
		}
	}
	_, name, data := event()
	if name != "end" || !strings.Contains(data, `"done":true`) || !strings.Contains(data, `"after":4`) {
		t.Fatalf("the stream must end when the build does: %q %q", name, data)
	}
	if _, ok := <-lines; ok {
		t.Fatal("data after the end event")
	}

	// A reconnecting client resumes where it stopped.
	res, lines = stream(t, w, w.viewer, path, "Accept", "text/event-stream", "Last-Event-ID", "3")
	var got []string
	for l := range lines {
		if strings.HasPrefix(l, "id: ") {
			got = append(got, strings.TrimPrefix(l, "id: "))
		}
	}
	if fmt.Sprint(got) != "[4]" || res.Status != 200 {
		t.Fatalf("resumed with %v", got)
	}
}

func TestArchivedLogsAreReadFromObjectStorage(t *testing.T) {
	w := newBuildWorld(t)
	id := w.newBuild(t, w.alphaOrg, w.alphaSvc, "succeeded", "finished_at = now(), log_bytes = 30")
	bs, err := blob.NewFS(w.blobDir)
	if err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for i := 1; i <= 4; i++ {
		b, _ := json.Marshal(build.Entry{Seq: int64(i), At: time.Now(), Stream: "out", Line: fmt.Sprintf("archived %d", i)})
		body.Write(append(b, '\n'))
	}
	key := build.LogKey(w.alphaOrg, id)
	if err := bs.Put(context.Background(), key, strings.NewReader(body.String()), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := w.app.Store.Pool.Exec(context.Background(), `update builds set log_key = $2 where id = $1`, id, key); err != nil {
		t.Fatal(err)
	}
	r := w.viewer.Do("GET", "/api/v1/orgs/alpha/builds/"+id.String()+"/logs?after=1", nil)
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if strings.Contains(r.Body, "archived 1") || !strings.Contains(r.Body, "archived 2") || !strings.Contains(r.Body, "archived 4") {
		t.Fatalf("%s", r.Body)
	}
	// Following a finished build returns what there is and ends.
	_, lines := stream(t, w, w.viewer, "/api/v1/orgs/alpha/builds/"+id.String()+"/logs", "Accept", "text/event-stream")
	var sawEnd bool
	for l := range lines {
		sawEnd = sawEnd || strings.HasPrefix(l, "event: end")
	}
	if !sawEnd {
		t.Fatal("the stream of a finished build did not end")
	}
}
