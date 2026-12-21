// Package rules is the "if <conditions> then <action>" language shared by the firewall's custom rules, the CDN's routing
// rules and observability's query filters. It mirrors the dashboard (web/src/lib/conditions.ts): the same attributes,
// the same operators, the same sentences for what is wrong, so a rule the dashboard accepts is a rule the API accepts and
// the edge evaluates the same way.
//
// Conditions inside a group are ANDed; groups are ORed; no conditions at all match everything. Regular expressions are
// Go's RE2: the dashboard writes JavaScript regular expressions, and one RE2 cannot express (a lookahead, a
// backreference) is refused when the rule is saved, with the dashboard's own sentence.
package rules

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Condition is one test, as the API carries it.
type Condition struct {
	ID    string `json:"id"`
	Attr  string `json:"attr"`
	Op    string `json:"op"`
	Value string `json:"value"`
	// Key names the header, query parameter or cookie, for attributes that take one.
	Key string `json:"key,omitempty"`
}

// Groups are ORed groups of ANDed conditions.
type Groups [][]Condition

// Attr is something a condition can test.
type Attr struct {
	ID    string
	Label string
	// Keyed attributes need a name besides the value (a header, a query parameter, a cookie).
	Keyed bool
}

// The operators, in the dashboard's order.
var Operators = []string{"eq", "neq", "in", "nin", "contains", "ncontains", "starts", "ends", "regex", "exists"}

// FirewallAttrs are what a firewall rule can test (web/src/lib/firewall.ts FW_ATTRS).
var FirewallAttrs = []Attr{
	{ID: "path", Label: "Request Path"}, {ID: "raw_path", Label: "Raw Path"}, {ID: "method", Label: "Method"},
	{ID: "ua", Label: "User Agent"}, {ID: "header", Label: "Request Header", Keyed: true},
	{ID: "query", Label: "Query", Keyed: true}, {ID: "cookie", Label: "Cookie", Keyed: true},
	{ID: "host", Label: "Hostname"}, {ID: "env", Label: "Environment"}, {ID: "ip", Label: "IP Address"},
	{ID: "protocol", Label: "Protocol"}, {ID: "scheme", Label: "Scheme"}, {ID: "country", Label: "Country"},
	{ID: "bot_name", Label: "Bot Name"}, {ID: "bot_category", Label: "Bot Category"},
}

// RouteAttrs are what a CDN routing rule can test (web/src/lib/cdn.ts ROUTE_ATTRS).
var RouteAttrs = []Attr{
	{ID: "path", Label: "Request Path"}, {ID: "host", Label: "Hostname"}, {ID: "method", Label: "Method"},
	{ID: "header", Label: "Request Header", Keyed: true}, {ID: "query", Label: "Query", Keyed: true},
	{ID: "cookie", Label: "Cookie", Keyed: true},
}

// QueryAttrs are the dimensions of the edge request log a query filter can test (web/src/lib/observability.ts GROUPS).
var QueryAttrs = []Attr{
	{ID: "service", Label: "Service"}, {ID: "route", Label: "Route"}, {ID: "path", Label: "Path"}, {ID: "host", Label: "Host"},
	{ID: "method", Label: "Method"}, {ID: "status", Label: "Status"}, {ID: "cache", Label: "Cache"}, {ID: "country", Label: "Country"},
	{ID: "as_name", Label: "AS Name"}, {ID: "ua", Label: "User Agent"}, {ID: "bot", Label: "Bot"}, {ID: "referrer", Label: "Referrer"},
	{ID: "router", Label: "Router"}, {ID: "ip", Label: "IP Address"},
}

func find(attrs []Attr, id string) (Attr, bool) {
	for _, a := range attrs {
		if a.ID == id {
			return a, true
		}
	}
	return Attr{}, false
}

// ConditionError is what is wrong with one condition, in the dashboard's words, or "".
func ConditionError(c Condition, attrs []Attr) string {
	a, ok := find(attrs, c.Attr)
	if !ok || !slices.Contains(Operators, c.Op) {
		return "Pick an attribute and an operator."
	}
	if a.Keyed && strings.TrimSpace(c.Key) == "" {
		return a.Label + " needs a name."
	}
	if c.Op != "exists" && strings.TrimSpace(c.Value) == "" {
		return a.Label + " needs a value."
	}
	if c.Op == "regex" {
		if _, err := regexp.Compile(c.Value); err != nil {
			return a.Label + ": that is not a valid regular expression."
		}
	}
	return ""
}

// GroupsError is what is wrong with a rule's conditions, or "". A rule needs at least one condition.
func GroupsError(g Groups, attrs []Attr) string {
	empty := true
	for _, grp := range g {
		if len(grp) > 0 {
			empty = false
		}
	}
	if empty {
		return "Add at least one condition."
	}
	for _, grp := range g {
		for _, c := range grp {
			if e := ConditionError(c, attrs); e != "" {
				return e
			}
		}
	}
	return ""
}

// FilterError is GroupsError for a query filter, where no conditions at all is allowed (it matches everything).
func FilterError(g Groups, attrs []Attr) string {
	for _, grp := range g {
		for _, c := range grp {
			if e := ConditionError(c, attrs); e != "" {
				return e
			}
		}
	}
	return ""
}

// Options change how conditions are compiled.
type Options struct {
	// PathPatterns makes eq and neq on the path attribute a pattern: `:name` matches one segment and `*` matches the
	// rest of the path (CDN routing rules).
	PathPatterns bool
	// CaseInsensitivePaths compares path tests without regard to case (a routing rule that is not case sensitive).
	CaseInsensitivePaths bool
}

