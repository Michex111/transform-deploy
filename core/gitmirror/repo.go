package gitmirror

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Limits that stop a huge repository from exhausting memory.
const (
	MaxTreeEntries = 1_000_000
	MaxChanges     = 200_000
)

var (
	// ErrNotFound means a commit or path does not exist.
	ErrNotFound = errors.New("not found")
	// ErrTooLarge means a result exceeded a safety limit.
	ErrTooLarge = errors.New("too large")
)

// Error is a failed git invocation.
type Error struct {
	Cmd    string // subcommand, for example "ls-tree"
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("git %s: %v", e.Cmd, e.Err)
	}
	return fmt.Sprintf("git %s: %v: %s", e.Cmd, e.Err, e.Stderr)
}

func (e *Error) Unwrap() error { return e.Err }

// Entry is one file in a tree. Mode is the git mode ("100644", "100755",
// "120000" symlink, "160000" submodule). For a submodule OID is the commit it
// points at.
type Entry struct {
	Path string
	Mode string
	OID  string
}

// Change is one path that differs between two commits. Renames are not
// detected, so a move is a deletion plus an addition.
type Change struct {
	Status byte // 'A' added, 'M' modified, 'D' deleted, 'T' type changed
	Path   string
}

// Repo reads from one git repository (bare or a checkout).
type Repo struct {
	dir    string
	gitBin string
	cfg    []string // extra `-c k=v` arguments
	token  string
}

// Option customises Open.
type Option func(*Repo)

// WithGitBin uses a specific git executable.
func WithGitBin(bin string) Option { return func(r *Repo) { r.gitBin = bin } }

// Open returns a reader for the repository at dir.
func Open(dir string, opts ...Option) *Repo {
	r := &Repo{dir: dir, gitBin: "git"}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Dir is the repository directory.
func (r *Repo) Dir() string { return r.dir }

var (
	emptyHomeOnce sync.Once
	emptyHome     string
)

// home is an empty directory so git finds no global config.
func home() string {
	emptyHomeOnce.Do(func() {
		d, err := os.MkdirTemp("", "cp-git-home-")
		if err != nil {
			d = os.TempDir()
		}
		emptyHome = d
	})
	return emptyHome
}

func (r *Repo) environ(lazy bool) []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home(),
		"XDG_CONFIG_HOME=" + home(),
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=/bin/false",
		"GIT_OPTIONAL_LOCKS=0",
	}
	if !lazy {
		env = append(env, "GIT_NO_LAZY_FETCH=1") // git >= 2.44; older gits ignore it
	}
	if r.token != "" {
		env = append(env, "CP_GIT_TOKEN="+r.token)
	}
	return env
}

