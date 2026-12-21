package traces_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"transform-deploy/control-plane/internal/traces"
)

func TestTokensNameTheirServiceEnvironment(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	se := uuid.New()
	tok := traces.Token(key, se)
	if got, ok := traces.ParseToken(key, tok); !ok || got != se || len(tok) != 69 {
		t.Fatalf("%q %v %v", tok, got, ok)
	}
	other := traces.Token(key, uuid.New())
	forged := tok[:37] + other[37:]
	for _, bad := range []string{forged, tok[:68], "otlp_x", "", traces.Token([]byte(strings.Repeat("j", 32)), se)} {
		if _, ok := traces.ParseToken(key, bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestTheSearchGrammar(t *testing.T) {
	terms, err := traces.Parse(`service:postgres status:error duration>100 "check out"`)
	if err != nil || len(terms) != 4 || terms[3].Value != "check out" {
		t.Fatalf("%v %+v", err, terms)
	}
	for q, want := range map[string]string{
		"duration:5":  "duration needs > or <",
		"color:red":   "“color” is not something spans can be searched by.",
		"span>3":      "span takes a value after a colon",
		"service:":    "service needs a value.",
		"duration>ab": "duration needs",
	} {
		if _, err := traces.Parse(q); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", q, err)
		}
	}
	s := traces.Span{TraceID: "abcd", Name: "SELECT orders", Service: "Postgres", Kind: "client", Status: "error", DurationMS: 120}
	root := traces.Root{Method: "GET", Route: "/v1/orders/:id", Path: "/v1/orders/42"}
	for q, want := range map[string]bool{
		"service:postgres status:error duration>100": true, "orders": true, "duration<100": false, "method:get": true,
		"route:orders/:id": true, "trace:ab": true, "trace:cd": false, "kind:server": false, "path:/v1/orders/42": true,
	} {
		terms, err := traces.Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		if got := traces.Match(s, root, terms); got != want {
			t.Errorf("%q: %v", q, got)
		}
	}
}
