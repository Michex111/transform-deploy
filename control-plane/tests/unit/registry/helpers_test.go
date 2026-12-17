package registry_test

import (
	"encoding/base64"
	"encoding/json"
)

func jsonB64(s string) (map[string]string, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	var m map[string]string
	return m, json.Unmarshal(b, &m)
}
