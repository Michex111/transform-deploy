package firewall_test

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/firewall"
	"transform-deploy/control-plane/internal/rules"
)

func rule(id, name, action string, params map[string]string, conds ...rules.Condition) firewall.Rule {
	return firewall.Rule{ID: id, Name: name, Conditions: rules.Groups{conds}, Action: firewall.Action{Action: action, Params: params}, Enabled: true}
}

func cond(attr, op, value string) rules.Condition {
	return rules.Condition{ID: attr, Attr: attr, Op: op, Value: value}
}

var lots = firewall.Limits{Rules: 10, RateLimits: 10, IPBlocks: 10, Bypasses: 10}

func TestChecksUseTheDashboardsSentences(t *testing.T) {
	ok := firewall.Empty()
	ok.Rules = []firewall.Rule{rule("r1", "Block scrapers", "deny", nil, cond("ua", "contains", "scraper"))}
	if p := firewall.Check(ok, lots); p != nil {
		t.Fatalf("%+v", p)
	}
	for _, tc := range []struct {
		mut  func(*firewall.Config)
		want string
	}{
		{func(c *firewall.Config) { c.Rules[0].Name = " " }, "A rule: Give the rule a name."},
		{func(c *firewall.Config) { c.Rules[0].Conditions = rules.Groups{} }, "Add at least one condition."},
		{func(c *firewall.Config) { c.Rules[0].Action.Action = "nuke" }, "Pick an action."},
		{func(c *firewall.Config) {
			c.Rules[0].Action = firewall.Action{Action: "ratelimit", Params: map[string]string{"requests": "0", "window": "60", "key": "ip", "then": "deny"}}
		}, "Rate Limit: requests must be a whole number above zero."},
		{func(c *firewall.Config) {
			c.Rules[0].Action = firewall.Action{Action: "ratelimit", Params: map[string]string{"requests": "5", "window": "90000", "key": "ip", "then": "deny"}}
		}, "the window must be between 1 and 86400 seconds."},
		{func(c *firewall.Config) {
			c.Rules[0].Action = firewall.Action{Action: "redirect", Params: map[string]string{"location": "ftp://x", "status": "302"}}
		}, "Redirect: the address must start with http://, https:// or /."},
		{func(c *firewall.Config) {
			c.Rules[0].Action = firewall.Action{Action: "redirect", Params: map[string]string{"status": "302"}}
		}, "Redirect: to is required."},
		{func(c *firewall.Config) { c.IPBlocks = []firewall.IPEntry{{ID: "i", IP: "2001:db8::1", Host: "*"}} }, "That is not an IPv4 address."},
		{func(c *firewall.Config) { c.IPBlocks = []firewall.IPEntry{{ID: "i", IP: "10.0.0.0/4", Host: "*"}} }, "between /8 and /32"},
		{func(c *firewall.Config) {
			c.Bypasses = []firewall.IPEntry{{ID: "i", IP: "10.0.0.1", Host: "bad host!"}}
		}, "Use * for every host"},
	} {
		c := ok
		c.Rules = append([]firewall.Rule(nil), ok.Rules...)
		tc.mut(&c)
		p := firewall.Check(c, lots)
		if p == nil || p.Limit || !strings.Contains(p.Detail, tc.want) {
			t.Errorf("want %q, got %+v", tc.want, p)
		}
	}
	two := ok
	two.Rules = append(two.Rules, rule("r2", "Two", "log", nil, cond("path", "starts", "/a")))
	if p := firewall.Check(two, firewall.Limits{Rules: 1}); p == nil || !p.Limit || p.Detail != "Your plan allows 1 rules." {
		t.Fatalf("%+v", p)
	}
	by := firewall.Empty()
	by.Bypasses = []firewall.IPEntry{{ID: "b", IP: "10.0.0.1", Host: "*"}}
	if p := firewall.Check(by, firewall.Limits{}); p == nil || p.Detail != "System bypass rules are part of Pro." {
		t.Fatalf("%+v", p)
	}
}

func TestChangesAreDescribedAsTheDashboardDoes(t *testing.T) {
	live := firewall.Empty()
	live.Rules = []firewall.Rule{rule("a", "Alpha", "deny", nil, cond("ua", "eq", "x")), rule("b", "Beta", "log", nil, cond("ua", "eq", "y"))}
	live.IPBlocks = []firewall.IPEntry{{ID: "ip1", IP: "203.0.113.7", Host: "*"}}
	draft := firewall.Empty()
	b := live.Rules[1]
	b.Enabled = false
	a := live.Rules[0]
	a.Name = "Alpha"
	a.Action.Action = "challenge"
	draft.Rules = []firewall.Rule{b, a, rule("c", "Gamma", "deny", nil, cond("ip", "eq", "1.2.3.4"))}
	draft.Bots.AI = "deny"
	var got []string
	for _, c := range firewall.Diff(live, draft) {
		got = append(got, c.Text+" ["+c.Kind()+"]")
	}
	want := []string{
		"You disabled rule “Beta” [rule]", "You updated rule “Alpha” [rule]", "You created rule “Gamma” [rule]",
		"You changed the order of the rules [rule]", "You deleted IP Blocking Rule for host * on IP 203.0.113.7 [ip_block]",
		"You set AI Bots to Deny [bots]",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(got, "\n"))
	}
	if len(firewall.Diff(live, live)) != 0 {
		t.Fatal("no change, no sentences")
	}
}

