package spec

import (
	"errors"
	"fmt"
	"strings"
)

// SplitCommand splits a command line into arguments the way a shell does for plain words: spaces
// separate arguments; single quotes keep everything literally; double quotes keep everything but
// allow \" and \; outside quotes a backslash escapes the next character. Nothing is expanded
// (no $VARIABLES, globs or pipes): the result is handed to the container as an argument list.
func SplitCommand(s string) ([]string, error) {
	if len(s) > MaxValueBytes {
		return nil, fmt.Errorf("the command is longer than %d bytes", MaxValueBytes)
	}
	if strings.ContainsRune(s, 0) {
		return nil, errors.New("the command contains a NUL byte")
	}
	var args []string
	var cur strings.Builder
	inWord := false
	var quote rune
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch {
			case r == '"':
				quote = 0
			case r == '\\' && i+1 < len(rs) && (rs[i+1] == '"' || rs[i+1] == '\\'):
				i++
				cur.WriteRune(rs[i])
			default:
				cur.WriteRune(r)
			}
		case r == '\\':
			if i+1 == len(rs) {
				return nil, errors.New("the command ends with a backslash")
			}
			i++
			cur.WriteRune(rs[i])
			inWord = true
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				args = append(args, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, errors.New("the command has an unclosed quote")
	}
	if inWord {
		args = append(args, cur.String())
	}
	if len(args) > MaxArgs {
		return nil, fmt.Errorf("the command has %d arguments; the limit is %d", len(args), MaxArgs)
	}
	return args, nil
}
