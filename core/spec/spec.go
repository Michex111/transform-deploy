package spec

import (
	"fmt"
	"sort"
)

// FileName is where the spec lives, at the repository root.
const FileName = "transform.yaml"

// Limits. They keep a hostile or careless file from becoming expensive.
const (
	MaxFileBytes     = 256 << 10
	MaxServices      = 50
	MaxWatchPatterns = 100
	MaxArgs          = 50
	MaxSecrets       = 100
	// MaxInstances is the most copies of a service the format allows; the plan's own cap is lower.
	MaxInstances  = 100
	MaxValueBytes = 4 << 10
)

// Service types.
const (
	TypeContainer = "container"
	TypeStatic    = "static"
)

// File is the parsed transform.yaml.
type File struct {
	Version  int                 `yaml:"version" json:"version"`
	Services map[string]*Service `yaml:"services" json:"services"`
}

// Names returns the service names in sorted order.
func (f *File) Names() []string {
	names := make([]string, 0, len(f.Services))
	for n := range f.Services {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Service is one deployable unit of a repository.
type Service struct {
	Type  string   `yaml:"type" json:"type"`
	Watch []string `yaml:"watch" json:"watch"`
	Build Build    `yaml:"build" json:"build"`
	Run   Run      `yaml:"run" json:"run"`
}

// Build says how to produce the artifact. Container services use Context,
// Dockerfile, Target and Args; static services use Image, Command and Output.
// All paths are relative to the repository root.
type Build struct {
	Context    string            `yaml:"context" json:"context"`
	Dockerfile string            `yaml:"dockerfile" json:"dockerfile"`
	Target     string            `yaml:"target" json:"target"`
	Args       map[string]string `yaml:"args" json:"args"`

	Image   string `yaml:"image" json:"image"`
	Command string `yaml:"command" json:"command"`
	Output  string `yaml:"output" json:"output"`
}

// Run says how to run a container service. It does not affect the build.
type Run struct {
	Port int `yaml:"port" json:"port"`
	// Command replaces the image's default command. It is split into arguments the way a shell would
	// split it (quotes and backslashes), but never run through a shell: there is no expansion.
	Command   string    `yaml:"command" json:"command"`
	Health    *Health   `yaml:"health" json:"health"`
	Resources Resources `yaml:"resources" json:"resources"`
	Secrets   []string  `yaml:"secrets" json:"secrets"`
	// InstanceType names a size from the platform's catalog ("starter"). It sets the CPU and memory of each
	// instance; explicit resources must fit within it. Empty means no size: the container is unlimited unless
	// resources say otherwise.
	InstanceType string `yaml:"instance_type" json:"instance_type"`
	// Instances is how many copies run, each on its own container. 0 means 1.
	Instances int `yaml:"instances" json:"instances"`
	// Disk is storage that outlives deployments: a volume mounted into the container. A service with a
	// disk runs one instance, on the host that holds the volume.
	Disk *Disk `yaml:"disk" json:"disk"`
	// Sleep says whether an idle service sleeps and after how long. Nil means the platform's default (it sleeps after
	// 15 minutes). It is applied by the edge and the control plane as soon as it changes, without a deployment, so it
	// is not part of the runtime spec or the release key.
	Sleep *Sleep `yaml:"sleep" json:"sleep"`
}

// Sleep is when an idle container service is put to sleep: its container is paused, and the next request wakes it.
type Sleep struct {
	// Enabled is nil for the default (on).
	Enabled *bool `yaml:"enabled" json:"enabled"`
	// After is the idle minutes before it sleeps, one of SleepAfterChoices; 0 means DefaultSleepAfterMin.
	After int `yaml:"after" json:"after"`
}

// Sleep defaults and choices (web/docs/run/sleep-and-wake.md).
const DefaultSleepAfterMin = 15

// SleepAfterChoices are the idle times a service may sleep after, in minutes.
var SleepAfterChoices = []int{5, 10, 15, 30, 60}

// SleepConfig is whether the service sleeps when idle and after how many minutes, with the defaults applied. The
// plan's caps (always-on, the longest wait) are the control plane's, applied on top.
func (s *Service) SleepConfig() (enabled bool, afterMin int) {
	enabled, afterMin = true, DefaultSleepAfterMin
	if sl := s.Run.Sleep; sl != nil {
		if sl.Enabled != nil {
			enabled = *sl.Enabled
		}
		if sl.After != 0 {
			afterMin = sl.After
		}
	}
	return enabled, afterMin
}

// Disk is a persistent volume. Size is like Resources.Memory: "10Gi", or bytes.
type Disk struct {
	MountPath string `yaml:"mount_path" json:"mount_path"`
	Size      string `yaml:"size" json:"size"`
}

// Health selects exactly one probe. Timeout and Interval are durations such as "60s".
type Health struct {
	HTTP         string `yaml:"http" json:"http"`
	TCP          bool   `yaml:"tcp" json:"tcp"`
	Docker       bool   `yaml:"docker" json:"docker"`
	ExpectStatus int    `yaml:"expect_status" json:"expect_status"`
	Timeout      string `yaml:"timeout" json:"timeout"`
	Interval     string `yaml:"interval" json:"interval"`
}

// Resources are per-container limits. CPU is in cores; Memory is "512Mi", "1Gi" or bytes.
type Resources struct {
	CPU    float64 `yaml:"cpu" json:"cpu"`
	Memory string  `yaml:"memory" json:"memory"`
}

// Severity of an Issue.
type Severity string

// Severities.
const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Issue is a problem found in the file, with its position.
type Issue struct {
	Severity Severity
	Line     int // 1-based; 0 if unknown
	Col      int // 1-based; 0 if unknown
	Path     string
	Message  string
}

// Format renders the issue as "file:line:col: severity: path: message".
func (i Issue) Format(file string) string {
	pos := file
	if i.Line > 0 {
		pos = fmt.Sprintf("%s:%d", file, i.Line)
		if i.Col > 0 {
			pos = fmt.Sprintf("%s:%d", pos, i.Col)
		}
	}
	if i.Path != "" {
		return fmt.Sprintf("%s: %s: %s: %s", pos, i.Severity, i.Path, i.Message)
	}
	return fmt.Sprintf("%s: %s: %s", pos, i.Severity, i.Message)
}

// String renders the issue for transform.yaml.
func (i Issue) String() string { return i.Format(FileName) }

// Result is what Parse returns. File is only safe to use when HasErrors is false.
type Result struct {
	File   *File
	Issues []Issue
	loc    locator
}

// Position returns the line and column of a path in the parsed file, for
// callers that report their own problems about it. Path elements are map keys
// (string) and list indexes (int); a path that does not exist yields the
// position of the deepest part that does.
func (r *Result) Position(path ...any) (line, col int) { return r.loc.find(path...) }

// HasErrors reports whether any issue is an error.
func (r *Result) HasErrors() bool {
	for _, i := range r.Issues {
		if i.Severity == Error {
			return true
		}
	}
	return false
}

// Errors returns only the errors; Warnings only the warnings.
func (r *Result) Errors() []Issue   { return r.filter(Error) }
func (r *Result) Warnings() []Issue { return r.filter(Warning) }

func (r *Result) filter(s Severity) []Issue {
	var out []Issue
	for _, i := range r.Issues {
		if i.Severity == s {
			out = append(out, i)
		}
	}
	return out
}
