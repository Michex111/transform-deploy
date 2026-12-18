package spec

import (
	"bytes"
	"encoding/json"
	"math"
	"path"
	"sort"
	"time"
)

// The canonical forms below feed cache keys. Anything that changes them
// invalidates every cached build, so changes need a version bump.
const canonVersion = 1

// ContextDir is the cleaned build context directory ("." for the repo root).
func (s *Service) ContextDir() string {
	if s.Type != TypeContainer {
		return "."
	}
	if s.Build.Context == "" {
		return "."
	}
	return path.Clean(s.Build.Context)
}

// DockerfilePath is the cleaned, repo-relative Dockerfile path (container services).
func (s *Service) DockerfilePath() string {
	if s.Type != TypeContainer {
		return ""
	}
	if s.Build.Dockerfile == "" {
		return path.Join(s.ContextDir(), "Dockerfile")
	}
	return path.Clean(s.Build.Dockerfile)
}

// EffectiveWatch is the watch list with the default applied.
func (s *Service) EffectiveWatch() []string {
	if len(s.Watch) > 0 {
		return s.Watch
	}
	if ctx := s.ContextDir(); ctx != "." {
		return []string{ctx + "/**"}
	}
	return []string{"**"}
}

func (s *Service) defaultWatchIsWholeRepo() bool {
	return len(s.Watch) == 0 && s.ContextDir() == "."
}

// ImplicitInputs are files that always count as inputs, whether or not the
// watch list matches them: the Dockerfile and its ignore files.
func (s *Service) ImplicitInputs() []string {
	if s.Type != TypeContainer {
		return nil
	}
	df := s.DockerfilePath()
	set := map[string]bool{
		df:                   true,
		df + ".dockerignore": true,
		path.Join(s.ContextDir(), ".dockerignore"): true,
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

type canonBuild struct {
	V          int               `json:"v"`
	Type       string            `json:"type"`
	Context    string            `json:"context"`
	Dockerfile string            `json:"dockerfile"`
	Target     string            `json:"target"`
	Args       map[string]string `json:"args"`
	Image      string            `json:"image"`
	Command    string            `json:"command"`
	Output     string            `json:"output"`
}

// BuildSpecJSON is the canonical JSON of everything that decides what the
// build produces, with defaults applied. Comments, key order and the
// run section do not affect it.
func (s *Service) BuildSpecJSON() []byte {
	c := canonBuild{V: canonVersion, Type: s.Type, Args: map[string]string{}}
	switch s.Type {
	case TypeContainer:
		c.Context = s.ContextDir()
		c.Dockerfile = s.DockerfilePath()
		c.Target = s.Build.Target
		for k, v := range s.Build.Args {
			c.Args[k] = v
		}
	case TypeStatic:
		c.Image = s.Build.Image
		c.Command = s.Build.Command
		c.Output = path.Clean(s.Build.Output)
	}
	return marshal(c)
}

type canonHealth struct {
	Kind         string `json:"kind"`
	Path         string `json:"path"`
	ExpectStatus int    `json:"expect_status"`
	TimeoutSecs  int64  `json:"timeout_secs"`
	IntervalSecs int64  `json:"interval_secs"`
}

type canonRun struct {
	V           int          `json:"v"`
	Port        int          `json:"port"`
	Health      *canonHealth `json:"health"`
	NanoCPUs    int64        `json:"nano_cpus"`
	MemoryBytes int64        `json:"memory_bytes"`
	Secrets     []string     `json:"secrets"`
	// Command is left out when empty, so a service without one has the same canonical form (and the
	// same cache keys) as before the field existed.
	Command []string `json:"command,omitempty"`
	// InstanceType and Instances are left out when unset or 1, for the same reason.
	InstanceType string `json:"instance_type,omitempty"`
	Instances    int    `json:"instances,omitempty"`
	// The disk is left out when there is none, for the same reason.
	DiskPath  string `json:"disk_path,omitempty"`
	DiskBytes int64  `json:"disk_bytes,omitempty"`
}

// RuntimeSpecJSON is the canonical JSON of how the service runs. It is
// independent of the build, so changing a port or limit redeploys without rebuilding.
func (s *Service) RuntimeSpecJSON() []byte {
	c := canonRun{V: canonVersion, Port: s.Run.Port, Secrets: []string{}, InstanceType: s.Run.InstanceType}
	if s.Run.Instances > 1 {
		c.Instances = s.Run.Instances
	}
	if d := s.Run.Disk; d != nil {
		c.DiskPath = path.Clean(d.MountPath)
		if n, err := ParseMemory(d.Size); err == nil {
			c.DiskBytes = n
		}
	}
	if s.Run.Command != "" {
		// A command that cannot be split is a validation error, which stops it from getting this far.
		c.Command, _ = SplitCommand(s.Run.Command)
	}
	if h := s.Run.Health; h != nil {
		ch := &canonHealth{ExpectStatus: h.ExpectStatus,
			TimeoutSecs:  int64(DefaultHealthTimeout / time.Second),
			IntervalSecs: int64(DefaultHealthInterval / time.Second)}
		switch {
		case h.HTTP != "":
			ch.Kind, ch.Path = "http", h.HTTP
		case h.TCP:
			ch.Kind = "tcp"
		default:
			ch.Kind = "docker"
		}
		if d, err := ParseDuration(h.Timeout); err == nil && h.Timeout != "" {
			ch.TimeoutSecs = int64(d / time.Second)
		}
		if d, err := ParseDuration(h.Interval); err == nil && h.Interval != "" {
			ch.IntervalSecs = int64(d / time.Second)
		}
		c.Health = ch
	}
	if s.Run.Resources.CPU > 0 {
		c.NanoCPUs = int64(math.Round(s.Run.Resources.CPU * 1e9))
	}
	if m := s.Run.Resources.Memory; m != "" {
		if n, err := ParseMemory(m); err == nil {
			c.MemoryBytes = n
		}
	}
	seen := map[string]bool{}
	for _, name := range s.Run.Secrets {
		if !seen[name] {
			seen[name] = true
			c.Secrets = append(c.Secrets, name)
		}
	}
	sort.Strings(c.Secrets)
	return marshal(c)
}

func marshal(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic("spec: canonical marshal: " + err.Error()) // only fixed, encodable types reach here
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}
