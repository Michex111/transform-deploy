package requestlog

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"
)

// FirewallDimensions are what the firewall's Traffic page groups and filters by: the request log's dimensions, and the
// rule (or firewall step) that decided.
var FirewallDimensions = map[string]string{
	"ip":      Dimensions["ip"],
	"country": "country",
	"ua":      "ua",
	"path":    "path",
	"host":    "host",
	"as_name": "as_name",
	"rule":    "fw_rule",
}

// Decisions are the firewall's decisions, as the request log keeps them.
var Decisions = []string{"allowed", "denied", "challenged", "logged", "rate_limited"}

// Filter is one `dimension:value` the Traffic page narrows to.
type Filter struct{ Dim, Value string }

// TrafficBucket is one step of the decision series.
type TrafficBucket struct {
	T      int64
	Counts map[string]int64 // by decision
}

// TrafficGroup is one value of the grouped dimension.
type TrafficGroup struct {
	Key    string
	Count  int64
	Series [12]int64
}

// Traffic is requests by firewall decision over a range, and the top values of one dimension.
type Traffic struct {
	From, To time.Time
	Step     time.Duration
	Series   []TrafficBucket
	Totals   map[string]int64
	Group    string
	Groups   []TrafficGroup
}

// FirewallTraffic reads one service environment's firewall traffic. actions narrows the groups (not the series) to
// some decisions; every filter must match.
func (s *Store) FirewallTraffic(ctx context.Context, sc Scope, from, to time.Time, group string, actions []string, filters []Filter) (Traffic, error) {
	expr, ok := FirewallDimensions[group]
	if !ok {
		return Traffic{}, fmt.Errorf("requestlog: unknown dimension %q", group)
	}
	step := Step(from, to)
	n := Buckets(from, to, step)
	out := Traffic{From: from, To: to, Step: step, Group: group, Series: make([]TrafficBucket, n), Totals: map[string]int64{}, Groups: []TrafficGroup{}}
	for _, d := range Decisions {
		out.Totals[d] = 0
	}
	for i := range out.Series {
		out.Series[i] = TrafficBucket{T: from.Add(time.Duration(i) * step).Unix(), Counts: map[string]int64{}}
		for _, d := range Decisions {
			out.Series[i].Counts[d] = 0
		}
	}
	if sc.ServiceEnvIDs != nil && len(sc.ServiceEnvIDs) == 0 {
		return out, nil
	}
	// Filters become extra conditions on fixed expressions; only their values are parameters.
	args := []any{sc.OrgID, sc.envs(), from, to}
	cond := ""
	for _, f := range filters {
		e, ok := FirewallDimensions[f.Dim]
		if !ok {
			return out, fmt.Errorf("requestlog: unknown dimension %q", f.Dim)
		}
		args = append(args, f.Value)
		cond += " and " + e + " = $" + strconv.Itoa(len(args))
	}
	base := `from edge_requests where ` + where + cond
	nextArg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }

	sargs := slices.Clone(args)
	stepArg, nArg := nextArg(step.Seconds()), nextArg(n)
	rows, err := s.Pool.Query(ctx, `select least(floor(extract(epoch from ts - $3) / `+stepArg+`)::int, `+nArg+` - 1), fw_action, sum(w) `+
		base+` group by 1, 2`, args...)
	args = sargs
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var b int
		var action string
		var v *int64
		if err := rows.Scan(&b, &action, &v); err != nil {
			rows.Close()
			return out, err
		}
		if b < 0 || b >= n || !slices.Contains(Decisions, action) {
			continue
		}
		out.Series[b].Counts[action] += z(v)
		out.Totals[action] += z(v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	actCond := ""
	if len(actions) > 0 {
		actCond = " and fw_action = any(" + nextArg(actions) + ")"
	}
	keyCond := ""
	if group == "rule" {
		keyCond = " and fw_rule <> ''"
	}
	gargs := slices.Clone(args)
	rows, err = s.Pool.Query(ctx, `select `+expr+` as k, sum(w) `+base+actCond+keyCond+` group by 1 order by 2 desc, 1 limit 50`, gargs...)
	if err != nil {
		return out, err
	}
	index := map[string]int{}
	for rows.Next() {
		var g TrafficGroup
		var v *int64
		if err := rows.Scan(&g.Key, &v); err != nil {
			rows.Close()
			return out, err
		}
		g.Count = z(v)
		index[g.Key] = len(out.Groups)
		out.Groups = append(out.Groups, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out.Groups) == 0 {
		return out, err
	}
	keys := make([]string, 0, len(index))
	for k := range index {
		keys = append(keys, k)
	}
	args = gargs
	twelfth, keysArg := nextArg(to.Sub(from).Seconds()/12), nextArg(keys)
	rows, err = s.Pool.Query(ctx, `select k, least(floor(extract(epoch from ts - $3) / `+twelfth+`)::int, 11), sum(w)
		from (select `+expr+` as k, ts, w `+base+actCond+keyCond+`) q where k = any(`+keysArg+`) group by 1, 2`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var b int
		var v *int64
		if err := rows.Scan(&k, &b, &v); err != nil {
			return out, err
		}
		if i, ok := index[k]; ok && b >= 0 && b < 12 {
			out.Groups[i].Series[b] = z(v)
		}
	}
	return out, rows.Err()
}

// BotRow is one bot.
type BotRow struct {
	Name, Category string
	Verified       bool
	Count          int64
	Series         [12]int64
}

// BotBucket is one step of the bot series.
type BotBucket struct {
	T              int64
	Requests, Bots int64
}

// Bots is how much of a service environment's traffic is bots, and which.
type Bots struct {
	Total, BotRequests int64
	Series             []BotBucket
	Bots               []BotRow
}

// FirewallBots reads the bot traffic of a range.
func (s *Store) FirewallBots(ctx context.Context, sc Scope, from, to time.Time) (Bots, error) {
	step := Step(from, to)
	n := Buckets(from, to, step)
	out := Bots{Series: make([]BotBucket, n), Bots: []BotRow{}}
	for i := range out.Series {
		out.Series[i].T = from.Add(time.Duration(i) * step).Unix()
	}
	if sc.ServiceEnvIDs != nil && len(sc.ServiceEnvIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `select least(floor(extract(epoch from ts - $3) / $5)::int, $6 - 1), sum(w), sum(w) filter (where bot_name <> '')
		from edge_requests where `+where+` group by 1`, sc.OrgID, sc.envs(), from, to, step.Seconds(), n)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var b int
		var req, bots *int64
		if err := rows.Scan(&b, &req, &bots); err != nil {
			rows.Close()
			return out, err
		}
		if b < 0 || b >= n {
			continue
		}
		out.Series[b].Requests, out.Series[b].Bots = z(req), z(bots)
		out.Total += z(req)
		out.BotRequests += z(bots)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows, err = s.Pool.Query(ctx, `select bot_name, max(bot_category), bool_or(bot_verified),
		least(floor(extract(epoch from ts - $3) / $5)::int, 11), sum(w)
		from edge_requests where `+where+` and bot_name <> '' group by bot_name, 4`, sc.OrgID, sc.envs(), from, to, to.Sub(from).Seconds()/12)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	index := map[string]int{}
	for rows.Next() {
		var name, cat string
		var verified bool
		var b int
		var v *int64
		if err := rows.Scan(&name, &cat, &verified, &b, &v); err != nil {
			return out, err
		}
		i, ok := index[name]
		if !ok {
			i = len(out.Bots)
			index[name] = i
			out.Bots = append(out.Bots, BotRow{Name: name, Category: cat})
		}
		row := &out.Bots[i]
		row.Verified = row.Verified || verified
		row.Count += z(v)
		if b >= 0 && b < 12 {
			row.Series[b] += z(v)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	slices.SortFunc(out.Bots, func(a, b BotRow) int {
		if a.Count != b.Count {
			if a.Count > b.Count {
				return -1
			}
			return 1
		}
		if a.Name < b.Name {
			return -1
		}
		return 1
	})
	return out, nil
}
