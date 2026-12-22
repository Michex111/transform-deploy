package api_test

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/api/apigen"
	"transform-deploy/control-plane/tests/support"
)

// sample makes a value that satisfies a schema: the least that the request validator accepts, so that what answers is
// the handler (and its role check), not the validator.
func sample(s *openapi3.SchemaRef, depth int) any {
	if s == nil || s.Value == nil || depth > 6 {
		return nil
	}
	v := s.Value
	if len(v.AllOf) > 0 {
		out := map[string]any{}
		for _, part := range v.AllOf {
			if m, ok := sample(part, depth+1).(map[string]any); ok {
				for k, x := range m {
					out[k] = x
				}
			}
		}
		return out
	}
	if len(v.OneOf) > 0 {
		return sample(v.OneOf[0], depth+1)
	}
	if len(v.AnyOf) > 0 {
		return sample(v.AnyOf[0], depth+1)
	}
	if len(v.Enum) > 0 {
		return v.Enum[0]
	}
	if v.Default != nil {
		return v.Default
	}
	switch {
	case v.Type.Is("object") || len(v.Properties) > 0:
		out := map[string]any{}
		for _, name := range v.Required {
			out[name] = sample(v.Properties[name], depth+1)
		}
		// A body that must say something: its first properties, in name order.
		names := make([]string, 0, len(v.Properties))
		for name := range v.Properties {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if uint64(len(out)) >= v.MinProps {
				break
			}
			if _, ok := out[name]; !ok {
				out[name] = sample(v.Properties[name], depth+1)
			}
		}
		return out
	case v.Type.Is("array"):
		out := []any{}
		for range v.MinItems {
			out = append(out, sample(v.Items, depth+1))
		}
		return out
	case v.Type.Is("integer"), v.Type.Is("number"):
		if v.Min != nil {
			return *v.Min
		}
		return 1
	case v.Type.Is("boolean"):
		return false
	case v.Type.Is("string"):
		switch v.Format {
		case "uuid":
			return uuid.NewString()
		case "date-time":
			return time.Now().UTC().Format(time.RFC3339)
		case "email":
			return "someone@example.com"
		case "uri", "url":
			return "https://example.com/x"
		}
		s := "x1"
		if v.Pattern != "" {
			for _, try := range []string{"x1", "X1", "XA", "x", "1", "a-b", "/x", "x.example.com", "1.2.3.4/32", "*"} {
				if ok, _ := regexp.MatchString(v.Pattern, try); ok {
					s = try
					break
				}
			}
		}
		for uint64(len(s)) < v.MinLength {
			s += "x"
		}
		return s
	}
	return nil
}

var roleRank = map[string]int{"viewer": 0, "developer": 1, "admin": 2, "owner": 3}

// Every operation under an organization refuses each role below the one it declares (x-min-role) with 403
// insufficient_role, and the declared role is not refused for its role. The request carries a body the validator
// accepts, so the handler's own check is what answers.
func TestEveryOperationRefusesTheRolesBelowItsOwn(t *testing.T) {
	w := newWorldWith(t, support.WithEnv("CP_RATE_HEAVY_PER_MIN", "0"), support.WithEnv("CP_RATE_API_PER_MIN", "0"))
	sw, err := apigen.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	byRole := map[string]*actor{"viewer": w.viewer, "developer": w.dev, "admin": w.admin, "owner": w.owner}
	type call struct {
		id, method, path, role string
		body                   any
	}
	var calls []call
	for path, item := range sw.Paths.Map() {
		if !strings.HasPrefix(path, "/api/v1/orgs/{org}") {
			continue
		}
		for method, op := range item.Operations() {
			role, _ := op.Extensions["x-min-role"].(string)
			if _, ok := roleRank[role]; !ok {
				continue // platform administrators: tested with the hosts and suspension
			}
			p := strings.ReplaceAll(path, "{org}", "alpha")
			p = strings.ReplaceAll(p, "{project_id}", w.alphaProject.String())
			p = strings.ReplaceAll(p, "{repo_id}", "1") // GitHub's own ids are numbers
			p = strings.ReplaceAll(p, "{key}", "SOME_KEY")
			p = regexp.MustCompile(`\{[^}]+\}`).ReplaceAllStringFunc(p, func(string) string { return uuid.NewString() })
			var body any
			if op.RequestBody != nil && op.RequestBody.Value != nil {
				if mt := op.RequestBody.Value.Content.Get("application/json"); mt != nil {
					body = sample(mt.Schema, 0)
				}
			}
			// Query parameters the validator requires.
			var q []string
			for _, prm := range op.Parameters {
				if prm.Value != nil && prm.Value.In == "query" && prm.Value.Required {
					q = append(q, prm.Value.Name+"="+fmt.Sprint(sample(prm.Value.Schema, 0)))
				}
			}
			if len(q) > 0 {
				p += "?" + strings.Join(q, "&")
			}
			calls = append(calls, call{op.OperationID, method, p, role, body})
		}
	}
	// Reads first, and what removes things last, so that nothing a later call needs is gone.
	order := map[string]int{"GET": 0, "PUT": 1, "PATCH": 1, "POST": 2, "DELETE": 3}
	sort.Slice(calls, func(i, j int) bool {
		if order[calls[i].method] != order[calls[j].method] {
			return order[calls[i].method] < order[calls[j].method]
		}
		return calls[i].id < calls[j].id
	})
	if len(calls) < 110 {
		t.Fatalf("only %d operations under an organization", len(calls))
	}
	var bad []string
	for _, c := range calls {
		for role, rank := range roleRank {
			if rank >= roleRank[c.role] {
				continue
			}
			r := byRole[role].Do(c.method, c.path, c.body)
			if r.Status != 403 || !strings.Contains(r.Body, "insufficient_role") {
				bad = append(bad, fmt.Sprintf("%s as %s (needs %s): %d %s", c.id, role, c.role, r.Status, oneLine(r.Body)))
			}
		}
	}
	for _, c := range calls {
		if c.id == "deleteOrg" || c.id == "leaveOrg" || c.id == "transferOwnership" {
			continue // the organization is needed by every other call
		}
		r := byRole[c.role].Do(c.method, c.path, c.body)
		if r.Status == 403 && strings.Contains(r.Body, "insufficient_role") {
			bad = append(bad, fmt.Sprintf("%s as %s, its own role: refused", c.id, c.role))
		}
		if r.Status >= 500 && r.Status != 503 && !strings.Contains(r.Body, "github_not_configured") {
			bad = append(bad, fmt.Sprintf("%s as %s: %d %s", c.id, c.role, r.Status, oneLine(r.Body)))
		}
	}
	slices.Sort(bad)
	if len(bad) > 0 {
		t.Fatalf("%d of %d operations:\n%s", len(bad), len(calls), strings.Join(bad, "\n"))
	}
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
