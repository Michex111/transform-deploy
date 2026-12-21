package api_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"transform-deploy/control-plane/internal/api/apigen"
)

// The `planned` marks in openapi.yaml are the ledger of what this server does not serve yet. An operation is marked
// exactly when its method is still a 501 stub in internal/api/stubs_*.go, so the ledger, the stubs and the dashboard's
// contract test can never disagree.
func TestAnOperationIsPlannedExactlyWhenItsHandlerIsAStub(t *testing.T) {
	sw, err := apigen.GetSwagger()
	if err != nil {
		t.Fatal(err)
	}
	planned := map[string]bool{}
	for _, item := range sw.Paths.Map() {
		for _, op := range item.Operations() {
			name := strings.ToUpper(op.OperationID[:1]) + op.OperationID[1:]
			status, _ := op.Extensions["x-status"].(string)
			tagged := false
			for _, tag := range op.Tags {
				if tag == "planned" {
					tagged = true
				}
			}
			if tagged != (status == "planned") {
				t.Errorf("%s: the tag `planned` and `x-status: planned` must come and go together", op.OperationID)
			}
			if tagged {
				planned[name] = true
			}
		}
	}

	stubs := map[string]bool{}
	files, err := filepath.Glob("../../../internal/api/stubs_*.go")
	if err != nil {
		t.Fatal(err)
	}
	method := regexp.MustCompile(`(?m)^func \(s \*Server\) (\w+)\(`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range method.FindAllStringSubmatch(string(b), -1) {
			stubs[m[1]] = true
		}
	}

	var missing, extra []string
	for n := range planned {
		if !stubs[n] {
			missing = append(missing, n)
		}
	}
	for n := range stubs {
		if !planned[n] {
			extra = append(extra, n)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("marked planned but served by a real handler (remove the marks): %v", missing)
	}
	if len(extra) > 0 {
		t.Errorf("a 501 stub but not marked planned (mark it, or write the handler): %v", extra)
	}
}
