package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
)

func printJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// table prints aligned columns; the header is skipped when empty.
func table(w io.Writer, header []string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if len(header) > 0 {
		_, _ = fmt.Fprintln(tw, strings.Join(header, "\t"))
	}
	for _, r := range rows {
		_, _ = fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	_ = tw.Flush()
}

// ago says how long before now t was, roughly ("12s ago", "3h ago").
func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < 0:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// oneLine shortens text to a single line for a table cell.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(clean(s)), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Terminal escape sequences: CSI (ESC [ ... final byte), OSC and the string sequences (ESC ] ... BEL or
// ESC \), and any other two-byte ESC sequence. The 8-bit C1 forms are removed as control characters.
var reEscapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b[\]PX^_][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[ -~]?`)

// clean removes what could drive a terminal from text that came from somewhere else (a build log,
// a container's output, an error message): escape sequences and other control characters. Newlines
// and tabs stay.
func clean(s string) string {
	s = reEscapes.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r':
			return -1
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// resolveDuration turns what a person types for "since" and "until" into a time: a span back from
// now ("90s", "30m", "2h", "3d"), an RFC 3339 time, or a unix time in seconds.
func resolveDuration(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, errors.New("no time given")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 1e9 {
		return time.Unix(n, 0), nil
	}
	span := s
	var day time.Duration
	if rest, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(rest, 64)
		if err != nil || n < 0 {
			return time.Time{}, fmt.Errorf("%q is not a time: use a span like 90s, 30m, 2h or 3d, an RFC 3339 time, or a unix time", s)
		}
		day, span = time.Duration(n*24*float64(time.Hour)), "0s"
	}
	d, err := time.ParseDuration(span)
	if err != nil || d < 0 {
		return time.Time{}, fmt.Errorf("%q is not a time: use a span like 90s, 30m, 2h or 3d, an RFC 3339 time, or a unix time", s)
	}
	return now.Add(-(d + day)), nil
}

// stamp is a time as the commands print it: the clock time for today, the date as well for older.
func stamp(now, t time.Time) string {
	t = t.Local()
	if now.Local().Sub(t) < 20*time.Hour && now.Local().Day() == t.Day() {
		return t.Format("15:04:05")
	}
	return t.Format("2006-01-02 15:04:05")
}
