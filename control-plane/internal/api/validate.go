package api

import (
	"path"
	"strings"
	"unicode/utf8"
)

// validConfigPath accepts only a clean path inside the repository: it is joined
// to a checkout and read at the pushed commit, so it must not climb out or name git internals.
func validConfigPath(p string) bool {
	if p == "" || len(p) > 200 || !utf8.ValidString(p) || p != path.Clean(p) || path.IsAbs(p) || strings.ContainsAny(p, "\\\x00") {
		return false
	}
	for _, c := range strings.Split(p, "/") {
		if c == ".." || c == "." || strings.EqualFold(c, ".git") {
			return false
		}
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// validBranch is a conservative subset of git's check-ref-format rules, so a
// stored branch name can be put in a refspec and compared with pushed refs safely.
func validBranch(b string) bool {
	if b == "" || len(b) > 200 || !utf8.ValidString(b) || b == "@" || strings.HasPrefix(b, "-") ||
		strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock") ||
		strings.Contains(b, "..") || strings.Contains(b, "//") || strings.Contains(b, "@{") {
		return false
	}
	for _, r := range b {
		if r < 0x21 || r == 0x7f || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	for _, c := range strings.Split(b, "/") {
		if strings.HasPrefix(c, ".") || strings.HasSuffix(c, ".lock") {
			return false
		}
	}
	return true
}
