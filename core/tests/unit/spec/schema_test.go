package spec_test

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"

	"transform-deploy/core/spec"
	"transform-deploy/core/tests/support"
)

func compileSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(spec.SchemaJSON()))
	if err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("transform.schema.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("transform.schema.json")
	if err != nil {
		t.Fatalf("schema does not compile: %v", err)
	}
	return s
}

func validateAgainstSchema(t *testing.T, s *jsonschema.Schema, src string) error {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(src), &v); err != nil {
		t.Fatalf("yaml: %v", err)
	}
	js, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(js))
	if err != nil {
		t.Fatal(err)
	}
	return s.Validate(inst)
}

func TestSchemaAcceptsWhatParseAccepts(t *testing.T) {
	s := compileSchema(t)
	for name, src := range map[string]string{"monorepo fixture": support.MonorepoSpec, "base": base, "minimal": minimalContainer} {
		if err := validateAgainstSchema(t, s, src); err != nil {
			t.Errorf("%s: schema rejected a valid file: %v", name, err)
		}
	}
}

// Cases the schema can express. Parse must reject every one of them as well.
var schemaRejects = map[string]string{
	"unknown top-level key":  "version: 1\nservices: {a: {type: static, build: {image: x, command: y, output: z}}}\nextra: 1\n",
	"unknown service key":    "version: 1\nservices:\n  a:\n    type: container\n    watchs: []\n    run: {port: 1}\n",
	"missing type":           "version: 1\nservices:\n  a:\n    run: {port: 1}\n",
	"unknown type":           "version: 1\nservices:\n  a:\n    type: lambda\n",
	"container without port": "version: 1\nservices:\n  a:\n    type: container\n    run: {}\n",
	"container without run":  "version: 1\nservices:\n  a:\n    type: container\n",
	"container with image":   "version: 1\nservices:\n  a:\n    type: container\n    build: {image: x}\n    run: {port: 1}\n",
	"static with run":        "version: 1\nservices:\n  a:\n    type: static\n    build: {image: x, command: y, output: z}\n    run: {port: 1}\n",
	"static without output":  "version: 1\nservices:\n  a:\n    type: static\n    build: {image: x, command: y}\n",
	"static with dockerfile": "version: 1\nservices:\n  a:\n    type: static\n    build: {image: x, command: y, output: z, dockerfile: d}\n",
	"wrong version":          "version: 2\nservices:\n  a:\n    type: static\n    build: {image: x, command: y, output: z}\n",
	"bad service name":       "version: 1\nservices:\n  A:\n    type: static\n    build: {image: x, command: y, output: z}\n",
	"port out of range":      "version: 1\nservices:\n  a:\n    type: container\n    run: {port: 70000}\n",
	"two health probes":      "version: 1\nservices:\n  a:\n    type: container\n    run: {port: 1, health: {http: /x, tcp: true}}\n",
	"health without probe":   "version: 1\nservices:\n  a:\n    type: container\n    run: {port: 1, health: {timeout: 5s}}\n",
	"health path no slash":   "version: 1\nservices:\n  a:\n    type: container\n    run: {port: 1, health: {http: x}}\n",
	"duplicate secrets":      "version: 1\nservices:\n  a:\n    type: container\n    run: {port: 1, secrets: [A, A]}\n",
	"cpu too high":           "version: 1\nservices:\n  a:\n    type: container\n    run: {port: 1, resources: {cpu: 100}}\n",
}

func TestSchemaRejectsWhatParseRejects(t *testing.T) {
	s := compileSchema(t)
	names := make([]string, 0, len(schemaRejects))
	for n := range schemaRejects {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		src := schemaRejects[name]
		if err := validateAgainstSchema(t, s, src); err == nil {
			t.Errorf("%s: schema accepted it", name)
		}
		if r := spec.Parse([]byte(src)); !r.HasErrors() {
			t.Errorf("%s: Parse accepted it", name)
		}
	}
}

// The schema must list exactly the keys the Go types accept, so a new field
// cannot be added to one and forgotten in the other.
func TestSchemaKeysMatchTheGoTypes(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(spec.SchemaJSON(), &schema); err != nil {
		t.Fatal(err)
	}
	props := func(node any) []string {
		m, _ := node.(map[string]any)["properties"].(map[string]any)
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	defs := schema["$defs"].(map[string]any)
	run := defs["run"].(map[string]any)
	want := map[string][]string{
		"File":      props(schema),
		"Service":   props(defs["service"]),
		"Build":     props(defs["build"]),
		"Run":       props(run),
		"Health":    props(defs["health"]),
		"Resources": props(run["properties"].(map[string]any)["resources"]),
		"Disk":      props(run["properties"].(map[string]any)["disk"]),
		"Sleep":     props(run["properties"].(map[string]any)["sleep"]),
	}
	for typeName, schemaKeys := range want {
		goKeys := spec.YAMLKeys(typeName)
		sort.Strings(goKeys)
		if strings.Join(goKeys, ",") != strings.Join(schemaKeys, ",") {
			t.Errorf("%s: Go type has keys %v, schema has %v", typeName, goKeys, schemaKeys)
		}
	}
}
