package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"transform-deploy/cli/internal/apiclient"
)

// Link ties a repository checkout to a project on a control plane. It is kept inside .git, so it is
// never committed and each clone (or worktree) is linked on its own.
type Link struct {
	Server    string `json:"server"`
	Org       string `json:"org"`
	ProjectID string `json:"project_id"`
	FullName  string `json:"full_name"`
}

const linkFile = "transform-link.json"

func (e *Env) git(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", e.Dir}, args...)...) //nolint:noctx,gosec // short local git calls with fixed arguments
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (e *Env) linkPath() (string, error) {
	p, err := e.git("rev-parse", "--git-path", linkFile)
	if err != nil || p == "" {
		return "", errors.New("this is not a git repository")
	}
	if !filepath.IsAbs(p) { // relative to the directory git ran in; older versions cannot print it absolute
		p = filepath.Join(e.Dir, p)
	}
	return p, nil
}

// loadLink reads the link; it is nil (and no error) when the repository has none.
func (e *Env) loadLink() (*Link, error) {
	p, err := e.linkPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p) //nolint:gosec // the path comes from git for this repository
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil //nolint:nilnil // "no link" is not an error
	}
	if err != nil {
		return nil, err
	}
	var l Link
	if err := json.Unmarshal(b, &l); err != nil || l.ProjectID == "" || l.Org == "" || l.Server == "" {
		return nil, fmt.Errorf("%s is damaged; run transform link again", p)
	}
	return &l, nil
}

func (e *Env) saveLink(l *Link) error {
	p, err := e.linkPath()
	if err != nil {
		return err
	}
	b, _ := json.MarshalIndent(l, "", "  ")
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	return os.WriteFile(p, append(b, '\n'), 0o600)
}

// repoFromRemote works out owner/repo from a git remote URL (https, ssh or scp-style GitHub URLs).
func repoFromRemote(u string) (string, bool) {
	u = strings.TrimSpace(u)
	u = strings.TrimSuffix(u, "/")
	u = strings.TrimSuffix(u, ".git")
	var path string
	switch {
	case strings.Contains(u, "://"):
		i := strings.Index(u, "://")
		rest := u[i+3:]
		j := strings.Index(rest, "/")
		if j < 0 {
			return "", false
		}
		path = rest[j+1:]
	case strings.Contains(u, ":"):
		path = u[strings.Index(u, ":")+1:]
	default:
		return "", false
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	return parts[0] + "/" + parts[1], true
}

var errNoProject = errors.New("no such project")

// findProject looks a project up by owner/repo in the organization.
func (s *session) findProject(ctx context.Context, fullName string) (*Project, error) {
	cursor := ""
	for range 50 {
		var page struct {
			Items      []Project `json:"items"`
			NextCursor *string   `json:"next_cursor"`
		}
		path := apiclient.Path("/api/v1/orgs/%s/projects?limit=100", s.org)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		if err := s.api.Do(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		for i := range page.Items {
			if strings.EqualFold(page.Items[i].FullName, fullName) {
				return &page.Items[i], nil
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		cursor = *page.NextCursor
	}
	return nil, fmt.Errorf("%w: %s is not connected to %s; connect it in the dashboard first", errNoProject, fullName, s.org)
}
