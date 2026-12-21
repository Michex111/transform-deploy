package spec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Parse reads and validates transform.yaml. It never panics on bad input and
// reports every problem it can find, with line numbers.
func Parse(data []byte) *Result {
	res := &Result{}
	add := func(sev Severity, line, col int, path, msg string) {
		res.Issues = append(res.Issues, Issue{Severity: sev, Line: line, Col: col, Path: path, Message: msg})
	}
	defer func() {
		sort.SliceStable(res.Issues, func(a, b int) bool {
			x, y := res.Issues[a], res.Issues[b]
			if x.Line != y.Line {
				return x.Line < y.Line
			}
			return x.Col < y.Col
		})
	}()

	if len(data) > MaxFileBytes {
		add(Error, 0, 0, "", fmt.Sprintf("file is %d bytes; the limit is %d", len(data), MaxFileBytes))
		return res
	}
	if len(bytes.TrimSpace(data)) == 0 {
		add(Error, 0, 0, "", "file is empty")
		return res
	}

	// Pass 1: syntax, and a node tree for positions.
	var root yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&root); err != nil {
		line, msg := yamlSyntaxError(err)
		add(Error, line, 0, "", msg)
		return res
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		add(Error, extra.Line, 0, "", "only one YAML document is allowed")
		return res
	}
	res.loc = locator{root: &root}
	if !rejectUnsafeYAML(&root, add) {
		return res
	}

	// Pass 2: strict decode into the types (unknown keys and wrong types are errors).
	var f File
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	if err := strict.Decode(&f); err != nil {
		var te *yaml.TypeError
		if errors.As(err, &te) {
			for _, m := range te.Errors {
				line, msg := typeErrorMessage(m)
				add(Error, line, 0, "", msg)
			}
		} else {
			line, msg := yamlSyntaxError(err)
			add(Error, line, 0, "", msg)
		}
		return res
	}
	res.File = &f

	v := &validator{loc: locator{root: &root}, add: add}
	v.file(&f)
	return res
}

// rejectUnsafeYAML refuses YAML features that make a spec hard to reason about
// or expensive to expand: aliases, anchors, merge keys and custom tags.
func rejectUnsafeYAML(n *yaml.Node, add func(Severity, int, int, string, string)) bool {
	ok := true
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		switch {
		case n.Kind == yaml.AliasNode:
			add(Error, n.Line, n.Column, "", "YAML aliases (*name) are not supported; write the value out")
			ok = false
		case n.Anchor != "":
			add(Error, n.Line, n.Column, "", "YAML anchors (&name) are not supported; write the value out")
			ok = false
		case n.Tag == "!!merge":
			add(Error, n.Line, n.Column, "", "YAML merge keys (<<) are not supported; write the keys out")
			ok = false
		case n.Style&yaml.TaggedStyle != 0 && strings.HasPrefix(n.Tag, "!") && !strings.HasPrefix(n.Tag, "!!"):
			add(Error, n.Line, n.Column, "", fmt.Sprintf("custom YAML tag %s is not supported", n.Tag))
			ok = false
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return ok
}

var (
	reLine     = regexp.MustCompile(`line (\d+)`)
	reNotFound = regexp.MustCompile(`^line (\d+): field (\S+) not found in type spec\.(\w+)$`)
	reCannot   = regexp.MustCompile("^line (\\d+): cannot unmarshal !!(\\w+)(?: `(.*)`)? into (.+)$")
	reLinePfx  = regexp.MustCompile(`^line (\d+): (.*)$`)
)

func yamlSyntaxError(err error) (int, string) {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	line := 0
	if m := reLine.FindStringSubmatch(msg); m != nil {
		line, _ = strconv.Atoi(m[1])
		msg = strings.TrimSpace(reLine.ReplaceAllString(msg, ""))
		msg = strings.TrimPrefix(msg, ": ")
	}
	return line, "invalid YAML: " + msg
}

var typeNames = map[string]reflect.Type{
	"File":      reflect.TypeOf(File{}),
	"Service":   reflect.TypeOf(Service{}),
	"Build":     reflect.TypeOf(Build{}),
	"Run":       reflect.TypeOf(Run{}),
	"Health":    reflect.TypeOf(Health{}),
	"Resources": reflect.TypeOf(Resources{}),
	"Disk":      reflect.TypeOf(Disk{}),
	"Sleep":     reflect.TypeOf(Sleep{}),
}

// YAMLKeys lists the keys a type accepts, for "unknown key" hints and for the
// schema drift test.
func YAMLKeys(typeName string) []string {
	t, ok := typeNames[typeName]
	if !ok {
		return nil
	}
	var keys []string
	for i := 0; i < t.NumField(); i++ {
		if tag := t.Field(i).Tag.Get("yaml"); tag != "" && tag != "-" {
			keys = append(keys, strings.Split(tag, ",")[0])
		}
	}
	return keys
}

func typeErrorMessage(m string) (int, string) {
	if g := reNotFound.FindStringSubmatch(m); g != nil {
		line, _ := strconv.Atoi(g[1])
		msg := fmt.Sprintf("unknown key %q", g[2])
		if keys := YAMLKeys(g[3]); len(keys) > 0 {
			msg += " (allowed here: " + strings.Join(keys, ", ") + ")"
		}
		return line, msg
	}
	if g := reCannot.FindStringSubmatch(m); g != nil {
		line, _ := strconv.Atoi(g[1])
		if g[3] == "" {
			return line, fmt.Sprintf("expected %s, found %s", describeGoType(g[4]), yamlKind(g[2]))
		}
		return line, fmt.Sprintf("expected %s, found %s %q", describeGoType(g[4]), yamlKind(g[2]), g[3])
	}
	if g := reLinePfx.FindStringSubmatch(m); g != nil {
		line, _ := strconv.Atoi(g[1])
		return line, g[2]
	}
	return 0, m
}

func describeGoType(t string) string {
	switch {
	case t == "int":
		return "a whole number"
	case t == "float64":
		return "a number"
	case t == "bool":
		return "true or false"
	case t == "string":
		return "text"
	case strings.HasPrefix(t, "[]"):
		return "a list"
	case strings.HasPrefix(t, "map["), strings.HasPrefix(t, "spec."):
		return "a mapping"
	}
	return t
}

func yamlKind(tag string) string {
	switch tag {
	case "str":
		return "text"
	case "int":
		return "a number"
	case "seq":
		return "a list"
	case "map":
		return "a mapping"
	case "bool":
		return "a boolean"
	}
	return tag
}

// locator finds the source position of a path such as services, api, run, port.
type locator struct{ root *yaml.Node }

// find returns the line and column of the value at path. If the path is only
// partly present it returns the position of the deepest key that exists.
func (l locator) find(path ...any) (int, int) {
	n := l.root
	if n == nil {
		return 0, 0
	}
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	line, col := n.Line, n.Column
	for _, p := range path {
		switch k := p.(type) {
		case string:
			if n.Kind != yaml.MappingNode {
				return line, col
			}
			found := false
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == k {
					line, col = n.Content[i].Line, n.Content[i].Column
					n = n.Content[i+1]
					found = true
					break
				}
			}
			if !found {
				return line, col
			}
		case int:
			if n.Kind != yaml.SequenceNode || k < 0 || k >= len(n.Content) {
				return line, col
			}
			n = n.Content[k]
			line, col = n.Line, n.Column
		}
	}
	// For a scalar, point at the value itself; for a list or mapping, at its key.
	if n.Kind == yaml.ScalarNode {
		return n.Line, n.Column
	}
	return line, col
}
