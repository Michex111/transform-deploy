// Package cdn is a service environment's CDN: redirects, routing rules and cache purges. It mirrors the dashboard
// (web/src/lib/cdn.ts): the same checks and sentences, and the order the Routing Order sheet draws (firewall, redirects
// with the first match winning, routing rules top to bottom where a rewrite or a redirect ends the chain, the cache, the
// service). The routers run what Compile makes of it; the edge cache is in cache.go.
package cdn

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"transform-deploy/control-plane/internal/rules"
)

// RedirectStatuses are the statuses a redirect may answer with.
var RedirectStatuses = []int{301, 302, 307, 308}

// Redirect is one redirect.
type Redirect struct {
	Source        string `json:"source"`
	Destination   string `json:"destination"`
	Status        int    `json:"status"`
	CaseSensitive bool   `json:"case_sensitive"`
}

// SourceKey is what makes two redirects the same: the source, lowered unless the redirect is case sensitive.
func (r Redirect) SourceKey() string {
	if r.CaseSensitive {
		return r.Source
	}
	return strings.ToLower(r.Source)
}

var (
	sourcePath = regexp.MustCompile(`^/\S*$`)
	target     = regexp.MustCompile(`^(/|https?://)\S*$`)
	headerName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)
)

// RedirectError is what is wrong with a redirect, in the dashboard's words, or "".
func RedirectError(r Redirect) string {
	src, dst := strings.TrimSpace(r.Source), strings.TrimSpace(r.Destination)
	switch {
	case !sourcePath.MatchString(src) || len(src) > 2048:
		return "The source must be a path starting with /, like /old-page."
	case !target.MatchString(dst) || len(dst) > 2048:
		return "The destination must be a path starting with / or an address starting with http:// or https://."
	case !slices.Contains(RedirectStatuses, r.Status):
		return "The status must be 301, 302, 307 or 308."
	case src == dst:
		return "A redirect cannot point at itself."
	}
	return ""
}

// Action is one thing a routing rule does.
type Action struct {
	Action string            `json:"action"`
	Params map[string]string `json:"params"`
}

// Rule is a routing rule.
type Rule struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Description   string       `json:"description"`
	Enabled       bool         `json:"enabled"`
	Conditions    rules.Groups `json:"conditions"`
	CaseSensitive bool         `json:"case_sensitive"`
	Actions       []Action     `json:"actions"`
}

type actionDef struct {
	id, label string
	fields    []string
	labels    []string
}

// routeActions are the dashboard's ROUTE_ACTIONS.
var routeActions = []actionDef{
	{"rewrite", "Rewrite", []string{"to"}, []string{"to"}},
	{"redirect", "Redirect", []string{"to", "status"}, []string{"to", "with"}},
	{"status", "Set Status Code", []string{"code"}, []string{"to"}},
	{"response_header", "Modify Response Headers", []string{"name", "value"}, []string{"set", "to"}},
	{"request_header", "Modify Request Headers", []string{"name", "value"}, []string{"set", "to"}},
	{"request_query", "Modify Request Query", []string{"name", "value"}, []string{"set", "to"}},
}

// ActionError is what is wrong with one action, or "".
func ActionError(a Action) string {
	var def *actionDef
	for i := range routeActions {
		if routeActions[i].id == a.Action {
			def = &routeActions[i]
		}
	}
	if def == nil {
		return "Pick an action."
	}
	for i, f := range def.fields {
		if strings.TrimSpace(a.Params[f]) == "" {
			return def.label + ": " + def.labels[i] + " is required."
		}
	}
	p := a.Params
	switch a.Action {
	case "rewrite":
		if !target.MatchString(p["to"]) {
			return "Rewrite: the destination must start with /, http:// or https://."
		}
	case "redirect":
		if !target.MatchString(p["to"]) {
			return "Redirect: the destination must start with /, http:// or https://."
		}
		if s, _ := strconv.Atoi(p["status"]); !slices.Contains(RedirectStatuses, s) {
			return "Redirect: the status must be 301, 302, 307 or 308."
		}
	case "status":
		if c, err := strconv.Atoi(p["code"]); err != nil || len(p["code"]) != 3 || c < 100 || c > 599 {
			return "Set Status Code: use a code from 100 to 599."
		}
	case "response_header", "request_header":
		if !headerName.MatchString(p["name"]) {
			return "Header names use letters, numbers and hyphens."
		}
	}
	return ""
}

// RuleError is what is wrong with a routing rule, or "".
func RuleError(r Rule) string {
	if strings.TrimSpace(r.Name) == "" {
		return "Give the rule a name."
	}
	if e := rules.GroupsError(r.Conditions, rules.RouteAttrs); e != "" {
		return e
	}
	if len(r.Actions) == 0 {
		return "Add at least one action."
	}
	for _, a := range r.Actions {
		if e := ActionError(a); e != "" {
			return e
		}
	}
	if len(r.Name) > 100 || len(r.Description) > 500 || len(r.Actions) > 20 {
		return "The rule is too long."
	}
	return ""
}

