// Package sandbox holds what a sandbox may be (sizes, runtimes, timeouts, variables) and the Runtime that starts
// one on a host. A sandbox is a hardened container for code nobody has reviewed yet: the agent drops every
// capability but a few, runs an init, keeps it on a network of the organization's sandboxes only, and can use a
// stronger OCI runtime (gVisor) where the host has one.
package sandbox

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The sizes and timeouts the dashboard offers (web/src/lib/sandbox.ts).
var (
	VCPUs      = []int{1, 2, 4, 8}
	MemoryGB   = []int{1, 2, 4, 8, 16}
	Timeouts   = []int{5, 15, 30, 60, 180, 300}
	Extensions = []int{15, 30, 60}
)

const (
	// MaxPorts is how many ports a sandbox may expose.
	MaxPorts = 4
	// MaxEnv is how many variables it may have.
	MaxEnv = 20
	// Workdir is where shells start and a repository is cloned.
	Workdir = "/workspace"
	// DefaultRuntime, DefaultVCPU, DefaultMemoryGB and DefaultTimeout are what a sandbox gets when it asks for nothing.
	DefaultRuntime  = "node22"
	DefaultVCPU     = 2
	DefaultMemoryGB = 4
	DefaultTimeout  = 30
)

// Image is one of the images a sandbox can start from (its "runtime" in the API).
type Image struct {
	ID    string
	Image string
}

// Runtimes is the configured set, in order.
type Runtimes []Image

// DefaultRuntimes are the images behind the dashboard's runtimes. buildpack-deps:noble is Ubuntu 24.04 with git.
const DefaultRuntimes = "node22=node:22-bookworm,python312=python:3.12-bookworm,ubuntu=buildpack-deps:noble"

// ParseRuntimes reads CP_SANDBOX_RUNTIMES: id=image,id=image.
func ParseRuntimes(s string) (Runtimes, error) {
	var out Runtimes
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, image, ok := strings.Cut(part, "=")
		id, image = strings.TrimSpace(id), strings.TrimSpace(image)
		if !ok || id == "" || image == "" || strings.ContainsAny(image, " \t") {
			return nil, fmt.Errorf("CP_SANDBOX_RUNTIMES: %q is not id=image", part)
		}
		if _, dup := out.Image(id); dup {
			return nil, fmt.Errorf("CP_SANDBOX_RUNTIMES: %s is listed twice", id)
		}
		out = append(out, Image{ID: id, Image: image})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("CP_SANDBOX_RUNTIMES: at least one runtime is required")
	}
	return out, nil
}

// Image is the image of a runtime.
func (r Runtimes) Image(id string) (string, bool) {
	for _, x := range r {
		if x.ID == id {
			return x.Image, true
		}
	}
	return "", false
}

var (
	reName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)
	reRepo   = regexp.MustCompile(`^https://[^\s/]+/[^\s]+$`)
	reEnvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	reRef    = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

// NameError says what is wrong with a sandbox's or a snapshot's name ("" when nothing is).
func NameError(n string) string {
	if reName.MatchString(n) {
		return ""
	}
	return "Use up to 32 letters, numbers, - and _, starting with a letter or number."
}

// RepoError says what is wrong with a repository address.
func RepoError(u string) string {
	if u == "" || reRepo.MatchString(u) {
		return ""
	}
	return "Use an https address, like https://github.com/acme/app."
}

// RefError says what is wrong with a branch, tag or commit to check out. It becomes an argument of git, so it
// may not start with a dash.
func RefError(ref string) string {
	if ref == "" || (reRef.MatchString(ref) && !strings.HasPrefix(ref, "-") && !strings.Contains(ref, "..")) {
		return ""
	}
	return "Use a branch, tag or commit: letters, digits, . _ / and -."
}

// PortsError says what is wrong with the ports to expose.
func PortsError(ports []int) string {
	if len(ports) > MaxPorts {
		return "Check the ports."
	}
	seen := map[int]bool{}
	for _, p := range ports {
		if p < 1 || p > 65535 || seen[p] {
			return "Check the ports."
		}
		seen[p] = true
	}
	return ""
}

// EnvInput is a variable as it is sent: a secret sent without a value keeps the one it has.
type EnvInput struct {
	Key    string
	Value  *string
	Secret bool
}

