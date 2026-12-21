package firewall

import (
	"net/netip"
	"strconv"
	"strings"
	"time"

	"transform-deploy/control-plane/internal/rules"
)

// Decisions, as the request log and the Traffic page name them.
const (
	Allowed     = "allowed"
	Denied      = "denied"
	Challenged  = "challenged"
	Logged      = "logged"
	RateLimited = "rate_limited"
)

// Decisions lists them in the dashboard's order.
var Decisions = []string{Allowed, Denied, Challenged, Logged, RateLimited}

// The names of the firewall's own steps, as the Traffic page shows them in place of a rule's name.
const (
	RuleSystemBypass = "System Bypass"
	RuleAttackMode   = "Attack Challenge Mode"
	RuleIPBlocking   = "IP Blocking"
	RuleAIBots       = "AI Bots"
	RuleBotProtect   = "Bot Protection"
	RuleKnownBadBots = "Known Bad Bots"
)

// knownBad are fragments of user agents that only scanners and abusive scrapers send (the Known Bad Bots ruleset).
var knownBad = []string{"sqlmap", "nikto", "masscan", "zgrab", "nuclei", "wpscan", "HeadlessChrome", "PhantomJS", "ai_scraper"}

// Request is what the firewall can see of a request.
type Request struct {
	Path, RawPath, Method, UA, Host, Env, Protocol, Scheme, Country string
	BotName, BotCategory                                            string
	BotVerified                                                     bool
	IP                                                              netip.Addr
	Header, Query, Cookie                                           func(name string) string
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
	case "raw_path":
		return r.RawPath
	case "method":
		return r.Method
	case "ua":
		return r.UA
	case "header":
		return call(r.Header)
	case "query":
		return call(r.Query)
	case "cookie":
		return call(r.Cookie)
	case "host":
		return r.Host
	case "env":
		return r.Env
	case "ip":
		if r.IP.IsValid() {
			return r.IP.String()
		}
		return ""
	case "protocol":
		return r.Protocol
	case "scheme":
		return r.Scheme
	case "country":
		return r.Country
	case "bot_name":
		return r.BotName
	case "bot_category":
		return r.BotCategory
	}
	return ""
}

// Decision is what the firewall did with a request.
type Decision struct {
	Action string // one of Decisions
	Rule   string // the rule (or step) that decided; "" when nothing did
	RuleID string // a custom rule's id
	// Redirect and Status are a redirect rule's answer.
	Redirect string
	Status   int
	// SystemBypass is a request a system bypass let through: it also skips the per-client rate limit.
	SystemBypass bool
	// Persist is how long a rate limit that fired keeps the client out (0: not at all).
	Persist time.Duration
}

// Counter counts a request against a rate limit and reports whether it is over: limit requests per window, per key.
type Counter func(ruleID, key string, limit int, window time.Duration) bool

// Persisted reports whether the client is kept out by a persistent action: its action (deny or challenge) and the name
// of the rule that started it.
type Persisted func(ip netip.Addr, host string) (action, rule string, ok bool)

type entry struct {
	prefix netip.Prefix
	host   string
}

func (e entry) matches(ip netip.Addr, host string) bool {
	return ip.IsValid() && e.prefix.Contains(ip.Unmap()) && hostMatches(e.host, host)
}

func hostMatches(pattern, host string) bool {
	pattern, host = strings.ToLower(strings.TrimSpace(pattern)), strings.ToLower(host)
	return pattern == "*" || pattern == host || (strings.HasPrefix(pattern, "*.") && strings.HasSuffix(host, pattern[1:]))
}

type compiledRule struct {
	Rule
	match   *rules.Compiled
	limit   int
	window  time.Duration
	persist time.Duration
}

// Engine is a live configuration ready to decide requests.
type Engine struct {
	rules          []compiledRule
	blocks, bypass []entry
	bots           Bots
	knownBadBots   string
}

func entries(es []IPEntry) []entry {
	out := make([]entry, 0, len(es))
	for _, e := range es {
		s := strings.TrimSpace(e.IP)
		if !strings.Contains(s, "/") {
			s += "/32"
		}
		p, err := netip.ParsePrefix(s)
		if err != nil || !p.Addr().Is4() {
			continue // Check refused it when it was saved
		}
		out = append(out, entry{prefix: p.Masked(), host: e.Host})
	}
	return out
}

