package build_test

import (
	"archive/tar"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/moby/buildkit/client"
	"github.com/opencontainers/go-digest"

	"transform-deploy/control-plane/internal/build"
)

// ociTar writes a one-image OCI layout like BuildKit's exporter and tars it.
func ociTar(t *testing.T) (*bytes.Buffer, string) {
	t.Helper()
	dir := t.TempDir()
	img, err := random.Image(2048, 2)
	if err != nil {
		t.Fatal(err)
	}
	p, err := layout.Write(dir, empty.Index)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.AppendImage(img); err != nil {
		t.Fatal(err)
	}
	d, _ := img.Digest()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	_ = filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if e.IsDir() {
			return tw.WriteHeader(&tar.Header{Name: rel + "/", Typeflag: tar.TypeDir, Mode: 0o755})
		}
		data, _ := os.ReadFile(path)
		if err := tw.WriteHeader(&tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err = tw.Write(data)
		return err
	})
	_ = tw.Close()
	return &b, d.String()
}

func TestAnExportedImageRoundTrips(t *testing.T) {
	in, want := ociTar(t)
	dir := t.TempDir()
	if err := build.ExtractOCI(in, dir, 1<<30); err != nil {
		t.Fatal(err)
	}
	img, err := build.LoadImage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := img.Digest(); got.String() != want {
		t.Fatalf("digest %s, want %s", got, want)
	}
	if _, err := img.Layers(); err != nil {
		t.Fatal(err)
	}
}

func TestHostileImageArchivesAreRefused(t *testing.T) {
	good := strings.Repeat("a", 64)
	for name, e := range map[string]entry{
		"parent path":     {name: "../escape", body: "x", mode: 0o644},
		"path in blobs":   {name: "blobs/sha256/../../escape", body: "x", mode: 0o644},
		"absolute":        {name: "/etc/cron.d/x", body: "x", mode: 0o644},
		"unknown file":    {name: "extra.txt", body: "x", mode: 0o644},
		"blob not a hash": {name: "blobs/sha256/not-hex", body: "x", mode: 0o644},
		"short hash":      {name: "blobs/sha256/abc", body: "x", mode: 0o644},
		"other algorithm": {name: "blobs/sha512/" + good, body: "x", mode: 0o644},
		"nested":          {name: "blobs/sha256/" + good + "/x", body: "x", mode: 0o644},
		"symlink":         {name: "blobs/sha256/" + good, typ: tar.TypeSymlink, link: "/etc/passwd"},
		"hard link":       {name: "index.json", typ: tar.TypeLink, link: "/etc/passwd"},
		"device":          {name: "index.json", typ: tar.TypeChar},
	} {
		dir := t.TempDir()
		err := build.ExtractOCI(makeTar(t, e), dir, 1<<20)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, serr := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); serr == nil {
			t.Errorf("%s: wrote outside the destination", name)
		}
	}
	// A repeated name does not overwrite what was already extracted.
	dir := t.TempDir()
	if err := build.ExtractOCI(makeTar(t, entry{name: "index.json", body: "{}", mode: 0o644}, entry{name: "index.json", body: "{}", mode: 0o644}), dir, 1<<20); err == nil {
		t.Error("a duplicate entry was accepted")
	}
	err := build.ExtractOCI(makeTar(t, entry{name: "blobs/sha256/" + good, body: strings.Repeat("x", 4000), mode: 0o644}), t.TempDir(), 1000)
	mustUser(t, err, build.FailLimit)
	if err := build.ExtractOCI(bytes.NewBufferString("garbage"), t.TempDir(), 1000); err == nil {
		t.Error("garbage accepted")
	}
	if _, err := build.LoadImage(t.TempDir()); err == nil {
		t.Error("an empty directory loaded as an image")
	}
}

type lines struct{ got []string }

func (l *lines) Line(stream, line string) { l.got = append(l.got, stream+" "+line) }

