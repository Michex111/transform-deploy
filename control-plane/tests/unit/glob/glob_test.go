package glob_test

import (
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/glob"
)

func compile(t *testing.T, patterns ...string) *glob.Set {
	t.Helper()
	s, err := glob.Compile(patterns)
	if err != nil {
		t.Fatalf("compile %q: %v", patterns, err)
	}
	return s
}

type tc struct {
	path  string
	want  bool
	owner int // expected deciding pattern index when want, else -1
}

func check(t *testing.T, patterns []string, cases []tc) {
	t.Helper()
	s := compile(t, patterns...)
	for _, c := range cases {
		got, idx := s.Match(c.path)
		if got != c.want {
			t.Errorf("patterns %q path %q: watched=%v, want %v", patterns, c.path, got, c.want)
			continue
		}
		wantIdx := c.owner
		if !c.want {
			wantIdx = -1
		}
		if idx != wantIdx {
			t.Errorf("patterns %q path %q: deciding pattern=%d, want %d", patterns, c.path, idx, wantIdx)
		}
	}
}

func TestDirectoryPatternsCoverEverythingBeneath(t *testing.T) {
	for _, pat := range []string{"services/api", "services/api/", "services/api/**", "/services/api"} {
		check(t, []string{pat}, []tc{
			{"services/api/main.go", true, 0},
			{"services/api/deep/er/file.txt", true, 0},
			{"services/api/.env.example", true, 0}, // dotfiles are ordinary files
			{"services/apix/main.go", false, 0},
			{"services/worker/main.go", false, 0},
			{"main.go", false, 0},
		})
	}
}

func TestDoubleStarSemantics(t *testing.T) {
	check(t, []string{"packages/*/src/**"}, []tc{
		{"packages/ui/src/a.ts", true, 0},
		{"packages/ui/src/x/y/z.ts", true, 0},
		{"packages/ui/lib/a.ts", false, 0},
		{"packages/src/a.ts", false, 0},     // "*" is exactly one directory
		{"packages/a/b/src/a.ts", false, 0}, // and does not cross "/"
	})
	check(t, []string{"**/Dockerfile"}, []tc{
		{"Dockerfile", true, 0},
		{"a/b/Dockerfile", true, 0},
		{"a/Dockerfile.dev", false, 0},
	})
}

func TestSlashlessPatternMatchesAtAnyDepth(t *testing.T) {
	check(t, []string{"*.md"}, []tc{
		{"README.md", true, 0},
		{"docs/a/b.md", true, 0},
		{"docs/a/b.mdx", false, 0},
	})
	// A leading slash anchors it to the root.
	check(t, []string{"/*.md"}, []tc{
		{"README.md", true, 0},
		{"docs/a.md", false, 0},
	})
	// A slash anywhere anchors it too.
	check(t, []string{"docs/*.md"}, []tc{
		{"docs/a.md", true, 0},
		{"x/docs/a.md", false, 0},
		{"docs/sub/a.md", false, 0},
	})
}

func TestLastMatchWins(t *testing.T) {
	pats := []string{"services/api/**", "!**/*.md", "services/api/CHANGELOG.md"}
	check(t, pats, []tc{
		{"services/api/main.go", true, 0},
		{"services/api/README.md", false, 0},   // excluded by the negation
		{"services/api/CHANGELOG.md", true, 2}, // re-included by a later pattern
		{"docs/guide.md", false, 0},
	})
	// Order matters: the same patterns reversed give a different answer.
	check(t, []string{"!**/*.md", "services/api/**"}, []tc{
		{"services/api/README.md", true, 1},
	})
}

func TestLeadingNegationAloneWatchesNothing(t *testing.T) {
	check(t, []string{"!docs/**"}, []tc{
		{"docs/a.md", false, 0},
		{"main.go", false, 0},
	})
}

func TestDirectoryOnlyPattern(t *testing.T) {
	// "build/" matches what is inside a directory called build, not a file named build.
	check(t, []string{"build/"}, []tc{
		{"build/out.js", true, 0},
		{"a/build/out.js", true, 0},
		{"build", false, 0},
		{"rebuild/out.js", false, 0},
	})
}

func TestBraceAndClassSyntax(t *testing.T) {
	check(t, []string{"apps/{web,admin}/**", "scripts/[a-c]*.sh"}, []tc{
		{"apps/web/index.html", true, 0},
		{"apps/admin/x", true, 0},
		{"apps/api/x", false, 0},
		{"scripts/build.sh", true, 1},
		{"scripts/deploy.sh", false, 0},
	})
}

func TestEscapedLeadingBangIsLiteral(t *testing.T) {
	check(t, []string{`\!important.txt`}, []tc{
		{"!important.txt", true, 0},
		{"important.txt", false, 0},
	})
}

func TestMatchAllPattern(t *testing.T) {
	check(t, []string{"**"}, []tc{{"a", true, 0}, {"a/b/c", true, 0}, {".github/workflows/ci.yml", true, 0}})
}

func TestUnusualFileNames(t *testing.T) {
	check(t, []string{"assets/**"}, []tc{
		{"assets/with space.png", true, 0},
		{"assets/ünïcode/日本語.txt", true, 0},
		{"assets/[brackets].txt", true, 0},
	})
}

func TestInvalidPatterns(t *testing.T) {
	cases := map[string]string{
		"":                       "empty",
		"  docs/**":              "whitespace",
		"docs/** ":               "whitespace",
		"!":                      "no path",
		"/":                      "no path",
		"../secrets/**":          "..",
		"a/./b":                  `"."`,
		"a//b":                   "empty path segment",
		`a\b`:                    "backslash",
		"a/[b":                   "syntax",
		"a/{b":                   "syntax",
		"a\x00b":                 "control",
		strings.Repeat("a", 300): "longer than",
	}
	for pat, want := range cases {
		err := glob.ValidatePattern(pat)
		if err == nil {
			t.Errorf("%q: accepted, want an error mentioning %q", pat, want)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q: error %q does not mention %q", pat, err, want)
		}
	}
}

func TestCompileNamesTheBadPattern(t *testing.T) {
	_, err := glob.Compile([]string{"ok/**", "bad/[x"})
	if err == nil || !strings.Contains(err.Error(), "pattern 2") || !strings.Contains(err.Error(), "bad/[x") {
		t.Fatalf("error = %v", err)
	}
}
