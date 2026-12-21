// Package firewall is a service environment's firewall: its configuration (custom rules, IP blocks, system bypasses,
// bot settings), the checks the API makes before a draft is saved, the sentences that describe a change, and the
// engine the routers run. It mirrors the dashboard (web/src/lib/firewall.ts and decide() in its mock), so a rule the
// dashboard accepts is one the API accepts, and the order the dashboard draws (EXEC_ORDER) is the order requests meet.
package firewall

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"transform-deploy/control-plane/internal/rules"
)

// IPEntry is an IP block or a system bypass.
type IPEntry struct {
	ID   string `json:"id"`
	IP   string `json:"ip"`   // an IPv4 address or CIDR range
	Host string `json:"host"` // "*", a hostname, or *.example.com
	Note string `json:"note"`
}

// Bots is Bot Management.
type Bots struct {
	Protection string `json:"protection"` // off, log, challenge
	AI         string `json:"ai"`         // allow, log, deny
}

// Action is what a rule does, with its parameters.
type Action struct {
	Action string            `json:"action"`
	Params map[string]string `json:"params"`
}

// Rule is a custom rule.
type Rule struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Conditions  rules.Groups `json:"conditions"`
	Action      Action       `json:"action"`
	Enabled     bool         `json:"enabled"`
}

// Config is one firewall configuration (the live one, or the draft).
type Config struct {
	Rules        []Rule    `json:"rules"`
	IPBlocks     []IPEntry `json:"ip_blocks"`
	Bypasses     []IPEntry `json:"bypasses"`
	Bots         Bots      `json:"bots"`
	KnownBadBots string    `json:"known_bad_bots"` // off, log, deny
}

// Empty is the configuration of a service environment that never had one.
func Empty() Config {
	return Config{Rules: []Rule{}, IPBlocks: []IPEntry{}, Bypasses: []IPEntry{}, Bots: Bots{Protection: "off", AI: "allow"}, KnownBadBots: "off"}
}

// Normalize gives nil lists and parameter maps their empty values, so two equal configurations encode the same.
func (c Config) Normalize() Config {
	if c.Rules == nil {
		c.Rules = []Rule{}
	}
	if c.IPBlocks == nil {
		c.IPBlocks = []IPEntry{}
	}
	if c.Bypasses == nil {
		c.Bypasses = []IPEntry{}
	}
	for i := range c.Rules {
		if c.Rules[i].Action.Params == nil {
			c.Rules[i].Action.Params = map[string]string{}
		}
		if c.Rules[i].Conditions == nil {
			c.Rules[i].Conditions = rules.Groups{}
		}
	}
	if c.KnownBadBots == "" {
		c.KnownBadBots = "off"
	}
	return c
}

// IsRateLimit reports whether a rule is a rate limit (counted against the plan's rate limits, not its rules).
func (r Rule) IsRateLimit() bool { return r.Action.Action == "ratelimit" }

// ----------------------------------------------------------------------------------------------- checks

type field struct {
	id, label string
	optional  bool
	options   []string
}

type actionDef struct {
	id, label string
	fields    []field
}

// actions are the dashboard's FW_ACTIONS.
var actions = []actionDef{
	{id: "log", label: "Log"},
	{id: "deny", label: "Deny"},
	{id: "challenge", label: "Challenge"},
	{id: "bypass", label: "Bypass"},
	{id: "ratelimit", label: "Rate Limit", fields: []field{
		{id: "requests", label: "requests"}, {id: "window", label: "per seconds"},
		{id: "key", label: "by", options: []string{"ip", "ip_path", "header"}},
		{id: "then", label: "then", options: []string{"deny", "log"}},
		{id: "persist", label: "and keep for (minutes)", optional: true},
	}},
	{id: "redirect", label: "Redirect", fields: []field{
		{id: "location", label: "to"}, {id: "status", label: "with", options: []string{"302", "301", "307", "308"}},
	}},
}

