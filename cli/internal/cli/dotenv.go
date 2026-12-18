package cli

import (
	"fmt"
	"strings"
)

// DotenvVar is one variable read from a .env file.
type DotenvVar struct {
	Key   string
	Value string
	Line  int
}

const maxEnvValue = 4096

// ParseDotenv reads the .env format that most tools write: KEY=value lines, optional `export`, `#`
// comments (on their own line, or after whitespace following an unquoted value), "double quoted" values
// with \n \t \r \" \\ \$ escapes, 'single quoted' values taken literally, quoted values that run over
// several lines, and KEY= for an empty value. Nothing is expanded: $VAR stays $VAR. A key that appears
// twice takes its last value, and says so in warnings. The first problem stops it, with its line number.
func ParseDotenv(src string) (vars []DotenvVar, warnings []string, err error) {
	src = strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n")
	if strings.ContainsRune(src, 0) {
		return nil, nil, fmt.Errorf("the file contains a NUL byte: it is not a text file")
	}
	src = strings.TrimPrefix(src, "\xef\xbb\xbf")
	lines := strings.Split(src, "\n")
	at := map[string]int{} // key -> index in vars
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		start := i + 1
		if rest, ok := strings.CutPrefix(line, "export"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
			line = strings.TrimSpace(rest)
		}
		key, rest, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok {
			return nil, nil, fmt.Errorf("line %d: expected KEY=VALUE", start)
		}
		if !reEnvKey.MatchString(key) {
			return nil, nil, fmt.Errorf("line %d: %q is not a valid variable name (letters, digits and underscores, not starting with a digit)", start, truncate(key, 40))
		}
		rest = strings.TrimLeft(rest, " \t")
		var value string
		switch {
		case strings.HasPrefix(rest, `"`), strings.HasPrefix(rest, "'"):
			quote := rest[0]
			var b strings.Builder
			cur, pos := rest[1:], i
			closed := false
		scan:
			for {
				for j := 0; j < len(cur); j++ {
					c := cur[j]
					switch {
					case c == quote:
						after := strings.TrimSpace(cur[j+1:])
						if after != "" && !strings.HasPrefix(after, "#") {
							return nil, nil, fmt.Errorf("line %d: text after the closing quote of %s", pos+1, key)
						}
						closed = true
						break scan
					case c == '\\' && quote == '"' && j+1 < len(cur):
						j++
						switch cur[j] {
						case 'n':
							b.WriteByte('\n')
						case 'r':
							b.WriteByte('\r')
						case 't':
							b.WriteByte('\t')
						case '"', '\\', '$':
							b.WriteByte(cur[j])
						default:
							b.WriteByte('\\')
							b.WriteByte(cur[j])
						}
					default:
						b.WriteByte(c)
					}
				}
				pos++
				if pos >= len(lines) {
					break
				}
				b.WriteByte('\n')
				cur = lines[pos]
			}
			if !closed {
				return nil, nil, fmt.Errorf("line %d: the quoted value of %s is never closed", start, key)
			}
			value, i = b.String(), pos
		default:
			value = rest
			for j := 1; j < len(value); j++ {
				if value[j] == '#' && (value[j-1] == ' ' || value[j-1] == '\t') {
					value = value[:j]
					break
				}
			}
			if strings.HasPrefix(value, "#") {
				value = ""
			}
			value = strings.TrimRight(value, " \t")
		}
		if len(value) > maxEnvValue {
			return nil, nil, fmt.Errorf("line %d: the value of %s is longer than %d bytes", start, key, maxEnvValue)
		}
		if j, dup := at[key]; dup {
			warnings = append(warnings, fmt.Sprintf("%s is set on line %d and again on line %d; the last one is used", key, vars[j].Line, start))
			vars[j].Value, vars[j].Line = value, start
			continue
		}
		at[key] = len(vars)
		vars = append(vars, DotenvVar{Key: key, Value: value, Line: start})
	}
	return vars, warnings, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