// SplitList is the dashboard's splitList: comma-separated, trimmed, without repeats.
func SplitList(xs []string) []string {
	var out []string
	for _, x := range xs {
		for _, v := range strings.Split(x, ",") {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// PurgeError is what is wrong with a purge's targets, or "".
func PurgeError(kind string, targets []string) string {
	if kind == "all" {
		return ""
	}
	if len(targets) == 0 {
		if kind == "tag" {
			return "Enter at least one cache tag."
		}
		return "Enter at least one path."
	}
	if len(targets) > 16 {
		return "Purge at most 16 at a time."
	}
	for _, t := range targets {
		if kind == "path" && !strings.HasPrefix(t, "/") {
			return "Paths start with /."
		}
		if len(t) > 1024 {
			return "A target is at most 1024 characters."
		}
	}
	return ""
}

// ------------------------------------------------------------------------------------------------- at the router

// Request is what redirects and routing rules see of a request.
type Request struct {
	Path, Host, Method    string
	Header, Query, Cookie func(string) string
}

func (r Request) get(attr, key string) string {
	call := func(f func(string) string) string {
		if f == nil {
			return ""
		}
		return f(key)
	}
	switch attr {
	case "path":
		return r.Path
	case "host":
		return r.Host
	case "method":
		return r.Method
	case "header":
		return call(r.Header)
	case "query":
		return call(r.Query)
	case "cookie":
		return call(r.Cookie)
	}
	return ""
}

type compiledRule struct {
	Rule
	match *rules.Compiled
}

// Router is a service environment's redirects and enabled routing rules, ready for requests.
type Router struct {
	redirects map[string]Redirect // by source key, case-insensitive ones lowered
	insens    bool                // some redirect is case-insensitive
	rules     []compiledRule
}

// Compile prepares redirects and the enabled rules, in order.
func Compile(redirects []Redirect, rs []Rule) (*Router, error) {
	out := &Router{redirects: map[string]Redirect{}}
	for _, r := range redirects {
		key := r.SourceKey()
		if _, dup := out.redirects[key]; dup {
			continue // the first wins, as the table's unique key already ensures
		}
		out.redirects[key] = r
		out.insens = out.insens || !r.CaseSensitive
	}
	for _, r := range rs {
		m, err := rules.Compile(r.Conditions, rules.Options{PathPatterns: true, CaseInsensitivePaths: !r.CaseSensitive})
		if err != nil {
			return nil, fmt.Errorf("routing rule %s: %w", r.ID, err)
		}
		out.rules = append(out.rules, compiledRule{Rule: r, match: m})
	}
	return out, nil
}

// Redirect returns the redirect for path, if one matches: an exact source wins over a case-insensitive one.
func (rt *Router) Redirect(path string) (Redirect, bool) {
	if rt == nil {
		return Redirect{}, false
	}
	if r, ok := rt.redirects[path]; ok && r.CaseSensitive {
		return r, true
	}
	if rt.insens {
		if r, ok := rt.redirects[strings.ToLower(path)]; ok && !r.CaseSensitive {
			return r, true
		}
	}
	return Redirect{}, false
}

// Outcome is what the routing rules decided for a request.
type Outcome struct {
	// Rewrite is the path (or absolute address) to serve instead; Redirect and Status end the request.
	Rewrite        string
	Redirect       string
	RedirectStatus int
	Status         int
	// Headers to set on the response and on the request the service receives, and query parameters to set.
	ResponseHeaders, RequestHeaders, Query [][2]string
	// Rules are the names of the rules that matched, in order.
	Rules []string
}

// Ended reports whether the routing rules answered the request themselves.
func (o Outcome) Ended() bool { return o.Redirect != "" || o.Status != 0 }

// Route runs the enabled rules top to bottom; a rule whose actions rewrite or redirect ends the chain.
func (rt *Router) Route(r Request) Outcome {
	var out Outcome
	if rt == nil {
		return out
	}
	for _, cr := range rt.rules {
		if !cr.match.Match(r.get) {
			continue
		}
		out.Rules = append(out.Rules, cr.Name)
		caps := cr.match.Captures(r.Path)
		end := false
		for _, a := range cr.Actions {
			p := a.Params
			switch a.Action {
			case "rewrite":
				out.Rewrite, end = expand(p["to"], caps, r.Path), true
			case "redirect":
				out.Redirect, end = expand(p["to"], caps, r.Path), true
				out.RedirectStatus, _ = strconv.Atoi(p["status"])
			case "status":
				out.Status, _ = strconv.Atoi(p["code"])
				end = true
			case "response_header":
				out.ResponseHeaders = append(out.ResponseHeaders, [2]string{p["name"], p["value"]})
			case "request_header":
				out.RequestHeaders = append(out.RequestHeaders, [2]string{p["name"], p["value"]})
			case "request_query":
				out.Query = append(out.Query, [2]string{p["name"], p["value"]})
			}
		}
		if end {
			break
		}
	}
	return out
}

// expand fills a destination's `:name` (and `*`) with what the rule's path pattern captured, and `:path` with the
// request's path without its leading slash.
func expand(to string, caps map[string]string, path string) string {
	if !strings.Contains(to, ":") && !strings.Contains(to, "*") {
		return to
	}
	scheme := ""
	if i := strings.Index(to, "://"); i > 0 {
		scheme, to = to[:i+3], to[i+3:]
	}
	segs := strings.Split(to, "/")
	for i, s := range segs {
		switch {
		case s == "*":
			if v, ok := caps["*"]; ok {
				segs[i] = v
			}
		case strings.HasPrefix(s, ":") && len(s) > 1:
			name := s[1:]
			if v, ok := caps[name]; ok {
				segs[i] = url.PathEscape(v)
			} else if name == "path" {
				segs[i] = strings.TrimPrefix(path, "/")
			}
		}
	}
	return scheme + strings.Join(segs, "/")
}
