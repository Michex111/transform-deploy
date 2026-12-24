package api_test

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"transform-deploy/control-plane/internal/requestlog"
	"transform-deploy/control-plane/tests/support"
)

type fwState struct {
	Live, Draft struct {
		Rules []struct {
			ID, Name string
			Enabled  bool
		}
		IPBlocks []struct{ ID, IP string } `json:"ip_blocks"`
		Bots     struct{ Protection, AI string }
	}
	Changes []struct{ ID, Text string }
	Attack  struct {
		Enabled bool
		Until   *time.Time
	}
}

func fwConfig(rules []map[string]any, blocks []map[string]any) map[string]any {
	if rules == nil {
		rules = []map[string]any{}
	}
	if blocks == nil {
		blocks = []map[string]any{}
	}
	return map[string]any{"config": map[string]any{
		"rules": rules, "ip_blocks": blocks, "bypasses": []any{},
		"bots": map[string]string{"protection": "log", "ai": "allow"}, "known_bad_bots": "off",
	}}
}

func denyRule(id, name, ua string) map[string]any {
	return map[string]any{"id": id, "name": name, "description": "", "enabled": true,
		"conditions": [][]map[string]string{{{"id": "c1", "attr": "ua", "op": "contains", "value": ua}}},
		"action":     map[string]any{"action": "deny", "params": map[string]string{}}}
}

