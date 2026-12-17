package spec

import _ "embed"

//go:embed transform.schema.json
var schemaJSON []byte

// SchemaJSON is the JSON Schema for transform.yaml, for editor autocompletion
// and for serving from the API. Parse is the authority; the schema is a subset
// of its checks, and a test keeps its keys in step with the Go types.
func SchemaJSON() []byte { return append([]byte(nil), schemaJSON...) }