func actionError(a Action) string {
	for _, d := range actions {
		if d.id != a.Action {
			continue
		}
		for _, f := range d.fields {
			v := strings.TrimSpace(a.Params[f.id])
			if !f.optional && v == "" {
				return d.label + ": " + f.label + " is required."
			}
			if v != "" && f.options != nil && !contains(f.options, v) {
				return d.label + ": pick one of the choices for " + f.label + "."
			}
		}
		return ""
	}
	return "Pick an action."
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

var (
	wholeAboveZero = regexp.MustCompile(`^[1-9]\d*$`)
	redirectTarget = regexp.MustCompile(`^(https?://|/)`)
	hostPattern    = regexp.MustCompile(`(?i)^(\*\.)?([a-z0-9-]+\.)*[a-z0-9-]+$`)
)

// RuleError is what is wrong with a rule, in the dashboard's words, or "".
func RuleError(r Rule) string {
	if strings.TrimSpace(r.Name) == "" {
		return "Give the rule a name."
	}
	if e := rules.GroupsError(r.Conditions, rules.FirewallAttrs); e != "" {
		return e
	}
	if e := actionError(r.Action); e != "" {
		return e
	}
	p := r.Action.Params
	switch r.Action.Action {
	case "ratelimit":
		if !wholeAboveZero.MatchString(p["requests"]) {
			return "Rate Limit: requests must be a whole number above zero."
		}
		if w, err := strconv.Atoi(p["window"]); !wholeAboveZero.MatchString(p["window"]) || err != nil || w > 86_400 {
			return "Rate Limit: the window must be between 1 and 86400 seconds."
		}
		if v := p["persist"]; v != "" && !wholeAboveZero.MatchString(v) {
			return "Rate Limit: keep-for must be a whole number of minutes."
		}
		if p["key"] == "header" && strings.TrimSpace(p["header"]) == "" {
			return "Rate Limit: name the header to count by."
		}
	case "redirect":
		if !redirectTarget.MatchString(p["location"]) {
			return "Redirect: the address must start with http://, https:// or /."
		}
	}
	return ""
}

// IPError is what is wrong with an address or CIDR range, or "". Only IPv4 is understood, as in the dashboard.
func IPError(s string) string {
	parts := strings.Split(strings.TrimSpace(s), "/")
	if parts[0] == "" || len(parts) > 2 {
		return "Enter an IP address or a CIDR range, like 203.0.113.0/24."
	}
	if a, err := netip.ParseAddr(parts[0]); err != nil || !a.Is4() || strings.Count(parts[0], ".") != 3 {
		return "That is not an IPv4 address."
	}
	if len(parts) == 2 {
		n, err := strconv.Atoi(parts[1])
		if err != nil || len(parts[1]) > 2 || n < 8 || n > 32 {
			return "The range length must be between /8 and /32."
		}
	}
	return ""
}

// HostError is what is wrong with an entry's host pattern, or "".
func HostError(h string) string {
	h = strings.TrimSpace(h)
	if h == "*" || hostPattern.MatchString(h) {
		return ""
	}
	return "Use * for every host, a hostname, or a pattern like *.example.com."
}

// Limits are how many of each kind a plan allows.
type Limits struct{ Rules, RateLimits, IPBlocks, Bypasses int }

// Problem is a refused configuration: a title and the dashboard's sentence.
type Problem struct {
	Title, Detail string
	// Limit is true for a count beyond the plan (409), false for an invalid configuration (400).
	Limit bool
}

// Check returns why c cannot be saved under l, or nil.
func Check(c Config, l Limits) *Problem {
	if len(c.Rules) > 500 || len(c.IPBlocks) > 5000 || len(c.Bypasses) > 5000 {
		return &Problem{Title: "Bad configuration", Detail: "That configuration is too large."}
	}
	if !contains([]string{"off", "log", "challenge"}, c.Bots.Protection) || !contains([]string{"allow", "log", "deny"}, c.Bots.AI) ||
		!contains([]string{"off", "log", "deny"}, c.KnownBadBots) {
		return &Problem{Title: "Bad configuration"}
	}
	seen := map[string]bool{}
	for _, r := range c.Rules {
		name := r.Name
		if strings.TrimSpace(name) == "" {
			name = "A rule"
		}
		if r.ID == "" || len(r.ID) > 64 || seen["r"+r.ID] {
			return &Problem{Title: "Bad rule", Detail: name + ": every rule needs its own id."}
		}
		seen["r"+r.ID] = true
		if len(r.Name) > 100 || len(r.Description) > 500 {
			return &Problem{Title: "Bad rule", Detail: name + ": the name or description is too long."}
		}
		if e := RuleError(r); e != "" {
			return &Problem{Title: "Bad rule", Detail: name + ": " + e}
		}
	}
	for _, e := range append(append([]IPEntry{}, c.IPBlocks...), c.Bypasses...) {
		bad := IPError(e.IP)
		if bad == "" {
			bad = HostError(e.Host)
		}
		if bad != "" {
			ip := e.IP
			if ip == "" {
				ip = "An entry"
			}
			return &Problem{Title: "Bad address", Detail: ip + ": " + bad}
		}
		if e.ID == "" || len(e.Note) > 200 {
			return &Problem{Title: "Bad address", Detail: e.IP + ": every entry needs an id and a short note."}
		}
	}
	var n, rl int
	for _, r := range c.Rules {
		if r.IsRateLimit() {
			rl++
		} else {
			n++
		}
	}
	switch {
	case n > l.Rules:
		return &Problem{Title: "Limit reached", Detail: fmt.Sprintf("Your plan allows %d rules.", l.Rules), Limit: true}
	case rl > l.RateLimits:
		return &Problem{Title: "Limit reached", Detail: fmt.Sprintf("Your plan allows %d rate limits.", l.RateLimits), Limit: true}
	case len(c.IPBlocks) > l.IPBlocks:
		return &Problem{Title: "Limit reached", Detail: fmt.Sprintf("Your plan allows %d IP blocks.", l.IPBlocks), Limit: true}
	case len(c.Bypasses) > l.Bypasses:
		if l.Bypasses == 0 {
			return &Problem{Title: "Limit reached", Detail: "System bypass rules are part of Pro.", Limit: true}
		}
		return &Problem{Title: "Limit reached", Detail: fmt.Sprintf("Your plan allows %d system bypass rules.", l.Bypasses), Limit: true}
	}
	return nil
}

// ----------------------------------------------------------------------------------------------- what changed

// Change is one difference between the live configuration and the draft.
type Change struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Kind is the audit kind of a change (rule, ip_block, bypass or bots).
func (c Change) Kind() string {
	switch {
	case strings.HasPrefix(c.ID, "rule"):
		return "rule"
	case strings.HasPrefix(c.ID, "ip"):
		return "ip_block"
	case strings.HasPrefix(c.ID, "bypass"):
		return "bypass"
	}
	return "bots"
}

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Diff is the sentences that describe going from live to draft, in the dashboard's order (diffConfig).
func Diff(live, draft Config) []Change {
	live, draft = live.Normalize(), draft.Normalize()
	var out []Change
	// rules
	for _, r := range draft.Rules {
		was, ok := findRule(live.Rules, r.ID)
		switch {
		case !ok:
			out = append(out, Change{"rule+" + r.ID, "You created rule “" + r.Name + "”"})
		case !same(was, r):
			flipped := was
			flipped.Enabled = r.Enabled
			if was.Enabled != r.Enabled && same(flipped, r) {
				verb := "disabled"
				if r.Enabled {
					verb = "enabled"
				}
				out = append(out, Change{"rule~" + r.ID, "You " + verb + " rule “" + r.Name + "”"})
			} else {
				out = append(out, Change{"rule~" + r.ID, "You updated rule “" + r.Name + "”"})
			}
		}
	}
	for _, r := range live.Rules {
		if _, ok := findRule(draft.Rules, r.ID); !ok {
			out = append(out, Change{"rule-" + r.ID, "You deleted rule “" + r.Name + "”"})
		}
	}
	if commonOrder(live.Rules, draft.Rules) != commonOrder(draft.Rules, live.Rules) {
		out = append(out, Change{"rules-order", "You changed the order of the rules"})
	}
	entries := func(key, what string, a, b []IPEntry) {
		text := func(e IPEntry) string { return what + " for host " + e.Host + " on IP " + e.IP }
		for _, e := range b {
			was, ok := findEntry(a, e.ID)
			if !ok {
				out = append(out, Change{key + "+" + e.ID, "You created " + text(e)})
			} else if !same(was, e) {
				out = append(out, Change{key + "~" + e.ID, "You updated " + text(e)})
			}
		}
		for _, e := range a {
			if _, ok := findEntry(b, e.ID); !ok {
				out = append(out, Change{key + "-" + e.ID, "You deleted " + text(e)})
			}
		}
	}
	entries("ip", "IP Blocking Rule", live.IPBlocks, draft.IPBlocks)
	entries("bypass", "System Bypass Rule", live.Bypasses, draft.Bypasses)
	if live.Bots.Protection != draft.Bots.Protection {
		out = append(out, Change{"bots-protection", "You set Bot Protection to " + capital(draft.Bots.Protection)})
	}
	if live.Bots.AI != draft.Bots.AI {
		out = append(out, Change{"bots-ai", "You set AI Bots to " + capital(draft.Bots.AI)})
	}
	if live.KnownBadBots != draft.KnownBadBots {
		out = append(out, Change{"managed", "You set the Known Bad Bots ruleset to " + capital(draft.KnownBadBots)})
	}
	return out
}

func findRule(rs []Rule, id string) (Rule, bool) {
	for _, r := range rs {
		if r.ID == id {
			return r, true
		}
	}
	return Rule{}, false
}

func findEntry(es []IPEntry, id string) (IPEntry, bool) {
	for _, e := range es {
		if e.ID == id {
			return e, true
		}
	}
	return IPEntry{}, false
}

// commonOrder is the ids of a that are also in b, in a's order.
func commonOrder(a, b []Rule) string {
	var ids []string
	for _, x := range a {
		if _, ok := findRule(b, x.ID); ok {
			ids = append(ids, x.ID)
		}
	}
	return strings.Join(ids, ",")
}