// Compile prepares a configuration (one Check accepted) for deciding requests.
func Compile(c Config) (*Engine, error) {
	c = c.Normalize()
	e := &Engine{blocks: entries(c.IPBlocks), bypass: entries(c.Bypasses), bots: c.Bots, knownBadBots: c.KnownBadBots}
	for _, r := range c.Rules {
		if !r.Enabled {
			continue
		}
		m, err := rules.Compile(r.Conditions, rules.Options{})
		if err != nil {
			return nil, err
		}
		cr := compiledRule{Rule: r, match: m}
		if r.IsRateLimit() {
			cr.limit, _ = strconv.Atoi(r.Action.Params["requests"])
			w, _ := strconv.Atoi(r.Action.Params["window"])
			cr.window = time.Duration(w) * time.Second
			if p, _ := strconv.Atoi(r.Action.Params["persist"]); p > 0 {
				cr.persist = time.Duration(p) * time.Minute
			}
		}
		e.rules = append(e.rules, cr)
	}
	return e, nil
}

// Decide runs a request through the firewall in the dashboard's Execution Order: system bypasses, Attack Mode, IP
// blocks, persistent actions, custom rules from top to bottom (the first that ends it wins; a log rule does not end
// it), bot management, the managed ruleset.
func (e *Engine) Decide(r Request, attack bool, persisted Persisted, count Counter) Decision {
	for _, b := range e.bypass {
		if b.matches(r.IP, r.Host) {
			return Decision{Action: Allowed, Rule: RuleSystemBypass, SystemBypass: true}
		}
	}
	if attack && !r.BotVerified {
		return Decision{Action: Challenged, Rule: RuleAttackMode}
	}
	for _, b := range e.blocks {
		if b.matches(r.IP, r.Host) {
			return Decision{Action: Denied, Rule: RuleIPBlocking}
		}
	}
	if persisted != nil && r.IP.IsValid() {
		if action, rule, ok := persisted(r.IP, r.Host); ok {
			if action == "challenge" {
				return Decision{Action: Challenged, Rule: rule}
			}
			return Decision{Action: Denied, Rule: rule}
		}
	}
	var logged *compiledRule
	for i := range e.rules {
		cr := &e.rules[i]
		if !cr.match.Match(r.get) {
			continue
		}
		d := Decision{Rule: cr.Name, RuleID: cr.ID}
		switch cr.Action.Action {
		case "log":
			if logged == nil {
				logged = cr
			}
			continue
		case "bypass":
			d.Action = Allowed
		case "deny":
			d.Action = Denied
		case "challenge":
			d.Action = Challenged
		case "redirect":
			d.Action, d.Redirect = Allowed, cr.Action.Params["location"]
			d.Status, _ = strconv.Atoi(cr.Action.Params["status"])
		case "ratelimit":
			if count == nil || !count(cr.ID, cr.key(r), cr.limit, cr.window) {
				continue
			}
			if cr.Action.Params["then"] == "log" {
				d.Action = Logged
			} else {
				d.Action, d.Persist = RateLimited, cr.persist
			}
		default:
			continue
		}
		return d
	}
	if r.BotName != "" {
		if r.BotCategory == "ai_crawler" && e.bots.AI != "allow" {
			if e.bots.AI == "deny" {
				return Decision{Action: Denied, Rule: RuleAIBots}
			}
			return Decision{Action: Logged, Rule: RuleAIBots}
		}
		if !r.BotVerified && e.bots.Protection != "off" {
			if e.bots.Protection == "challenge" {
				return Decision{Action: Challenged, Rule: RuleBotProtect}
			}
			return Decision{Action: Logged, Rule: RuleBotProtect}
		}
	}
	if e.knownBadBots != "off" && r.UA != "" {
		ua := strings.ToLower(r.UA)
		for _, b := range knownBad {
			if strings.Contains(ua, strings.ToLower(b)) {
				if e.knownBadBots == "deny" {
					return Decision{Action: Denied, Rule: RuleKnownBadBots}
				}
				return Decision{Action: Logged, Rule: RuleKnownBadBots}
			}
		}
	}
	if logged != nil {
		return Decision{Action: Logged, Rule: logged.Name, RuleID: logged.ID}
	}
	return Decision{Action: Allowed}
}

// key is what a rate limit counts by.
func (cr *compiledRule) key(r Request) string {
	ip := ""
	if r.IP.IsValid() {
		ip = r.IP.String()
	}
	switch cr.Action.Params["key"] {
	case "ip_path":
		return ip + " " + r.Path
	case "header":
		if r.Header != nil {
			return "h:" + r.Header(cr.Action.Params["header"])
		}
	}
	return ip
}
