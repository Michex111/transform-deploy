package spec

import (
	"encoding/json"
	"fmt"
	"sort"
)

// RuntimeHealth is how a deployment decides the new container is up.
type RuntimeHealth struct {
	Kind         string `json:"kind"` // http, tcp or docker
	Path         string `json:"path"`
	ExpectStatus int    `json:"expect_status"`
	TimeoutSecs  int64  `json:"timeout_secs"`
	IntervalSecs int64  `json:"interval_secs"`
}

// RuntimeSpec is the decoded form of Service.RuntimeSpecJSON, which is what
// decisions and deployments store: a deployment never needs the repository.
type RuntimeSpec struct {
	Port        int            `json:"port"`
	Health      *RuntimeHealth `json:"health"`
	NanoCPUs    int64          `json:"nano_cpus"`
	MemoryBytes int64          `json:"memory_bytes"`
	Secrets     []string       `json:"secrets"`
	// Command is the argument list that replaces the image's command; empty keeps the image's.
	Command []string `json:"command,omitempty"`
	// InstanceType is the size from the catalog, if one was chosen.
	InstanceType string `json:"instance_type,omitempty"`
	// Instances is how many copies run; 0 and 1 both mean one.
	Instances int `json:"instances,omitempty"`
	// DiskPath and DiskBytes are the persistent volume's mount point in the container and its size; empty and 0
	// mean the service has none.
	DiskPath  string `json:"disk_path,omitempty"`
	DiskBytes int64  `json:"disk_bytes,omitempty"`
}

// Count is how many instances the spec asks for: at least one.
func (rs RuntimeSpec) Count() int { return max(1, rs.Instances) }

// ParseRuntimeSpec decodes what RuntimeSpecJSON produced.
func ParseRuntimeSpec(raw []byte) (RuntimeSpec, error) {
	var rs RuntimeSpec
	if len(raw) == 0 {
		return rs, nil
	}
	var probe struct {
		V int `json:"v"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return rs, fmt.Errorf("runtime spec: %w", err)
	}
	if probe.V != canonVersion {
		return rs, fmt.Errorf("runtime spec: unknown version %d", probe.V)
	}
	if err := json.Unmarshal(raw, &rs); err != nil {
		return rs, fmt.Errorf("runtime spec: %w", err)
	}
	return rs, nil
}

// CanonicalJSON is the same document RuntimeSpecJSON produces for the service
// this was decoded from, byte for byte, whatever form the stored copy had. A
// database that stores JSON as jsonb reorders keys and adds spaces, so keys
// computed from stored copies must go through here.
func (rs RuntimeSpec) CanonicalJSON() []byte {
	c := canonRun{V: canonVersion, Port: rs.Port, NanoCPUs: rs.NanoCPUs, MemoryBytes: rs.MemoryBytes, Secrets: []string{}, Command: rs.Command, InstanceType: rs.InstanceType, DiskPath: rs.DiskPath, DiskBytes: rs.DiskBytes}
	if rs.Instances > 1 {
		c.Instances = rs.Instances
	}
	if rs.Health != nil {
		c.Health = &canonHealth{Kind: rs.Health.Kind, Path: rs.Health.Path, ExpectStatus: rs.Health.ExpectStatus,
			TimeoutSecs: rs.Health.TimeoutSecs, IntervalSecs: rs.Health.IntervalSecs}
	}
	c.Secrets = append(c.Secrets, rs.Secrets...)
	sort.Strings(c.Secrets)
	return marshal(c)
}
