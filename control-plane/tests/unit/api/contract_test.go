package api_test

import (
	"regexp"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/api/apigen"
)

// Every operation of the contract is served (the server implements apigen.StrictServerInterface, which the compiler
// checks) and none is marked as only planned. Each declares the least role that may call it, and an operation under
// an organization names one of the organization's roles; the RBAC matrix test (tests/integration/api) holds the
// server to it.
func TestEveryOperationIsServedAndDeclaresItsRole(t *testing.T) {
	sw, err := apigen.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	orgRoles := map[string]bool{"viewer": true, "developer": true, "admin": true, "owner": true}
	n := 0
	summaryRole := regexp.MustCompile(`\((viewer|developer|admin|owner)\b`)
	for path, item := range sw.Paths.Map() {
		for method, op := range item.Operations() {
			n++
			if status, _ := op.Extensions["x-status"].(string); status != "" {
				t.Errorf("%s: x-status %q (every operation is served)", op.OperationID, status)
			}
			for _, tag := range op.Tags {
				if tag == "planned" {
					t.Errorf("%s: tagged planned", op.OperationID)
				}
			}
			role, _ := op.Extensions["x-min-role"].(string)
			switch {
			case strings.HasPrefix(path, "/api/v1/auth/"):
				if role != "public" {
					t.Errorf("%s: x-min-role %q (signing in needs none: public)", op.OperationID, role)
				}
			case strings.HasPrefix(path, "/api/v1/orgs/{org}") && !orgRoles[role] && role != "platform_admin":
				t.Errorf("%s %s: x-min-role %q is not a role of the organization", method, path, role)
			case !strings.HasPrefix(path, "/api/v1/orgs/{org}") && role != "user" && role != "platform_admin":
				t.Errorf("%s %s: x-min-role %q (user or platform_admin outside an organization)", method, path, role)
			}
			if m := summaryRole.FindStringSubmatch(op.Summary); m != nil && orgRoles[role] && m[1] != role {
				t.Errorf("%s: the summary says %s, x-min-role %s", op.OperationID, m[1], role)
			}
		}
	}
	if n < 180 {
		t.Fatalf("only %d operations", n)
	}
	for _, tag := range sw.Tags {
		if tag.Name == "planned" {
			t.Error("the tag planned is still declared")
		}
	}
}
