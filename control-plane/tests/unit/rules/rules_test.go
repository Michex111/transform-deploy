package rules_test

import (
	"testing"

	"transform-deploy/control-plane/internal/rules"
)

// The operators behave as the dashboard's testCondition does (web/src/lib/conditions.ts).
func TestOperatorsMatchTheDashboard(t *testing.T) {
	cases := []struct {
		actual, op, value string
		want              bool
	}{
		{"/api", "eq", "/api", true}, {"/api", "eq", "/API", false}, {"/api", "neq", "/x", true},
		{"GET", "in", "GET, POST ,", true}, {"PUT", "in", "GET,POST", false}, {"PUT", "nin", "GET,POST", true}, {"", "in", ",", false},
		{"/v1/orders", "contains", "orders", true}, {"/v1/orders", "ncontains", "orders", false},
		{"/v1/orders", "starts", "/v1", true}, {"/v1/orders", "ends", "orders", true}, {"/v1/orders", "ends", "/v1", false},
		{"curl/8.0", "regex", "^curl/", true}, {"Mozilla", "regex", "^curl/", false},
		{"x", "exists", "", true}, {"", "exists", "", false},
		// An invalid expression matches nothing, as in the dashboard.
		{"anything", "regex", "(", false},
		{"x", "unknown", "x", false},
	}
	for _, c := range cases {
		if got := rules.Test(c.actual, c.op, c.value); got != c.want {
			t.Errorf("%q %s %q: got %v", c.actual, c.op, c.value, got)
		}
	}
}

func get(m map[string]string) rules.Getter {
	return func(attr, key string) string {
		if key != "" {
			return m[attr+":"+key]
		}
		return m[attr]
	}
}

func TestGroupsAreORedAndConditionsInAGroupANDed(t *testing.T) {
	g := rules.Groups{
		{{Attr: "path", Op: "starts", Value: "/admin"}, {Attr: "method", Op: "eq", Value: "POST"}},
		{{Attr: "header", Key: "x-debug", Op: "exists"}},
	}
	c := rules.MustCompile(g, rules.Options{})
	for _, tc := range []struct {
		req  map[string]string
		want bool
	}{
		{map[string]string{"path": "/admin/users", "method": "POST"}, true},
		{map[string]string{"path": "/admin/users", "method": "GET"}, false},
		{map[string]string{"path": "/", "header:x-debug": "1"}, true},
		{map[string]string{"path": "/"}, false},
	} {
		if got := c.Match(get(tc.req)); got != tc.want {
			t.Errorf("%v: got %v", tc.req, got)
		}
	}
	// No conditions at all match everything; empty groups do not count.
	if !rules.MustCompile(nil, rules.Options{}).Match(get(nil)) || !rules.MustCompile(rules.Groups{{}}, rules.Options{}).Match(get(nil)) {
		t.Error("no conditions should match")
	}
}

// What is wrong is said in the dashboard's words, and a regular expression RE2 cannot run is refused when it is saved.
func TestErrorsAreTheDashboardsSentences(t *testing.T) {
	a := rules.FirewallAttrs
	for _, tc := range []struct {
		c    rules.Condition
		want string
	}{
		{rules.Condition{Attr: "nope", Op: "eq", Value: "x"}, "Pick an attribute and an operator."},
		{rules.Condition{Attr: "path", Op: "like", Value: "x"}, "Pick an attribute and an operator."},
		{rules.Condition{Attr: "header", Op: "eq", Value: "x"}, "Request Header needs a name."},
		{rules.Condition{Attr: "path", Op: "eq", Value: "  "}, "Request Path needs a value."},
		{rules.Condition{Attr: "ua", Op: "regex", Value: "(?=bot)"}, "User Agent: that is not a valid regular expression."},
		{rules.Condition{Attr: "ua", Op: "regex", Value: `(a)\1`}, "User Agent: that is not a valid regular expression."},
		{rules.Condition{Attr: "cookie", Key: "s", Op: "exists"}, ""},
	} {
		if got := rules.ConditionError(tc.c, a); got != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.c, got, tc.want)
		}
	}
	if got := rules.GroupsError(rules.Groups{{}}, a); got != "Add at least one condition." {
		t.Errorf("empty: %q", got)
	}
	if got := rules.FilterError(nil, rules.QueryAttrs); got != "" {
		t.Errorf("an empty filter is fine: %q", got)
	}
	// Routing rules cannot test what only the firewall can.
	if got := rules.ConditionError(rules.Condition{Attr: "country", Op: "eq", Value: "US"}, rules.RouteAttrs); got == "" {
		t.Error("a routing rule tested the country")
	}
}

// Routing rules may write `:name` and `*` in a path, and compare paths without regard to case unless told otherwise.
func TestPathPatternsAndCase(t *testing.T) {
	c := rules.MustCompile(rules.Groups{{{Attr: "path", Op: "eq", Value: "/blog/:slug"}}}, rules.Options{PathPatterns: true})
	for path, want := range map[string]bool{"/blog/hello": true, "/blog/": false, "/blog/a/b": false, "/blog": false} {
		if got := c.Match(get(map[string]string{"path": path})); got != want {
			t.Errorf("%s: got %v", path, got)
		}
	}
	star := rules.MustCompile(rules.Groups{{{Attr: "path", Op: "eq", Value: "/docs/*"}}}, rules.Options{PathPatterns: true})
	for path, want := range map[string]bool{"/docs/": true, "/docs/a/b/c": true, "/doc": false, "/other/docs/x": false} {
		if got := star.Match(get(map[string]string{"path": path})); got != want {
			t.Errorf("star %s: got %v", path, got)
		}
	}
	// Without the option the same text is a literal.
	lit := rules.MustCompile(rules.Groups{{{Attr: "path", Op: "eq", Value: "/docs/*"}}}, rules.Options{})
	if lit.Match(get(map[string]string{"path": "/docs/a"})) {
		t.Error("a pattern matched where patterns are off")
	}
	fold := rules.MustCompile(rules.Groups{{{Attr: "path", Op: "starts", Value: "/Blog"}, {Attr: "host", Op: "eq", Value: "A.example"}}}, rules.Options{CaseInsensitivePaths: true})
	if !fold.Match(get(map[string]string{"path": "/BLOG/x", "host": "A.example"})) {
		t.Error("a path test that is not case sensitive cared about case")
	}
	if fold.Match(get(map[string]string{"path": "/blog/x", "host": "a.example"})) {
		t.Error("case folding reached an attribute other than the path")
	}
	re := rules.MustCompile(rules.Groups{{{Attr: "path", Op: "regex", Value: "^/api/v[0-9]+$"}}}, rules.Options{CaseInsensitivePaths: true})
	if !re.Match(get(map[string]string{"path": "/API/V2"})) {
		t.Error("a case-insensitive path regex cared about case")
	}
}