func TestBuildProgressReadsLikeALog(t *testing.T) {
	d1, d2, d3 := digest.FromString("1"), digest.FromString("2"), digest.FromString("3")
	t0 := time.Now()
	t1 := t0.Add(1500 * time.Millisecond)
	ch := make(chan *client.SolveStatus, 4)
	ch <- &client.SolveStatus{Vertexes: []*client.Vertex{
		{Digest: d1, Name: "[1/2] FROM docker.io/library/busybox", Started: &t0},
		{Digest: d2, Name: "[2/2] RUN make", Started: &t0},
	}}
	ch <- &client.SolveStatus{
		Vertexes: []*client.Vertex{{Digest: d1, Name: "[1/2] FROM docker.io/library/busybox", Started: &t0, Completed: &t1, Cached: true}},
		// A line split over two chunks, a carriage return, then more output.
		Logs: []*client.VertexLog{{Vertex: d2, Stream: 1, Data: []byte("compil")}, {Vertex: d2, Stream: 1, Data: []byte("ing\r\nwarn: x\nlast")}},
	}
	ch <- &client.SolveStatus{
		Logs:     []*client.VertexLog{{Vertex: d2, Stream: 2, Data: []byte("boom\n")}},
		Vertexes: []*client.Vertex{{Digest: d2, Name: "[2/2] RUN make", Started: &t0, Completed: &t1, Error: "process \"make\" did not complete successfully: exit code: 2"}},
	}
	ch <- &client.SolveStatus{Vertexes: []*client.Vertex{{Digest: d3, Name: "exporting", Started: &t0, Completed: &t1}}}
	close(ch)
	var l lines
	build.LogProgress(ch, &l)
	want := []string{
		"out #1 [1/2] FROM docker.io/library/busybox",
		"out #2 [2/2] RUN make",
		"out #2 compiling",
		"out #2 warn: x",
		"out #1 CACHED",
		"err #2 boom",
		"out #2 last",
		"err #2 ERROR: process \"make\" did not complete successfully: exit code: 2",
		"out #3 exporting",
		"out #3 DONE 1.5s",
	}
	if strings.Join(l.got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(l.got, "\n"), strings.Join(want, "\n"))
	}
}

// BuildKit's own error for a step that filled the disk is only "exit code 1", and by the time the build is
// classified the step's files may be gone, so what the step printed is the evidence.
func TestAStepThatSaysTheDiskIsFullIsRecognized(t *testing.T) {
	d := digest.FromString("step")
	t0 := time.Now()
	t1 := t0.Add(time.Second)
	run := func(st ...*client.SolveStatus) build.Progress {
		ch := make(chan *client.SolveStatus, len(st))
		for _, s := range st {
			ch <- s
		}
		close(ch)
		return build.LogProgress(ch, &lines{})
	}
	started := &client.Vertex{Digest: d, Name: "[2/2] RUN make", Started: &t0}
	done := func(errText string) *client.Vertex {
		return &client.Vertex{Digest: d, Name: "[2/2] RUN make", Started: &t0, Completed: &t1, Error: errText}
	}
	for name, tc := range map[string]struct {
		st   []*client.SolveStatus
		want bool
	}{
		"printed on stderr": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}, Logs: []*client.VertexLog{{Vertex: d, Stream: 2, Data: []byte("dd: error writing '/big': No space left on device\n")}}},
		}, true},
		"split over two chunks": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}, Logs: []*client.VertexLog{{Vertex: d, Stream: 2, Data: []byte("write failed: no space ")}, {Vertex: d, Stream: 2, Data: []byte("left on device\n")}}},
		}, true},
		"an unfinished last line, read when the step ends": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}, Logs: []*client.VertexLog{{Vertex: d, Stream: 1, Data: []byte("cp: write error: No space left on device")}}},
			{Vertexes: []*client.Vertex{done("exit code: 1")}},
		}, true},
		"in the step's error": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}},
			{Vertexes: []*client.Vertex{done("failed to copy: no space left on device")}},
		}, true},
		"the step's own command says it, in BuildKit's error": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}},
			{Vertexes: []*client.Vertex{done("process \"/bin/sh -c echo no space left on device\" did not complete successfully: exit code: 3")}},
		}, false},
		"the same, as the whole solve reports it": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}},
			{Vertexes: []*client.Vertex{done("failed to solve: process \"/bin/sh -c echo no space left on device\" did not complete successfully: exit code: 3")}},
		}, false},
		"the command and the cause both say it": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}},
			{Vertexes: []*client.Vertex{done("process \"/bin/sh -c echo no space left on device\" did not complete successfully: write /x: no space left on device")}},
		}, true},
		"ordinary output": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{started}, Logs: []*client.VertexLog{{Vertex: d, Stream: 1, Data: []byte("compiling\n")}}},
			{Vertexes: []*client.Vertex{done("exit code: 2")}},
		}, false},
		"only the step's name says it": {[]*client.SolveStatus{
			{Vertexes: []*client.Vertex{{Digest: d, Name: "RUN echo no space left on device", Started: &t0}}, Logs: []*client.VertexLog{{Vertex: d, Stream: 1, Data: []byte("ok\n")}}},
			{Vertexes: []*client.Vertex{{Digest: d, Name: "RUN echo no space left on device", Started: &t0, Completed: &t1}}},
		}, false},
	} {
		if got := run(tc.st...).OutOfSpace; got != tc.want {
			t.Errorf("%s: OutOfSpace = %v, want %v", name, got, tc.want)
		}
	}
}
