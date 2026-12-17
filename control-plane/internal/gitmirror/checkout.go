package gitmirror

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Checkout fetches one commit, with no history, and writes its files into dest,
// which must be an empty directory. It is what a build runs on, so the result is
// plain files: there is no .git directory (history, remote URL and credentials
// stay out of the build context) and git never runs anything from the repository
// (hooks, filters and submodules are off).
//
// maxBytes above zero fails with ErrTooLarge when the files add up to more.
func (m *Mirror) Checkout(ctx context.Context, cloneURL string, auth Auth, sha, dest string, maxBytes int64) error {
	if err := m.checkURL(cloneURL); err != nil {
		return err
	}
	if !reSHA.MatchString(sha) {
		return fmt.Errorf("%q is not a full commit id", sha)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("checkout destination %s is not empty", dest)
	}
	bin := m.GitBin
	if bin == "" {
		bin = "git"
	}
	// The repository's own data lives beside the work tree, so it never ends up in it.
	gitDir, err := os.MkdirTemp("", "cp-checkout-git-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(gitDir) }()

	repo := &Repo{dir: dest, gitBin: bin, token: auth.Token, cfg: m.transportConfig(auth)}
	boot := &Repo{dir: dest, gitBin: bin}
	if _, err := boot.run(ctx, false, "init", "--quiet", "--separate-git-dir="+filepath.Join(gitDir, "g"), "."); err != nil {
		return err
	}
	if _, err := repo.run(ctx, true, "-c", "advice.detachedHead=false",
		"fetch", "--quiet", "--no-tags", "--depth=1", "--no-recurse-submodules", cloneURL, "+"+sha+":refs/cp/head"); err != nil {
		var ge *Error
		if errors.As(err, &ge) && remoteLacksObject(ge.Stderr) {
			return fmt.Errorf("%w: the remote does not have %s", ErrNotFound, sha)
		}
		return err
	}
	if _, err := repo.run(ctx, true, "-c", "advice.detachedHead=false", "-c", "core.autocrlf=false",
		"-c", "core.symlinks=true", "-c", "filter.lfs.smudge=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false",
		"checkout", "--quiet", "--detach", "--force", "--no-recurse-submodules", sha); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dest, ".git")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	if maxBytes > 0 {
		var total int64
		err := filepath.WalkDir(dest, func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				info, err := d.Info()
				if err != nil {
					return err
				}
				total += info.Size()
				if total > maxBytes {
					return ErrTooLarge
				}
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				return fmt.Errorf("%w: more than %d MiB", ErrTooLarge, maxBytes>>20)
			}
			return err
		}
	}
	return nil
}

// SafeJoin joins a repository-relative path onto root and returns it only when
// every component exists as a real directory or regular file inside root: no
// symlinks anywhere on the way, so a repository cannot point a build input
// (such as the Dockerfile) at a file elsewhere on the machine.
func SafeJoin(root, rel string) (string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return "", fmt.Errorf("invalid path %q", rel)
	}
	cur := root
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("invalid path %q", rel)
		}
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a symbolic link", rel)
		}
	}
	return cur, nil
}