func TestDecisionsFollowTheExecutionOrder(t *testing.T) {
	c := firewall.Empty()
	c.Bypasses = []firewall.IPEntry{{ID: "b", IP: "198.51.100.0/24", Host: "*.example.com"}}
	c.IPBlocks = []firewall.IPEntry{{ID: "i", IP: "203.0.113.7", Host: "*"}}
	c.Rules = []firewall.Rule{
		rule("log", "Watch admin", "log", nil, cond("path", "starts", "/admin")),
		rule("rl", "Login limit", "ratelimit", map[string]string{"requests": "2", "window": "60", "key": "ip", "then": "deny", "persist": "5"}, cond("path", "eq", "/login")),
		rule("go", "Old docs", "redirect", map[string]string{"location": "https://docs.example.com/:path", "status": "301"}, cond("path", "starts", "/docs")),
		rule("deny", "No scrapers", "deny", nil, cond("ua", "contains", "scraper")),
	}
	c.Bots = firewall.Bots{Protection: "challenge", AI: "deny"}
	c.KnownBadBots = "deny"
	e, err := firewall.Compile(c)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	count := func(id, key string, limit int, _ time.Duration) bool { counts[id+key]++; return counts[id+key] > limit }
	req := func(ip, path, ua string) firewall.Request {
		return firewall.Request{IP: netip.MustParseAddr(ip), Path: path, UA: ua, Host: "app.example.com", Method: "GET"}
	}
	check := func(name string, d firewall.Decision, action, rule string) {
		t.Helper()
		if d.Action != action || d.Rule != rule {
			t.Errorf("%s: %+v, want %s by %q", name, d, action, rule)
		}
	}
	check("bypass", e.Decide(req("198.51.100.9", "/", "scraper"), true, nil, count), firewall.Allowed, firewall.RuleSystemBypass)
	check("attack", e.Decide(req("192.0.2.1", "/", "Mozilla"), true, nil, count), firewall.Challenged, firewall.RuleAttackMode)
	verified := req("192.0.2.1", "/", "Googlebot")
	verified.BotName, verified.BotCategory, verified.BotVerified = "Googlebot", "search_engine", true
	check("verified bot in attack mode", e.Decide(verified, true, nil, count), firewall.Allowed, "")
	check("ip block", e.Decide(req("203.0.113.7", "/", "Mozilla"), false, nil, count), firewall.Denied, firewall.RuleIPBlocking)
	pers := func(netip.Addr, string) (string, string, bool) { return "challenge", "Login limit", true }
	check("persistent", e.Decide(req("192.0.2.1", "/", "Mozilla"), false, pers, count), firewall.Challenged, "Login limit")
	check("log does not end it", e.Decide(req("192.0.2.1", "/admin", "my scraper"), false, nil, count), firewall.Denied, "No scrapers")
	check("log alone", e.Decide(req("192.0.2.1", "/admin", "Mozilla"), false, nil, count), firewall.Logged, "Watch admin")
	d := e.Decide(req("192.0.2.1", "/docs/a", "Mozilla"), false, nil, count)
	if d.Redirect != "https://docs.example.com/:path" || d.Status != 301 {
		t.Fatalf("%+v", d)
	}
	for i := range 3 {
		d = e.Decide(req("192.0.2.2", "/login", "Mozilla"), false, nil, count)
		if i < 2 && d.Action != firewall.Allowed {
			t.Fatalf("request %d: %+v", i, d)
		}
	}
	if d.Action != firewall.RateLimited || d.Persist != 5*time.Minute || d.RuleID != "rl" {
		t.Fatalf("third login: %+v", d)
	}
	ai := req("192.0.2.3", "/", "GPTBot")
	ai.BotName, ai.BotCategory = "GPTBot", "ai_crawler"
	check("ai bot", e.Decide(ai, false, nil, count), firewall.Denied, firewall.RuleAIBots)
	fake := req("192.0.2.3", "/", "Googlebot")
	fake.BotName, fake.BotCategory = "Googlebot", "search_engine"
	check("unverified bot", e.Decide(fake, false, nil, count), firewall.Challenged, firewall.RuleBotProtect)
	check("known bad", e.Decide(req("192.0.2.4", "/", "sqlmap/1.7"), false, nil, count), firewall.Denied, firewall.RuleKnownBadBots)
	check("nothing", e.Decide(req("192.0.2.4", "/", "Mozilla"), false, nil, count), firewall.Allowed, "")
	off := c
	off.Rules = []firewall.Rule{c.Rules[3]}
	off.Rules[0].Enabled = false
	e2, _ := firewall.Compile(off)
	check("disabled rule", e2.Decide(req("192.0.2.1", "/", "scraper"), false, nil, count), firewall.Allowed, "")
}
