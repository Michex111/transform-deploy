// Package glob implements the watch-pattern language used in transform.yaml.
//
// A watch list is an ordered list of patterns. A file is watched if the LAST
// pattern that matches it is not a negation ("!"). Rules:
//
//   - Paths are repo-root-relative with forward slashes.
//   - "*" and "?" never cross a "/"; "**" matches any number of directories;
//     "[abc]" and "{a,b}" work as in doublestar. Dotfiles are matched like any
//     other file.
//   - A pattern with no "/" (for example "*.md") matches at any depth, like
//     gitignore. A pattern with a "/" anywhere, or a leading "/", is anchored
//     at the repo root.
//   - A pattern that matches a directory also matches everything beneath it, so
//     "services/api" and "services/api/**" are equivalent.
//   - A trailing "/" restricts the pattern to directories.
//   - A leading "!" negates. Write "\!" for a file whose name starts with "!".
package glob

import (
	"errors"
	"fmt"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// MaxPatternLen bounds one pattern.
const MaxPatternLen = 256

type compiled struct {
	raw      string
	negated  bool
	dirOnly  bool
	body     string // doublestar pattern for the path itself
	under    string // doublestar pattern for anything beneath a match
	literal  string // leading literal directory prefix of an anchored pattern, or ""
	anchored bool
}

// Set is a compiled, ordered watch list.
type Set struct {
	pats []compiled
}

// ValidatePattern reports why a single pattern is not acceptable.
func ValidatePattern(p string) error {
	_, err := compile(p)
	return err
}

// Compile compiles patterns in order. It returns the first invalid pattern's error.
func Compile(patterns []string) (*Set, error) {
	s := &Set{pats: make([]compiled, 0, len(patterns))}
	for i, p := range patterns {
		c, err := compile(p)
		if err != nil {
			return nil, fmt.Errorf("pattern %d (%q): %w", i+1, p, err)
		}
		s.pats = append(s.pats, c)
	}
	return s, nil
}

// Len is the number of patterns.
func (s *Set) Len() int { return len(s.pats) }

// Pattern returns the original text of pattern i.
func (s *Set) Pattern(i int) string { return s.pats[i].raw }

// Match reports whether path is watched. idx is the index of the pattern that
// decided it (the last one that matched) when watched, and -1 otherwise.
func (s *Set) Match(path string) (watched bool, idx int) {
	idx = -1
	for i := range s.pats {
		c := &s.pats[i]
		if !c.matches(path) {
			continue
		}
		if c.negated {
			watched, idx = false, -1
		} else {
			watched, idx = true, i
		}
	}
	return watched, idx
}

func (c *compiled) matches(path string) bool {
	// Cheap rejection: an anchored pattern with a literal directory prefix can
	// only match paths inside that prefix.
	if c.literal != "" && path != c.literal && !strings.HasPrefix(path, c.literal+"/") {
		return false
	}
	if !c.dirOnly {
		if ok, _ := doublestar.Match(c.body, path); ok {
			return true
		}
	}
	ok, _ := doublestar.Match(c.under, path)
	return ok
}

func compile(raw string) (compiled, error) {
	c := compiled{raw: raw}
	p := raw
	switch {
	case p == "":
		return c, errors.New("pattern is empty")
	case len(p) > MaxPatternLen:
		return c, fmt.Errorf("pattern is longer than %d characters", MaxPatternLen)
	case strings.TrimSpace(p) != p:
		return c, errors.New("pattern has leading or trailing whitespace")
	case strings.ContainsAny(p, "\x00\n\r\t"):
		return c, errors.New("pattern contains a control character")
	}

	switch {
	case strings.HasPrefix(p, `\!`):
		p = p[1:] // literal "!"
	case strings.HasPrefix(p, "!"):
		c.negated = true
		p = p[1:]
	}
	if strings.Contains(p, `\`) {
		return c, errors.New(`backslash escapes are not supported (except a leading \!)`)
	}

	if strings.HasPrefix(p, "/") {
		c.anchored = true
		p = strings.TrimLeft(p, "/")
	}
	if strings.HasSuffix(p, "/") {
		c.dirOnly = true
		p = strings.TrimRight(p, "/")
	}
	if p == "" {
		return c, errors.New("pattern has no path")
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "":
			return c, errors.New(`pattern has an empty path segment ("//")`)
		case ".", "..":
			return c, fmt.Errorf("pattern has a %q segment; patterns are relative to the repository root", seg)
		}
	}
	if strings.Contains(p, "/") {
		c.anchored = true
	}
	if !c.anchored {
		p = "**/" + p
	}
	if !doublestar.ValidatePattern(p) {
		return c, errors.New("invalid pattern syntax")
	}

	c.body = p
	c.under = p + "/**/*"
	if c.anchored {
		c.literal = literalPrefix(p)
	}
	return c, nil
}

// literalPrefix is the leading run of whole path segments with no wildcard.
func literalPrefix(p string) string {
	var lit []string
	for _, seg := range strings.Split(p, "/") {
		if strings.ContainsAny(seg, "*?[{") {
			break
		}
		lit = append(lit, seg)
	}
	return strings.Join(lit, "/")
}
