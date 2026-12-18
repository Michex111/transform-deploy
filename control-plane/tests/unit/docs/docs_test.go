// Package docs_test keeps the operator documents from naming settings that do not exist.
package docs_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	setting = regexp.MustCompile(`\bCP_[A-Z][A-Z0-9_]*[A-Z0-9]\b`)
	// rate settings are built from a prefix and _PER_MIN or _BURST.
	suffixed = regexp.MustCompile(`_(PER_MIN|BURST)$`)
)

func configSource(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	err := filepath.Walk("../../../internal/config", func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") {
			return err
		}
		b, err := os.ReadFile(p)
		all.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}

func TestEverySettingTheOperatorDocumentsExists(t *testing.T) {
	src := configSource(t)
	for _, doc := range []string{"../../../docs/runbook.md", "../../../docs/threat-model.md", "../../../README.md"} {
		b, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, name := range setting.FindAllString(string(b), -1) {
			if seen[name] {
				continue
			}
			seen[name] = true
			base := suffixed.ReplaceAllString(name, "")
			if !strings.Contains(src, `"`+name+`"`) && !strings.Contains(src, `"`+base+`"`) {
				t.Errorf("%s names %s, which internal/config does not read", filepath.Base(doc), name)
			}
		}
	}
}