// EnvError says what is wrong with a set of variables, in the dashboard's words.
func EnvError(env []EnvInput) string {
	if len(env) > MaxEnv {
		return "At most " + strconv.Itoa(MaxEnv) + " variables."
	}
	seen := map[string]bool{}
	for _, v := range env {
		switch {
		case !reEnvKey.MatchString(v.Key):
			return "“" + v.Key + "” is not a valid name. Use letters, digits and _, not starting with a digit."
		case len(v.Key) > 128:
			return v.Key + " is longer than 128 characters."
		case strings.HasPrefix(strings.ToUpper(v.Key), "TRANSFORM_"):
			return "Names starting with TRANSFORM_ are reserved."
		case seen[v.Key]:
			return v.Key + " is listed twice."
		case v.Value != nil && len([]rune(*v.Value)) > 4096:
			return "The value of " + v.Key + " is longer than 4096 characters."
		case v.Value != nil && strings.ContainsRune(*v.Value, 0):
			return "The value of " + v.Key + " holds a NUL character."
		}
		seen[v.Key] = true
	}
	return ""
}

// EnvVar is a variable as it is kept: a secret's value sealed with the organization's data key.
type EnvVar struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Sealed []byte `json:"sealed,omitempty"`
	Secret bool   `json:"secret"`
}

// ParseEnv reads the stored variables.
func ParseEnv(raw []byte) []EnvVar {
	var out []EnvVar
	_ = json.Unmarshal(raw, &out)
	return out
}

// Keep turns what was sent into what is kept: secrets are sealed, and a secret sent without a value keeps the
// one it had (or is empty when it had none).
func Keep(had []EnvVar, in []EnvInput, seal func(key string, value []byte) ([]byte, error)) ([]EnvVar, error) {
	old := map[string]EnvVar{}
	for _, v := range had {
		old[v.Key] = v
	}
	out := make([]EnvVar, 0, len(in))
	for _, v := range in {
		value := ""
		if v.Value != nil {
			value = *v.Value
		}
		if !v.Secret {
			if v.Value == nil {
				if o, ok := old[v.Key]; ok && !o.Secret {
					value = o.Value
				}
			}
			out = append(out, EnvVar{Key: v.Key, Value: value})
			continue
		}
		if o, ok := old[v.Key]; ok && o.Secret && v.Value == nil {
			out = append(out, o)
			continue
		}
		sealed, err := seal(v.Key, []byte(value))
		if err != nil {
			return nil, err
		}
		out = append(out, EnvVar{Key: v.Key, Sealed: sealed, Secret: true})
	}
	return out, nil
}

// Environ is KEY=VALUE for every variable, secrets opened, for a command in the sandbox.
func Environ(env []EnvVar, open func(key string, sealed []byte) ([]byte, error)) ([]string, error) {
	out := make([]string, 0, len(env))
	for _, v := range env {
		value := v.Value
		if v.Secret {
			if len(v.Sealed) == 0 {
				value = ""
			} else {
				b, err := open(v.Key, v.Sealed)
				if err != nil {
					return nil, err
				}
				value = string(b)
			}
		}
		out = append(out, v.Key+"="+value)
	}
	return out, nil
}

// Size checks a size: the vCPUs and memory offered, and at least 1 GB per vCPU.
func Size(vcpu, memoryGB int) string {
	switch {
	case !slices.Contains(VCPUs, vcpu):
		return "vCPUs can be " + join(VCPUs) + "."
	case !slices.Contains(MemoryGB, memoryGB):
		return "Memory can be " + join(MemoryGB) + " GB."
	case memoryGB < vcpu:
		return "Give each vCPU at least 1 GB of memory."
	}
	return ""
}

func join(l []int) string {
	s := make([]string, len(l))
	for i, v := range l {
		s[i] = strconv.Itoa(v)
	}
	return strings.Join(s, ", ")
}

// MaskURL hides the credentials an address may carry (https://user:token@host/...), for logs.
func MaskURL(u string) string {
	rest, ok := strings.CutPrefix(u, "https://")
	if !ok {
		return u
	}
	host, path, _ := strings.Cut(rest, "/")
	if i := strings.LastIndex(host, "@"); i >= 0 {
		return "https://***@" + host[i+1:] + "/" + path
	}
	return u
}

// Userinfo is the credentials part of an address ("" when it has none), so that it can be masked wherever git
// repeats it.
func Userinfo(u string) string {
	rest, ok := strings.CutPrefix(u, "https://")
	if !ok {
		return ""
	}
	host, _, _ := strings.Cut(rest, "/")
	if i := strings.LastIndex(host, "@"); i >= 0 {
		return host[:i]
	}
	return ""
}
