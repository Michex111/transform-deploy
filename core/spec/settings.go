package spec

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// A setting is one value of a service that can be changed outside transform.yaml, for one
// environment. transform.yaml stays the base; overrides are layered on top of it by
// ApplyOverrides, and Describe says which layer each value comes from.
//
// Settings are text, as people type them ("run.port=8080"); each setting parses its own value.
// Adding a setting is adding one entry to the list below: the API, the pipeline and the command
// line all work from it.
type Setting struct {
	Key  string
	Doc  string
	Kind string // string, int, number or bool: what the value looks like
	// Default is what is in force when neither transform.yaml nor an override sets it ("" for none).
	Default string
	// Live settings take effect as soon as they change, without a deployment (the edge and the control plane read
	// them); a change of only live settings deploys nothing.
	Live bool
	// For reports whether the service has this setting at all (a build command is for static sites).
	For func(*Service) bool
	// Get is the current value as text; "" means not set.
	Get func(*Service) string
	// Set parses value and applies it to the service.
	Set func(*Service, string) error
}

func isContainer(s *Service) bool { return s.Type == TypeContainer }
func isStatic(s *Service) bool    { return s.Type == TypeStatic }

var settings = []Setting{
	{Key: "build.command", Kind: "string", For: isStatic,
		Doc: "the command a static site's build runs",
		Get: func(s *Service) string { return s.Build.Command },
		Set: func(s *Service, v string) error { s.Build.Command = v; return nil }},
	{Key: "run.command", Kind: "string", For: isContainer,
		Doc: "replaces the image's start command (split like a shell would, never run through one)",
		Get: func(s *Service) string { return s.Run.Command },
		Set: func(s *Service, v string) error { s.Run.Command = v; return nil }},
	{Key: "run.port", Kind: "int", For: isContainer,
		Doc: "the port the container listens on",
		Get: func(s *Service) string {
			if s.Run.Port == 0 {
				return ""
			}
			return strconv.Itoa(s.Run.Port)
		},
		Set: func(s *Service, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("%q is not a whole number", v)
			}
			s.Run.Port = n
			return nil
		}},
	{Key: "run.health.http", Kind: "string", For: isContainer,
		Doc: "the path the platform requests to decide the container is up (replaces any other kind of check)",
		Get: func(s *Service) string {
			if s.Run.Health == nil {
				return ""
			}
			return s.Run.Health.HTTP
		},
		Set: func(s *Service, v string) error {
			h := Health{}
			if s.Run.Health != nil {
				h = *s.Run.Health
			}
			h.HTTP, h.TCP, h.Docker = v, false, false
			s.Run.Health = &h
			return nil
		}},
	{Key: "run.instance_type", Kind: "string", For: isContainer,
		Doc: "the size of each instance, from the plan's catalog (starter, standard, ...)",
		Get: func(s *Service) string { return s.Run.InstanceType },
		Set: func(s *Service, v string) error { s.Run.InstanceType = v; return nil }},
	{Key: "run.instances", Kind: "int", For: isContainer,
		Doc: "how many copies of the service run",
		Get: func(s *Service) string {
			if s.Run.Instances == 0 {
				return ""
			}
			return strconv.Itoa(s.Run.Instances)
		},
		Set: func(s *Service, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("%q is not a whole number", v)
			}
			if n < 1 {
				return fmt.Errorf("at least one instance must run (to stop the service, suspend it)")
			}
			s.Run.Instances = n
			return nil
		}},
	{Key: "run.disk.mount_path", Kind: "string", For: isContainer,
		Doc: "where the persistent disk appears inside the container (a disk also needs run.disk.size)",
		Get: func(s *Service) string {
			if s.Run.Disk == nil {
				return ""
			}
			return s.Run.Disk.MountPath
		},
		Set: func(s *Service, v string) error {
			d := Disk{}
			if s.Run.Disk != nil {
				d = *s.Run.Disk
			}
			d.MountPath = v
			s.Run.Disk = &d
			return nil
		}},
	{Key: "run.disk.size", Kind: "string", For: isContainer,
		Doc: "the size of the persistent disk, like 10Gi (a disk also needs run.disk.mount_path); it can grow, not shrink",
		Get: func(s *Service) string {
			if s.Run.Disk == nil {
				return ""
			}
			return s.Run.Disk.Size
		},
		Set: func(s *Service, v string) error {
			d := Disk{}
			if s.Run.Disk != nil {
				d = *s.Run.Disk
			}
			d.Size = v
			s.Run.Disk = &d
			return nil
		}},
	{Key: "run.resources.cpu", Kind: "number", For: isContainer,
		Doc: "CPU cores the container may use",
		Get: func(s *Service) string {
			if s.Run.Resources.CPU == 0 {
				return ""
			}
			return strconv.FormatFloat(s.Run.Resources.CPU, 'f', -1, 64)
		},
		Set: func(s *Service, v string) error {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
				return fmt.Errorf("%q is not a number", v)
			}
			s.Run.Resources.CPU = f
			return nil
		}},
	{Key: "run.resources.memory", Kind: "string", For: isContainer,
		Doc: "memory the container may use, like 512Mi or 1Gi",
		Get: func(s *Service) string { return s.Run.Resources.Memory },
		Set: func(s *Service, v string) error { s.Run.Resources.Memory = v; return nil }},
	{Key: "run.sleep.enabled", Kind: "bool", For: isContainer, Default: "true", Live: true,
		Doc: "Sleep when no request has come for a while, and wake on the next one. A plan without always-on cannot turn this off.",
		Get: func(s *Service) string {
			if s.Run.Sleep == nil || s.Run.Sleep.Enabled == nil {
				return ""
			}
			return strconv.FormatBool(*s.Run.Sleep.Enabled)
		},
		Set: func(s *Service, v string) error {
			b, err := strconv.ParseBool(v)
			if err != nil || (v != "true" && v != "false") {
				return fmt.Errorf("%q is not true or false", v)
			}
			sl := Sleep{}
			if s.Run.Sleep != nil {
				sl = *s.Run.Sleep
			}
			sl.Enabled = &b
			s.Run.Sleep = &sl
			return nil
		}},
	{Key: "run.sleep.after", Kind: "int", For: isContainer, Default: strconv.Itoa(DefaultSleepAfterMin), Live: true,
		Doc: "Minutes without a request before the service sleeps: 5, 10, 15, 30 or 60, within the plan",
		Get: func(s *Service) string {
			if s.Run.Sleep == nil || s.Run.Sleep.After == 0 {
				return ""
			}
			return strconv.Itoa(s.Run.Sleep.After)
		},
		Set: func(s *Service, v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("%q is not a whole number", v)
			}
			sl := Sleep{}
			if s.Run.Sleep != nil {
				sl = *s.Run.Sleep
			}
			sl.After = n
			s.Run.Sleep = &sl
			return nil
		}},
}

