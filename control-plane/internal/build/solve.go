package build

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	bkclient "github.com/moby/buildkit/client"
	_ "github.com/moby/buildkit/client/connhelper/dockercontainer" // registers docker-container://
	"github.com/tonistiigi/fsutil"

	"transform-deploy/core/gitmirror"
)

var errTimeout = errors.New("the build ran out of time")

// Build implements Builder.
func (b *engine) Build(parent context.Context, req Request) error {
	ctx, cancel := context.WithTimeoutCause(parent, b.cfg.Limits.Timeout, errTimeout)
	defer cancel()

	frontendAttrs, mounts, cleanup, err := b.plan(req)
	if err != nil {
		return err
	}
	defer cleanup()

	name, err := b.launch(ctx, req.ID)
	if err != nil {
		return b.fail(ctx, parent, "", false, err)
	}
	defer b.remove(name)
	req.Log.Line("sys", b.describe())

	c, err := b.connect(ctx, name)
	if err != nil {
		return b.fail(ctx, parent, name, false, err)
	}
	defer func() { _ = c.Close() }()

	f, err := os.OpenFile(req.OutPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // a path the worker made
	if err != nil {
		return err
	}
	limit := b.cfg.Limits.MaxImageBytes
	exporter := bkclient.ExporterOCI
	if req.Spec.Type == KindStatic {
		limit, exporter = b.cfg.Limits.MaxArtifactBytes*2, bkclient.ExporterTar
	}
	cw := &countingWriter{w: f, max: limit}
	opt := bkclient.SolveOpt{
		Frontend:      "dockerfile.v0",
		FrontendAttrs: frontendAttrs,
		LocalMounts:   mounts,
		Exports: []bkclient.ExportEntry{{
			Type: exporter,
			Output: func(map[string]string) (io.WriteCloser, error) {
				return nopCloser{cw}, nil
			},
		}},
	}

	status := make(chan *bkclient.SolveStatus)
	done := make(chan struct{})
	prog := newProgress(req.Log)
	go func() {
		defer close(done)
		prog.run(status)
	}()
	_, serr := c.Solve(ctx, nil, opt, status)
	<-done
	cerr := f.Close()
	if serr != nil {
		if cw.over {
			return Userf(FailLimit, "the build output is larger than %d MiB", limit>>20)
		}
		return b.fail(ctx, parent, name, prog.outOfSpace, serr)
	}
	return cerr
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// plan turns the spec into BuildKit's inputs: frontend attributes and the two
// local directories (the build context and the Dockerfile's directory).
func (b *engine) plan(req Request) (attrs map[string]string, mounts map[string]fsutil.FS, cleanup func(), err error) {
	cleanup = func() {}
	s := req.Spec
	attrs = map[string]string{}
	var ctxDir, dfDir string
	switch s.Type {
	case KindContainer:
		ctxDir = req.SrcDir
		if s.Context != "." {
			ctxDir, err = gitmirror.SafeJoin(req.SrcDir, s.Context)
		}
		if err != nil {
			return nil, nil, cleanup, Userf(FailSource, "the build context %q is not usable: %v", s.Context, err)
		}
		dfPath, derr := gitmirror.SafeJoin(req.SrcDir, s.Dockerfile)
		if derr != nil {
			return nil, nil, cleanup, Userf(FailSource, "the Dockerfile %q is not usable: %v", s.Dockerfile, derr)
		}
		if st, serr := os.Stat(dfPath); serr != nil || !st.Mode().IsRegular() {
			return nil, nil, cleanup, Userf(FailSource, "the Dockerfile %q is not a regular file", s.Dockerfile)
		}
		dfDir = filepath.Dir(dfPath)
		attrs["filename"] = path.Base(s.Dockerfile)
		if s.Target != "" {
			attrs["target"] = s.Target
		}
		keys := make([]string, 0, len(s.Args))
		for k := range s.Args {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			attrs["build-arg:"+k] = s.Args[k]
		}
	case KindStatic:
		text, derr := StaticDockerfile(s)
		if derr != nil {
			return nil, nil, cleanup, derr
		}
		dir, merr := os.MkdirTemp(filepath.Dir(req.OutPath), "df-")
		if merr != nil {
			return nil, nil, cleanup, merr
		}
		cleanup = func() { _ = os.RemoveAll(dir) }
		if werr := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(text), 0o600); werr != nil {
			return nil, nil, cleanup, werr
		}
		ctxDir, dfDir = req.SrcDir, dir
		attrs["filename"], attrs["target"], attrs["build-arg:BASE"] = "Dockerfile", "out", s.Image
	default:
		return nil, nil, cleanup, fmt.Errorf("unknown build type %q", s.Type)
	}
	cfs, err := fsutil.NewFS(ctxDir)
	if err != nil {
		return nil, nil, cleanup, err
	}
	dfs, err := fsutil.NewFS(dfDir)
	if err != nil {
		return nil, nil, cleanup, err
	}
	return attrs, map[string]fsutil.FS{"context": cfs, "dockerfile": dfs}, cleanup, nil
}

// connect waits for BuildKit in the container to answer.
func (b *engine) connect(ctx context.Context, name string) (*bkclient.Client, error) {
	wait := b.bootWait
	if wait <= 0 {
		wait = 90 * time.Second
	}
	deadline := time.Now().Add(wait)
	var last error
	for first := true; first || time.Now().Before(deadline); first = false {
		if running, _, _ := b.state(name); !running {
			return nil, fmt.Errorf("the builder exited before it was ready: %s", b.tail(ctx, name, 8))
		}
		c, err := bkclient.New(ctx, "docker-container://"+name)
		if err == nil {
			// The first answer counts against the boot timeout too, not only the polling between tries.
			pctx, cancel := context.WithTimeout(ctx, min(10*time.Second, max(time.Until(deadline), 500*time.Millisecond)))
			_, err = c.ListWorkers(pctx)
			cancel()
			if err == nil && time.Now().After(deadline) {
				err = fmt.Errorf("it answered after %s", wait)
			}
			if err == nil {
				return c, nil
			}
			_ = c.Close()
		}
		last = err
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("the builder did not become ready: %w", last)
}

// fail decides whether a failure is the user's or ours.
//
// stepNoSpace is true when a step said the disk was full. That is checked first because it is evidence from the
// moment it happened; looking at the disk afterwards depends on what BuildKit has cleaned up by then.
func (b *engine) fail(ctx, parent context.Context, name string, stepNoSpace bool, err error) error {
	if parent.Err() != nil {
		return context.Cause(parent) // cancelled from outside: the worker decides what that means
	}
	if errors.Is(context.Cause(ctx), errTimeout) {
		return Userf(FailTimeout, "the build did not finish within %s", b.cfg.Limits.Timeout.Round(time.Second))
	}
	if name != "" {
		running, _, _ := b.state(name)
		if b.oomed(ctx, name) {
			return Userf(FailOOM, "the build used more than %d MiB of memory (this includes scratch space)", b.cfg.Limits.MemoryBytes>>20)
		}
		if !running {
			return fmt.Errorf("the builder exited during the build: %w", err)
		}
	}
	msg := clipMsg(err.Error())
	switch {
	case errorSaidNoSpace(msg) || (name != "" && isBuildFailure(msg) && (stepNoSpace || b.scratchFull(ctx, name))):
		return &UserError{Failure: FailDisk, Msg: fmt.Sprintf("the build ran out of scratch space (%d MiB)", b.cfg.Limits.DiskBytes>>20), Err: nil}
	case isBuildFailure(msg):
		return &UserError{Failure: FailBuild, Msg: msg}
	}
	return err
}

// isBuildFailure recognizes the messages BuildKit gives for a build that ran
// and failed, as opposed to one that could not run.
func isBuildFailure(msg string) bool {
	for _, m := range []string{
		"did not complete successfully", "failed to solve", "failed to compute cache key", "dockerfile parse error",
		"failed to read dockerfile", "unknown instruction", "failed to parse", "not found", "pull access denied",
		"failed to resolve source metadata", "target stage", "exit code",
	} {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
}

func clipMsg(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 2048 {
		s = s[:2048] + "..."
	}
	return s
}

// progress turns BuildKit's status stream into plain log lines:
//
//	#3 [2/4] RUN npm ci
//	#3 added 120 packages
//	#3 DONE 4.2s
type progress struct {
	log   Sink
	ids   map[string]int
	names map[string]string
	start map[string]time.Time
	done  map[string]bool
	buf   map[string]*bytes.Buffer

	// outOfSpace is set when a step printed, or BuildKit reported, that the disk is full. BuildKit's own error
	// for such a step is only "exit code 1", and by the time the build is classified the step's files may
	// already be gone, so the disk itself can no longer say so reliably.
	outOfSpace bool
}

// Progress is what the status stream said beyond the log lines.
type Progress struct {
	// OutOfSpace is true when a step reported that the disk is full.
	OutOfSpace bool
}

// errorSaidNoSpace is saidNoSpace for BuildKit's error text. For a step that failed, that text quotes the step's
// command ("process \"...\" did not complete successfully: exit code: 1"), which the user wrote, so only what
// follows the quotation counts.
func errorSaidNoSpace(msg string) bool {
	if start := strings.Index(msg, "process \""); start >= 0 {
		if end := strings.Index(msg[start:], "\" did not complete successfully"); end >= 0 {
			msg = msg[:start] + msg[start+end:] // without the quoted command
		}
	}
	return saidNoSpace(msg)
}

// saidNoSpace recognizes the kernel's ENOSPC message as tools print it. A build can print it on purpose; all
// that earns it is the user's own "disk" failure instead of "build", never ours.
func saidNoSpace(s string) bool {
	return strings.Contains(strings.ToLower(s), "no space left on device")
}

func newProgress(log Sink) *progress {
	return &progress{log: log, ids: map[string]int{}, names: map[string]string{}, start: map[string]time.Time{}, done: map[string]bool{}, buf: map[string]*bytes.Buffer{}}
}

func (p *progress) id(digest string) int {
	n, ok := p.ids[digest]
	if !ok {
		n = len(p.ids) + 1
		p.ids[digest] = n
	}
	return n
}

func (p *progress) run(ch <-chan *bkclient.SolveStatus) {
	for st := range ch {
		// Starts, then output, then completions: within one message a step's
		// output belongs between its start and its result.
		for _, v := range st.Vertexes {
			d := v.Digest.String()
			if v.Started != nil && p.start[d].IsZero() {
				p.start[d] = *v.Started
				p.names[d] = v.Name
				p.log.Line("out", fmt.Sprintf("#%d %s", p.id(d), v.Name))
			}
		}
		for _, l := range st.Logs {
			p.output(l)
		}
		for _, v := range st.Vertexes {
			d := v.Digest.String()
			if v.Completed == nil || p.done[d] {
				continue
			}
			p.done[d] = true
			n := p.id(d)
			p.flush(d, n)
			switch {
			case v.Error != "":
				p.outOfSpace = p.outOfSpace || errorSaidNoSpace(v.Error)
				p.log.Line("err", fmt.Sprintf("#%d ERROR: %s", n, clipMsg(v.Error)))
			case v.Cached:
				p.log.Line("out", fmt.Sprintf("#%d CACHED", n))
			default:
				took := ""
				if v.Started != nil {
					took = " " + v.Completed.Sub(*v.Started).Round(100*time.Millisecond).String()
				}
				p.log.Line("out", fmt.Sprintf("#%d DONE%s", n, took))
			}
		}
		for _, w := range st.Warnings {
			p.log.Line("sys", "warning: "+clipMsg(string(w.Short)))
		}
	}
}

func streamName(s int) string {
	if s == 2 {
		return "err"
	}
	return "out"
}

// output splits a chunk of step output into lines, keeping a partial line for
// the next chunk. Each step and stream has its own buffer, so a half line on
// stdout is never glued to stderr output.
func (p *progress) output(l *bkclient.VertexLog) {
	d := l.Vertex.String()
	n := p.id(d)
	key := d + "/" + streamName(int(l.Stream))
	buf := p.buf[key]
	if buf == nil {
		buf = &bytes.Buffer{}
		p.buf[key] = buf
	}
	buf.Write(l.Data)
	for {
		line, err := buf.ReadString('\n')
		if err != nil {
			buf.WriteString(line)
			return
		}
		p.outOfSpace = p.outOfSpace || saidNoSpace(line)
		p.log.Line(streamName(int(l.Stream)), fmt.Sprintf("#%d %s", n, strings.TrimRight(line, "\r\n")))
	}
}

// flush writes what is left of a finished step's partial lines.
func (p *progress) flush(d string, n int) {
	for _, stream := range []string{"out", "err"} {
		if buf := p.buf[d+"/"+stream]; buf != nil && buf.Len() > 0 {
			p.outOfSpace = p.outOfSpace || saidNoSpace(buf.String())
			p.log.Line(stream, fmt.Sprintf("#%d %s", n, strings.TrimRight(buf.String(), "\r\n")))
			buf.Reset()
		}
	}
}

// LogProgress reads BuildKit's status stream until it closes and writes it to
// log as plain lines. It says what else the stream showed.
func LogProgress(ch <-chan *bkclient.SolveStatus, log Sink) Progress {
	p := newProgress(log)
	p.run(ch)
	return Progress{OutOfSpace: p.outOfSpace}
}
