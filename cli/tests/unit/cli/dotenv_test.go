package cli_test

import (
	"reflect"
	"strings"
	"testing"

	"transform-deploy/cli/internal/cli"
)

func parse(t *testing.T, src string) map[string]string {
	t.Helper()
	vars, _, err := cli.ParseDotenv(src)
	if err != nil {
		t.Fatalf("%q: %v", src, err)
	}
	out := map[string]string{}
	for _, v := range vars {
		out[v.Key] = v.Value
	}
	return out
}

func TestADotenvFileIsReadTheWayOtherToolsReadIt(t *testing.T) {
	src := "# a comment\n\nPLAIN=value\nexport EXPORTED=yes\nSPACED = padded value  \nEMPTY=\nQUOTED=\"two words\"\nSINGLE='$HOME stays \\n literal'\n" +
		"ESCAPES=\"a\\tb\\nc \\\"q\\\" \\\\ \\$X \\z\"\nURL=postgres://u:p@h/db?x=1#frag\nTRAILING=abc # a comment\nHASH=abc#notacomment\nONLYCOMMENT= # nothing\n" +
		"AFTERQUOTE=\"v\" # note\nMULTI=\"line one\nline two\"\nMULTI_SINGLE='a\n b'\nLAST=1"
	got := parse(t, src)
	want := map[string]string{
		"PLAIN": "value", "EXPORTED": "yes", "SPACED": "padded value", "EMPTY": "", "QUOTED": "two words", "SINGLE": `$HOME stays \n literal`,
		"ESCAPES": "a\tb\nc \"q\" \\ $X \\z", "URL": "postgres://u:p@h/db?x=1#frag", "TRAILING": "abc", "HASH": "abc#notacomment", "ONLYCOMMENT": "",
		"AFTERQUOTE": "v", "MULTI": "line one\nline two", "MULTI_SINGLE": "a\n b", "LAST": "1",
	}
	if !reflect.DeepEqual(got, want) {
		for k := range want {
			if got[k] != want[k] {
				t.Errorf("%s: got %q, want %q", k, got[k], want[k])
			}
		}
		t.Fatalf("%v", got)
	}
}

func TestDotenvKeepsOrderTakesTheLastOfARepeatedKeyAndSaysSo(t *testing.T) {
	vars, warnings, err := cli.ParseDotenv("B=1\r\nA=2\r\nB=3\r\n")
	if err != nil || len(vars) != 2 || vars[0].Key != "B" || vars[0].Value != "3" || vars[1].Key != "A" {
		t.Fatalf("%+v %v", vars, err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "line 1 and again on line 3") {
		t.Fatalf("%v", warnings)
	}
	if vars, _, _ := cli.ParseDotenv("\xef\xbb\xbfFIRST=1\n"); len(vars) != 1 || vars[0].Key != "FIRST" {
		t.Fatalf("a byte order mark broke the first key: %+v", vars)
	}
	if vars, _, err := cli.ParseDotenv("export=1\nexportX=2\n"); err != nil || len(vars) != 2 {
		t.Fatalf("a variable called export: %+v %v", vars, err)
	}
}

func TestDotenvProblemsAreReportedWithTheirLine(t *testing.T) {
	long := "BIG=" + strings.Repeat("x", 4097)
	for src, want := range map[string]string{
		"A=1\nnot a pair\n":     "line 2: expected KEY=VALUE",
		"A=1\n9LIVES=x\n":       "line 2",
		"BAD KEY=1\n":           "line 1",
		"=value\n":              "line 1",
		"Q=\"never closed\nX=1": "line 1: the quoted value of Q is never closed",
		"Q='never closed\n":     "never closed",
		"Q=\"a\" extra\n":       "line 1: text after the closing quote of Q",
		long + "\n":             "line 1: the value of BIG is longer than 4096",
		"A=1\x00\n":             "NUL",
	} {
		_, _, err := cli.ParseDotenv(src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want it to say %q", src, err, want)
		}
	}
}