// Getter returns the request's value for an attribute ("" when it has none); key is the header, query parameter or
// cookie name for keyed attributes.
type Getter func(attr, key string) string

// Compiled is a set of groups ready to be matched many times.
type Compiled struct {
	groups [][]compiled
	empty  bool
}

type compiled struct {
	attr, key, op, value string
	list                 []string
	re                   *regexp.Regexp
	pattern              *pathPattern
	fold                 bool
}

// Compile prepares groups for matching. It returns an error for a condition ConditionError would refuse; callers
// validate first and treat this as a programming error.
func Compile(g Groups, opts Options) (*Compiled, error) {
	out := &Compiled{}
	for _, grp := range g {
		if len(grp) == 0 {
			continue
		}
		var cg []compiled
		for _, c := range grp {
			cc := compiled{attr: c.Attr, key: c.Key, op: c.Op, value: c.Value}
			isPath := c.Attr == "path" || c.Attr == "raw_path"
			if isPath && opts.CaseInsensitivePaths {
				cc.fold = true
				cc.value = strings.ToLower(cc.value)
			}
			switch c.Op {
			case "in", "nin":
				for _, v := range strings.Split(cc.value, ",") {
					if v = strings.TrimSpace(v); v != "" {
						cc.list = append(cc.list, v)
					}
				}
			case "regex":
				expr := c.Value
				if cc.fold {
					expr = "(?i)" + expr
				}
				re, err := regexp.Compile(expr)
				if err != nil {
					return nil, fmt.Errorf("rules: condition %s: %w", c.ID, err)
				}
				cc.re = re
			case "eq", "neq":
				if isPath && opts.PathPatterns && (strings.Contains(cc.value, "/:") || strings.Contains(cc.value, "*")) {
					cc.pattern = compilePattern(cc.value)
				}
			}
			cg = append(cg, cc)
		}
		out.groups = append(out.groups, cg)
	}
	out.empty = len(out.groups) == 0
	return out, nil
}

// MustCompile is Compile for conditions that were validated when they were saved.
func MustCompile(g Groups, opts Options) *Compiled {
	c, err := Compile(g, opts)
	if err != nil {
		panic(err)
	}
	return c
}

// Match reports whether the request matches: any group whose conditions all hold. No conditions at all match.
func (c *Compiled) Match(get Getter) bool {
	if c == nil || c.empty {
		return true
	}
	for _, grp := range c.groups {
		all := true
		for i := range grp {
			if !grp[i].test(get) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

func (c *compiled) test(get Getter) bool {
	actual := get(c.attr, c.key)
	if c.fold {
		actual = strings.ToLower(actual)
	}
	switch c.op {
	case "eq", "neq":
		eq := actual == c.value
		if c.pattern != nil {
			eq = c.pattern.match(actual)
		}
		return eq == (c.op == "eq")
	case "in":
		return slices.Contains(c.list, actual)
	case "nin":
		return !slices.Contains(c.list, actual)
	case "contains":
		return strings.Contains(actual, c.value)
	case "ncontains":
		return !strings.Contains(actual, c.value)
	case "starts":
		return strings.HasPrefix(actual, c.value)
	case "ends":
		return strings.HasSuffix(actual, c.value)
	case "regex":
		return c.re.MatchString(actual)
	case "exists":
		return actual != ""
	}
	return false
}

// Test is one condition against one value, without compiling (the dashboard's testCondition). An invalid regular
// expression matches nothing.
func Test(actual, op, value string) bool {
	c, err := Compile(Groups{{{Attr: "x", Op: op, Value: value}}}, Options{})
	if err != nil {
		return false
	}
	return c.Match(func(string, string) string { return actual })
}

// pathPattern matches a path against `/blog/:slug` or `/docs/*`: `:name` is one non-empty segment, `*` is the rest of
// the path (possibly empty). Names are captured.
type pathPattern struct {
	segs []string
}

func compilePattern(p string) *pathPattern { return &pathPattern{segs: strings.Split(p, "/")} }

func (p *pathPattern) match(path string) bool {
	_, ok := p.Capture(path)
	return ok
}

// Capture matches path and returns the named segments.
func (p *pathPattern) Capture(path string) (map[string]string, bool) { return p.capture(path, false) }

// capture is Capture, comparing literal segments without regard to case when fold is set (the captured values keep
// the path's own case).
func (p *pathPattern) capture(path string, fold bool) (map[string]string, bool) {
	got := strings.Split(path, "/")
	caps := map[string]string{}
	for i, s := range p.segs {
		if s == "*" {
			caps["*"] = strings.Join(got[min(i, len(got)):], "/")
			return caps, true
		}
		if i >= len(got) {
			return nil, false
		}
		switch {
		case strings.HasPrefix(s, ":") && len(s) > 1:
			if got[i] == "" {
				return nil, false
			}
			caps[s[1:]] = got[i]
		case s != got[i] && (!fold || !strings.EqualFold(s, got[i])):
			return nil, false
		}
	}
	return caps, len(got) == len(p.segs)
}

// Captures returns the named segments a path pattern of c captured from path (`:slug`, and `*` for the rest), from the
// first eq condition whose pattern matches; nil when none does.
func (c *Compiled) Captures(path string) map[string]string {
	if c == nil {
		return nil
	}
	for _, grp := range c.groups {
		for i := range grp {
			cc := &grp[i]
			if cc.pattern == nil || cc.op != "eq" {
				continue
			}
			if caps, ok := cc.pattern.capture(path, cc.fold); ok {
				return caps
			}
		}
	}
	return nil
}
