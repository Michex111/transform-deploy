package pipeline

import (
	"strings"
	"unicode"
)

// mdCell makes arbitrary text safe inside one cell of a markdown table. Repository
// paths and spec text come from users, so they must not be able to break the
// table, inject links or raw HTML, or add lines to the check run.
func mdCell(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '|':
			b.WriteString("&#124;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '`':
			b.WriteString("'")
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r):
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// mdCode renders s as inline code inside a table cell.
func mdCode(s string) string { return "`" + mdCell(s) + "`" }

// clipRunes shortens s to at most n runes, marking the cut.
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
