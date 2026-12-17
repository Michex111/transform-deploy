package gitmirror

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Mirror manages a directory of blobless bare mirrors, one per repository.
type Mirror struct {
	// Root holds the mirrors. It is created on first use.
	Root string
	// GitBin is the git executable; empty means "git".
	GitBin string
	// AllowFileProtocol permits file:// and plain-path remotes. Production
	// leaves it false so a crafted clone URL cannot read local files; tests set it.
	AllowFileProtocol bool
	// AllowInsecureHTTP permits http:// remotes. Production leaves it false so a
	// token is never sent unencrypted; tests use it with a local git server.
	AllowInsecureHTTP bool

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// Auth carries a short-lived token used to fetch from a private repository.
type Auth struct {
	// Token is used as the password for user x-access-token (GitHub App
	// installation tokens). Empty means anonymous.
	Token string
}

var (
	reKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*)*$`)
	reSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)

// Open makes sure the mirror for key exists and holds every commit in shas,
// fetching only what is missing, and returns a reader for it. key identifies
// the repository (for example "github/12345" with the numeric repository id,
// which survives renames). cloneURL must be https.
//
// Fetched commits are pinned under refs/cp/<sha> so git never prunes them.
func (m *Mirror) Open(ctx context.Context, key, cloneURL string, auth Auth, shas ...string) (*Repo, error) {
	if !reKey.MatchString(key) || len(key) > 200 {
		return nil, fmt.Errorf("invalid mirror key %q", key)
	}
	if err := m.checkURL(cloneURL); err != nil {
		return nil, err
	}
	for _, s := range shas {
		if !reSHA.MatchString(s) {
			return nil, fmt.Errorf("%q is not a full commit id", s)
		}
	}
	if m.Root == "" {
		return nil, errors.New("mirror root is not set")
	}

	sum := sha256.Sum256([]byte(key))
	dir := filepath.Join(m.Root, hex.EncodeToString(sum[:16])+".git")
	unlock := m.lock(dir)
	defer unlock()

	bin := m.GitBin
	if bin == "" {
		bin = "git"
	}
	repo := &Repo{dir: dir, gitBin: bin, token: auth.Token, cfg: m.transportConfig(auth)}

	if _, err := os.Stat(filepath.Join(dir, "HEAD")); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(m.Root, 0o700); err != nil {
			return nil, err
		}
		boot := &Repo{dir: m.Root, gitBin: bin}
		if _, err := boot.run(ctx, false, "init", "--bare", "--quiet", dir); err != nil {
			return nil, err
		}
		for _, kv := range [][2]string{
			{"core.repositoryformatversion", "1"},
			{"extensions.partialclone", "origin"},
			{"remote.origin.promisor", "true"},
			{"remote.origin.partialclonefilter", "blob:none"},
		} {
			if _, err := repo.run(ctx, false, "config", kv[0], kv[1]); err != nil {
				return nil, err
			}
		}
	} else if err != nil {
		return nil, err
	}
	// The URL is set every time so a renamed or moved repository follows.
	if _, err := repo.run(ctx, false, "config", "remote.origin.url", cloneURL); err != nil {
		return nil, err
	}

	var missing []string
	for _, s := range shas {
		if !repo.HasCommit(ctx, s) {
			missing = append(missing, s)
		}
	}
	if len(missing) > 0 {
		args := []string{"fetch", "--quiet", "--no-tags", "--filter=blob:none", "origin"}
		for _, s := range missing {
			args = append(args, "+"+s+":refs/cp/"+s)
		}
		if _, err := repo.run(ctx, true, args...); err != nil {
			var ge *Error
			if errors.As(err, &ge) && remoteLacksObject(ge.Stderr) {
				return nil, fmt.Errorf("%w: the remote does not have %s", ErrNotFound, strings.Join(missing, ", "))
			}
			return nil, err
		}
		for _, s := range missing {
			if !repo.HasCommit(ctx, s) {
				return nil, fmt.Errorf("%w: commit %s is not on the remote", ErrNotFound, s)
			}
		}
	}
	return repo, nil
}

// remoteLacksObject recognises git's messages for "no such commit on the server".
func remoteLacksObject(stderr string) bool {
	for _, marker := range []string{"not our ref", "couldn't find remote ref", "unadvertised object", "did not match any"} {
		if strings.Contains(stderr, marker) {
			return true
		}
	}
	return false
}

func (m *Mirror) checkURL(raw string) error {
	if raw == "" || strings.HasPrefix(raw, "-") || strings.ContainsAny(raw, " \t\r\n\x00") {
		return fmt.Errorf("invalid clone URL %q", raw)
	}
	u, err := url.Parse(raw)
	if err == nil && u.Host != "" && u.User == nil &&
		(u.Scheme == "https" || (u.Scheme == "http" && m.AllowInsecureHTTP)) {
		return nil
	}
	if m.AllowFileProtocol && (strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "file://")) {
		return nil
	}
	return fmt.Errorf("clone URL must be https without embedded credentials: %q", redactURL(raw))
}

// redactURL drops any userinfo so a mistake in a URL never reaches logs.
func redactURL(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		u.User = url.User("redacted")
		return u.String()
	}
	return raw
}

// transportConfig restricts which protocols git may use and wires up the credential helper.
func (m *Mirror) transportConfig(auth Auth) []string {
	cfg := []string{
		"-c", "protocol.allow=never",
		"-c", "protocol.https.allow=always",
		"-c", "http.followRedirects=initial",
	}
	if m.AllowFileProtocol {
		cfg = append(cfg, "-c", "protocol.file.allow=always")
	}
	if m.AllowInsecureHTTP {
		cfg = append(cfg, "-c", "protocol.http.allow=always")
	}
	if auth.Token != "" {
		// The helper reads the token from the environment, so it is never in argv.
		cfg = append(cfg,
			"-c", "credential.helper=",
			"-c", `credential.helper=!f() { echo username=x-access-token; echo "password=$CP_GIT_TOKEN"; }; f`,
		)
	}
	return cfg
}

func (m *Mirror) lock(dir string) func() {
	m.mu.Lock()
	if m.locks == nil {
		m.locks = map[string]*sync.Mutex{}
	}
	l, ok := m.locks[dir]
	if !ok {
		l = &sync.Mutex{}
		m.locks[dir] = l
	}
	m.mu.Unlock()
	l.Lock()
	return l.Unlock
}