// The firewall's draft, publishing, discarding and Attack Mode: who may do each, what is checked, and the audit log
// the changes leave, in the dashboard's sentences.
func TestFirewallDraftsArePublishedAndAudited(t *testing.T) {
	w := newWorld(t)
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	base := fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s/firewall", se)
	var st fwState
	r := w.viewer.Do("GET", base+"/config", nil)
	r.JSON(&st)
	if r.Status != 200 || len(st.Live.Rules) != 0 || st.Live.Bots.Protection != "off" || len(st.Changes) != 0 || st.Attack.Enabled {
		t.Fatalf("empty: %d %s", r.Status, r.Body)
	}
	if r := w.otherOwner.Do("GET", fmt.Sprintf("/api/v1/orgs/bravo/service-envs/%s/firewall/config", se), nil); r.Status != 404 {
		t.Fatalf("another team's: %d", r.Status)
	}
	if r := w.viewer.Do("PUT", base+"/config", fwConfig(nil, nil)); r.Status != 403 {
		t.Fatalf("viewer draft: %d", r.Status)
	}
	bad := denyRule("r1", "", "x")
	if r := w.dev.Do("PUT", base+"/config", fwConfig([]map[string]any{bad}, nil)); r.Status != 400 || !strings.Contains(r.Body, "A rule: Give the rule a name.") {
		t.Fatalf("bad rule: %d %s", r.Status, r.Body)
	}
	lookahead := denyRule("r1", "Look", "x")
	lookahead["conditions"] = [][]map[string]string{{{"id": "c", "attr": "path", "op": "regex", "value": "^(?!/api)"}}}
	if r := w.dev.Do("PUT", base+"/config", fwConfig([]map[string]any{lookahead}, nil)); r.Status != 400 || !strings.Contains(r.Body, "not a valid regular expression") {
		t.Fatalf("RE2: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("PUT", base+"/config", fwConfig(nil, []map[string]any{{"id": "i", "ip": "10.0.0.0/4", "host": "*", "note": ""}})); r.Status != 400 ||
		!strings.Contains(r.Body, "between /8 and /32") {
		t.Fatalf("bad range: %d %s", r.Status, r.Body)
	}
	many := []map[string]any{}
	for i := range 20 {
		many = append(many, denyRule(fmt.Sprintf("r%d", i), fmt.Sprintf("Rule %d", i), "x"))
	}
	if r := w.dev.Do("PUT", base+"/config", fwConfig(many, nil)); r.Status != 409 || !strings.Contains(r.Body, "Your plan allows") {
		t.Fatalf("over the plan: %d %s", r.Status, r.Body)
	}
	draft := fwConfig([]map[string]any{denyRule("r1", "Block scrapers", "scraper")}, []map[string]any{{"id": "ip1", "ip": "203.0.113.7", "host": "*", "note": "scanner"}})
	r = w.dev.Do("PUT", base+"/config", draft)
	r.JSON(&st)
	if r.Status != 200 || len(st.Live.Rules) != 0 || len(st.Draft.Rules) != 1 || len(st.Changes) != 3 ||
		st.Changes[0].Text != "You created rule “Block scrapers”" || st.Changes[1].Text != "You created IP Blocking Rule for host * on IP 203.0.113.7" {
		t.Fatalf("draft: %d %s", r.Status, r.Body)
	}
	if r := w.dev.Do("POST", base+"/publish", nil); r.Status != 403 {
		t.Fatalf("developer published: %d", r.Status)
	}
	r = w.admin.Do("POST", base+"/publish", nil)
	r.JSON(&st)
	if r.Status != 200 || len(st.Live.Rules) != 1 || len(st.Changes) != 0 {
		t.Fatalf("publish: %d %s", r.Status, r.Body)
	}
	if r := w.admin.Do("POST", base+"/publish", nil); r.Status != 409 || !strings.Contains(r.Body, "Nothing to publish") {
		t.Fatalf("again: %d %s", r.Status, r.Body)
	}
	// A draft can be thrown away.
	_ = w.dev.Do("PUT", base+"/config", fwConfig(nil, nil))
	r = w.dev.Do("POST", base+"/discard", nil)
	r.JSON(&st)
	if r.Status != 200 || len(st.Draft.Rules) != 1 || len(st.Changes) != 0 {
		t.Fatalf("discard: %d %s", r.Status, r.Body)
	}
	// Attack Mode is not staged.
	if r := w.dev.Do("PUT", base+"/attack-mode", map[string]any{"enabled": true}); r.Status != 403 {
		t.Fatalf("developer attack mode: %d", r.Status)
	}
	if r := w.admin.Do("PUT", base+"/attack-mode", map[string]any{"enabled": true, "hours": 3}); r.Status != 400 || !strings.Contains(r.Body, "hours must be 1, 6, 24 or 0") {
		t.Fatalf("3 hours: %d %s", r.Status, r.Body)
	}
	r = w.admin.Do("PUT", base+"/attack-mode", map[string]any{"enabled": true, "hours": 6})
	r.JSON(&st)
	if r.Status != 200 || !st.Attack.Enabled || st.Attack.Until == nil || time.Until(*st.Attack.Until) < 5*time.Hour {
		t.Fatalf("attack: %d %s", r.Status, r.Body)
	}
	var audit struct {
		Items []struct{ Kind, Text, Actor string }
	}
	w.viewer.Do("GET", base+"/audit", nil).JSON(&audit)
	if len(audit.Items) != 5 || audit.Items[0].Kind != "attack_mode" || !strings.HasSuffix(audit.Items[0].Text, "turned Attack Mode on for 6 hours") ||
		audit.Items[1].Kind != "publish" || !strings.HasSuffix(audit.Items[1].Text, "published 3 changes") || audit.Items[1].Actor != "adam" {
		t.Fatalf("%+v", audit.Items)
	}
	w.viewer.Do("GET", base+"/audit?kind=ip_block", nil).JSON(&audit)
	if len(audit.Items) != 1 {
		t.Fatalf("by kind: %+v", audit.Items)
	}
	if r := w.viewer.Do("GET", base+"/audit?from=100&to=50", nil); r.Status != 400 {
		t.Fatalf("bad range: %d", r.Status)
	}
	if n := w.count(`select count(*) from audit_log where action = 'firewall.published'`); n != 1 {
		t.Fatalf("%d publish audit rows", n)
	}
}

// Traffic and bots are read from the request log; persistent actions come from the routers and can be removed.
func TestFirewallTrafficBotsAndPersistentActions(t *testing.T) {
	w := newWorld(t)
	se := support.SeedServiceEnv(t, w.app, w.alphaProject, "api", "production")
	base := fmt.Sprintf("/api/v1/orgs/alpha/service-envs/%s/firewall", se)
	token := addEdge(t, w.app, "edge-1")
	now := time.Now()
	rec := func(ip, action, rule, bot string, verified bool) requestlog.Record {
		r := requestlog.Record{TS: now.Add(-time.Hour).UnixMilli(), ServiceEnvID: se, Host: "api.example.org", Path: "/", Route: "/",
			Method: "GET", Status: 200, IP: ip, UA: "ua-" + ip, FirewallAction: action, FirewallRule: rule, BotName: bot, W: 1}
		if bot != "" {
			r.BotCategory, r.BotVerified = "search_engine", verified
		}
		return r
	}
	recs := []requestlog.Record{
		rec("198.51.100.1", "", "", "", false), rec("198.51.100.1", "", "", "", false),
		rec("203.0.113.7", "denied", "IP Blocking", "", false), rec("203.0.113.7", "denied", "IP Blocking", "", false),
		rec("192.0.2.9", "challenged", "Bot Protection", "FakeBot", false), rec("192.0.2.10", "", "", "Googlebot", true),
	}
	if r := postRecords(w.app, token, recs...); r.Status != 200 {
		t.Fatalf("records: %d %s", r.Status, r.Body)
	}
	var tr struct {
		Step   int
		Series []map[string]int64
		Totals map[string]int64
		Groups []struct {
			Key    string
			Count  int64
			Series []int64
		}
	}
	w.viewer.Do("GET", base+"/traffic", nil).JSON(&tr)
	if tr.Totals["allowed"] != 3 || tr.Totals["denied"] != 2 || tr.Totals["challenged"] != 1 || len(tr.Series) != 48 || tr.Step != 900 ||
		len(tr.Groups) != 4 || tr.Groups[0].Count != 2 || len(tr.Groups[0].Series) != 12 {
		t.Fatalf("%+v", tr)
	}
	w.viewer.Do("GET", base+"/traffic?group=rule&action=denied,challenged", nil).JSON(&tr)
	if len(tr.Groups) != 2 || tr.Groups[0].Key != "IP Blocking" || tr.Groups[0].Count != 2 {
		t.Fatalf("by rule: %+v", tr.Groups)
	}
	w.viewer.Do("GET", base+"/traffic?filter="+url.QueryEscape("ip:"+url.QueryEscape("203.0.113.7")), nil).JSON(&tr)
	if tr.Totals["denied"] != 2 || tr.Totals["allowed"] != 0 {
		t.Fatalf("filtered: %+v", tr.Totals)
	}
	if r := w.viewer.Do("GET", base+"/traffic?group=password", nil); r.Status != 400 || !strings.Contains(r.Body, "group must be one of") {
		t.Fatalf("bad group: %d %s", r.Status, r.Body)
	}
	var bots struct {
		Total             int64
		BotRequests       int64 `json:"bot_requests"`
		Verified, Unknown []struct {
			Name   string
			Count  int64
			Series []int64
		}
	}
	w.viewer.Do("GET", base+"/bots", nil).JSON(&bots)
	if bots.BotRequests != 2 || len(bots.Verified) != 1 || bots.Verified[0].Name != "Googlebot" || len(bots.Unknown) != 1 || len(bots.Unknown[0].Series) != 12 {
		t.Fatalf("%+v", bots)
	}

	// A router reports a persistent action; it is listed and can be removed.
	report := map[string]any{"service_env_id": se, "rule_id": "rl", "rule_name": "Login limit", "type": "rate_limit", "action": "deny",
		"host": "api.example.org", "ip": "203.0.113.7", "start": now.Add(-2 * time.Hour).UTC(), "end": now.Add(time.Hour).UTC()}
	if r := w.app.Anonymous("POST", "/internal/edge/firewall", report); r.Status != 401 {
		t.Fatalf("no token: %d", r.Status)
	}
	if r := w.app.Anonymous("POST", "/internal/edge/firewall", report, "Authorization", "Bearer "+token); r.Status != 200 || !strings.Contains(r.Body, `"stored":true`) {
		t.Fatalf("report: %d %s", r.Status, r.Body)
	}
	var pa struct {
		Items []struct {
			ID, Type, Action, Host, IP string
			Requests                   int64
			End                        time.Time
		}
	}
	w.viewer.Do("GET", base+"/persistent-actions?q=203.0", nil).JSON(&pa)
	if len(pa.Items) != 1 || pa.Items[0].Requests != 2 || pa.Items[0].Type != "rate_limit" || pa.Items[0].IP != "203.0.113.7" {
		t.Fatalf("%+v", pa)
	}
	if rows, err := w.app.Store.ListActivePersistent(context.Background()); err != nil || len(rows) != 1 {
		t.Fatalf("the routers would not see it: %v %d", err, len(rows))
	}
	if r := w.viewer.Do("DELETE", base+"/persistent-actions/"+pa.Items[0].ID, nil); r.Status != 403 {
		t.Fatalf("viewer removed: %d", r.Status)
	}
	if r := w.dev.Do("DELETE", base+"/persistent-actions/not-an-id", nil); r.Status != 404 {
		t.Fatalf("garbage: %d", r.Status)
	}
	if r := w.dev.Do("DELETE", base+"/persistent-actions/"+pa.Items[0].ID, nil); r.Status != 204 {
		t.Fatalf("remove: %d %s", r.Status, r.Body)
	}
	if rows, _ := w.app.Store.ListActivePersistent(context.Background()); len(rows) != 0 {
		t.Fatal("still enforced after removal")
	}
	w.viewer.Do("GET", base+"/persistent-actions", nil).JSON(&pa)
	if len(pa.Items) != 1 || time.Until(pa.Items[0].End) > time.Minute {
		t.Fatalf("a removed action still shows as running: %+v", pa)
	}
}