// NeedsDeploy reports whether changing these settings needs a deployment: false when every key is live (or unknown).
func NeedsDeploy(keys []string) bool {
	for _, k := range keys {
		if st, ok := SettingFor(k); ok && !st.Live {
			return true
		}
	}
	return false
}

// Settings lists the settings that can be overridden, in a stable order.
func Settings() []Setting { return append([]Setting(nil), settings...) }

// SettingFor finds a setting by key.
func SettingFor(key string) (Setting, bool) {
	for _, st := range settings {
		if st.Key == key {
			return st, true
		}
	}
	return Setting{}, false
}

// MaxOverrideBytes bounds one value: the same as any other text in the spec.
const MaxOverrideBytes = MaxValueBytes

// CheckOverride says whether key=value is acceptable for this service on its own: a known key,
// one the service has, a value that parses and that the whole service is still valid with. It
// returns what is wrong in words a person can act on.
func CheckOverride(name string, base *Service, key, value string) error {
	_, err := ApplyOverrides(name, base, map[string]string{key: value})
	return err
}

// ApplyOverrides returns a copy of base with the overrides applied, after checking that the result
// is a valid service. base is not changed. An empty map returns base itself.
func ApplyOverrides(name string, base *Service, overrides map[string]string) (*Service, error) {
	if len(overrides) == 0 {
		return base, nil
	}
	cp := *base
	cp.Run.Secrets = append([]string(nil), base.Run.Secrets...)
	if base.Run.Health != nil {
		h := *base.Run.Health
		cp.Run.Health = &h
	}
	if base.Run.Sleep != nil {
		sl := *base.Run.Sleep
		cp.Run.Sleep = &sl
	}
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := overrides[k]
		st, ok := SettingFor(k)
		switch {
		case !ok:
			return nil, fmt.Errorf("%q is not a setting that can be changed (%s)", k, strings.Join(settingKeys(), ", "))
		case !st.For(&cp):
			return nil, fmt.Errorf("%s does not apply to a %s service", k, base.Type)
		case strings.TrimSpace(v) == "":
			return nil, fmt.Errorf("%s needs a value (to go back to transform.yaml's, remove the override)", k)
		case len(v) > MaxOverrideBytes || strings.ContainsRune(v, 0):
			return nil, fmt.Errorf("the value of %s is too long or contains a NUL byte", k)
		}
		if err := st.Set(&cp, v); err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
	}
	var msgs []string
	for _, is := range ValidateService(name, &cp) {
		if is.Severity == Error {
			msgs = append(msgs, is.Message)
		}
	}
	if len(msgs) > 0 {
		return nil, fmt.Errorf("with these settings the service would not be valid: %s", strings.Join(msgs, "; "))
	}
	return &cp, nil
}

func settingKeys() []string {
	out := make([]string, 0, len(settings))
	for _, st := range settings {
		out = append(out, st.Key)
	}
	return out
}

// Origin of a value.
const (
	FromOverride = "override"
	FromFile     = "transform.yaml"
	FromDefault  = "default"
)

// SettingValue is one setting of a service as it is configured.
type SettingValue struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Doc   string `json:"doc"`
	Value string `json:"value"`          // what is in force; "" means not set
	From  string `json:"from"`           // override, transform.yaml or default
	File  string `json:"file,omitempty"` // what transform.yaml says, when an override replaces it
}

// Describe lists the settings the service has, with the value in force and where it comes from.
// base is the service as transform.yaml defines it.
func Describe(base *Service, overrides map[string]string) []SettingValue {
	var out []SettingValue
	for _, st := range settings {
		if !st.For(base) {
			continue
		}
		v := SettingValue{Key: st.Key, Kind: st.Kind, Doc: st.Doc, Value: st.Get(base)}
		switch ov, ok := overrides[st.Key]; {
		case ok:
			v.File, v.Value, v.From = st.Get(base), ov, FromOverride
		case v.Value != "":
			v.From = FromFile
		default:
			v.Value, v.From = st.Default, FromDefault
		}
		out = append(out, v)
	}
	return out
}