func (r *Repo) command(ctx context.Context, lazy bool, args ...string) *exec.Cmd {
	full := []string{
		"-C", r.dir,
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.fsmonitor=false",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
	}
	full = append(full, r.cfg...)
	full = append(full, args...)
	// G204: the executable is fixed by the caller and every revision and path argument is
	// validated (checkRev, Show, Mirror.Open) before it reaches here.
	cmd := exec.CommandContext(ctx, r.gitBin, full...) //nolint:gosec
	cmd.Env = r.environ(lazy)
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// run executes git and returns its stdout.
func (r *Repo) run(ctx context.Context, lazy bool, args ...string) ([]byte, error) {
	cmd := r.command(ctx, lazy, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, wrap(args[0], err, stderr.String())
	}
	return out, nil
}

func wrap(sub string, err error, stderr string) error {
	stderr = strings.TrimSpace(stderr)
	if len(stderr) > 2048 {
		stderr = stderr[:2048] + "..."
	}
	return &Error{Cmd: sub, Stderr: stderr, Err: err}
}

var reRev = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@^~{}+-]*$`)

func checkRev(rev string) error {
	if !reRev.MatchString(rev) || strings.Contains(rev, "..") || len(rev) > 256 {
		return fmt.Errorf("invalid revision %q", rev)
	}
	return nil
}

// ResolveCommit returns the full commit id for rev (a sha, branch, tag or HEAD).
// It returns ErrNotFound if the commit is not in the repository.
func (r *Repo) ResolveCommit(ctx context.Context, rev string) (string, error) {
	return r.resolve(ctx, false, rev)
}

func (r *Repo) resolve(ctx context.Context, lazy bool, rev string) (string, error) {
	if err := checkRev(rev); err != nil {
		return "", err
	}
	out, err := r.run(ctx, lazy, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) && ge.Stderr == "" {
			return "", fmt.Errorf("%w: commit %s", ErrNotFound, rev)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Toplevel is the root directory of the working tree that contains the repository's directory.
func (r *Repo) Toplevel(ctx context.Context) (string, error) {
	out, err := r.run(ctx, false, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// HasCommit reports whether the commit exists locally.
func (r *Repo) HasCommit(ctx context.Context, rev string) bool {
	_, err := r.ResolveCommit(ctx, rev)
	return err == nil
}

// ListTree lists every file at rev, with its mode and blob id. It reads only
// tree objects, so it works on a blobless mirror. Order is git's.
func (r *Repo) ListTree(ctx context.Context, rev string) ([]Entry, error) {
	sha, err := r.ResolveCommit(ctx, rev)
	if err != nil {
		return nil, err
	}
	cmd := r.command(ctx, false, "ls-tree", "-r", "-z", "--full-tree", sha)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, wrap("ls-tree", err, "")
	}
	var entries []Entry
	br := bufio.NewReaderSize(stdout, 1<<20)
	var parseErr error
	for {
		rec, err := br.ReadString(0)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				parseErr = err
			}
			break
		}
		rec = rec[:len(rec)-1]
		// "<mode> SP <type> SP <oid> TAB <path>"
		mode, oid, path, ok := parseTreeLine(rec)
		if !ok {
			parseErr = fmt.Errorf("unexpected ls-tree line %q", rec)
			break
		}
		if len(entries) >= MaxTreeEntries {
			parseErr = fmt.Errorf("%w: more than %d files", ErrTooLarge, MaxTreeEntries)
			break
		}
		entries = append(entries, Entry{Path: path, Mode: mode, OID: oid})
	}
	if parseErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, parseErr
	}
	if err := cmd.Wait(); err != nil {
		return nil, wrap("ls-tree", err, stderr.String())
	}
	return entries, nil
}

// DiffNames lists the paths that differ between two commits, without rename
// detection (a move shows as a deletion and an addition).
func (r *Repo) DiffNames(ctx context.Context, base, head string) ([]Change, error) {
	b, err := r.ResolveCommit(ctx, base)
	if err != nil {
		return nil, err
	}
	h, err := r.ResolveCommit(ctx, head)
	if err != nil {
		return nil, err
	}
	out, err := r.run(ctx, false, "diff-tree", "-r", "-z", "--no-renames", "--name-status", b, h)
	if err != nil {
		return nil, err
	}
	fields := bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0})
	var changes []Change
	for i := 0; i+1 < len(fields); i += 2 {
		if len(fields[i]) == 0 {
			continue
		}
		if len(changes) >= MaxChanges {
			return nil, fmt.Errorf("%w: more than %d changed files", ErrTooLarge, MaxChanges)
		}
		changes = append(changes, Change{Status: fields[i][0], Path: string(fields[i+1])})
	}
	return changes, nil
}

// Show returns the contents of a regular file at rev. It fails with
// ErrNotFound if the path does not exist, and refuses symlinks, submodules and
// files larger than max bytes. In a blobless mirror this fetches the one blob.
func (r *Repo) Show(ctx context.Context, rev, path string, max int64) ([]byte, error) {
	sha, err := r.ResolveCommit(ctx, rev)
	if err != nil {
		return nil, err
	}
	if path == "" || strings.HasPrefix(path, "-") || strings.ContainsRune(path, 0) {
		return nil, fmt.Errorf("invalid path %q", path)
	}
	out, err := r.run(ctx, false, "ls-tree", "-z", "--full-tree", sha, "--", path)
	if err != nil {
		return nil, err
	}
	rec := strings.TrimSuffix(string(out), "\x00")
	if rec == "" {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotFound, path, rev)
	}
	mode, oid, found, ok := parseTreeLine(rec)
	if !ok || found != path {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotFound, path, rev)
	}
	if mode != "100644" && mode != "100755" {
		return nil, fmt.Errorf("%s at %s is not a regular file (mode %s)", path, rev, mode)
	}

	cmd := r.command(ctx, true, "cat-file", "blob", oid)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, wrap("cat-file", err, "")
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, max+1))
	if int64(len(data)) > max {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrTooLarge, path, max)
	}
	if err := cmd.Wait(); err != nil {
		return nil, wrap("cat-file", err, stderr.String())
	}
	if readErr != nil {
		return nil, readErr
	}
	return data, nil
}

// parseTreeLine splits "<mode> SP <type> SP <oid> TAB <path>".
func parseTreeLine(rec string) (mode, oid, path string, ok bool) {
	tab := strings.IndexByte(rec, '\t')
	if tab < 0 {
		return "", "", "", false
	}
	meta := strings.Split(rec[:tab], " ")
	if len(meta) != 3 {
		return "", "", "", false
	}
	return meta[0], meta[2], rec[tab+1:], true
}
