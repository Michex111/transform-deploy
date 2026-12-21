package spec

import (
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"transform-deploy/core/glob"
)

var (
	reServiceName  = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$`)
	reInstanceType = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,29}$`)
	reStage        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	reArgKey       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	reEnvName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	reImage        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]{0,254}$`)
	reSecretish    = regexp.MustCompile(`(?i)(secret|token|passw(or)?d|api_?key|private_?key|credential)`)
)

// Health defaults, applied when a field is omitted.
const (
	DefaultHealthTimeout  = 60 * time.Second
	DefaultHealthInterval = 2 * time.Second
	minMemory             = 6 << 20 // Docker's floor
	maxMemory             = 1 << 40
)

type validator struct {
	loc locator
	add func(Severity, int, int, string, string)
}

func (v *validator) errf(path []any, label string, format string, args ...any) {
	line, col := v.loc.find(path...)
	v.add(Error, line, col, label, fmt.Sprintf(format, args...))
}

func (v *validator) warnf(path []any, label string, format string, args ...any) {
	line, col := v.loc.find(path...)
	v.add(Warning, line, col, label, fmt.Sprintf(format, args...))
}

func (v *validator) file(f *File) {
	if f.Version != 1 {
		if f.Version == 0 {
			v.errf([]any{}, "version", "version is required; use `version: 1`")
		} else {
			v.errf([]any{"version"}, "version", "unsupported version %d; this control plane reads version 1", f.Version)
		}
	}
	switch n := len(f.Services); {
	case n == 0:
		v.errf([]any{"services"}, "services", "at least one service is required")
	case n > MaxServices:
		v.errf([]any{"services"}, "services", "%d services; the limit is %d", n, MaxServices)
	}
	for _, name := range f.Names() {
		svc := f.Services[name]
		label := "services." + name
		if !reServiceName.MatchString(name) {
			v.errf([]any{"services", name}, label,
				"service name must be 1-32 characters: lowercase letters, digits and '-', starting with a letter and not ending in '-'")
		}
		if svc == nil {
			v.errf([]any{"services", name}, label, "service has no settings; it needs at least `type`")
			continue
		}
		v.service(name, svc)
	}
}

func (v *validator) service(name string, s *Service) {
	base := []any{"services", name}
	at := func(more ...any) []any { return append(append([]any{}, base...), more...) }
	label := func(more ...string) string { return strings.Join(append([]string{"services." + name}, more...), ".") }

	switch s.Type {
	case TypeContainer, TypeStatic:
	case "":
		v.errf(base, label(), "type is required: `container` or `static`")
		return
	default:
		v.errf(at("type"), label("type"), "unknown type %q; use `container` or `static`", s.Type)
		return
	}

	// watch
	switch {
	case len(s.Watch) > MaxWatchPatterns:
		v.errf(at("watch"), label("watch"), "%d patterns; the limit is %d", len(s.Watch), MaxWatchPatterns)
	default:
		hasPositive := false
		for i, p := range s.Watch {
			if err := glob.ValidatePattern(p); err != nil {
				v.errf(at("watch", i), label("watch"), "%v", err)
				continue
			}
			if !strings.HasPrefix(p, "!") {
				hasPositive = true
			} else if !hasPositive {
				v.warnf(at("watch", i), label("watch"),
					"%q comes before any pattern that includes files, so it has no effect (later patterns win)", p)
			}
		}
		if len(s.Watch) > 0 && !hasPositive {
			v.errf(at("watch"), label("watch"), "every pattern is an exclusion, so nothing would ever be watched")
		}
	}

	if s.Type == TypeContainer {
		v.container(at, label, s)
	} else {
		v.static(at, label, s)
	}

	if len(s.Watch) == 0 && s.defaultWatchIsWholeRepo() {
		v.warnf(at(), label(),
			"no `watch` list, so every file in the repository is watched and every push redeploys this service; list the folders it depends on")
	}
}

func (v *validator) container(at func(...any) []any, label func(...string) string, s *Service) {
	b := s.Build
	for _, f := range []struct{ key, val string }{{"image", b.Image}, {"command", b.Command}, {"output", b.Output}} {
		if f.val != "" {
			v.errf(at("build", f.key), label("build", f.key), "`build.%s` is only for static services", f.key)
		}
	}
	v.repoPath(at("build", "context"), label("build", "context"), b.Context, "context")
	v.repoPath(at("build", "dockerfile"), label("build", "dockerfile"), b.Dockerfile, "dockerfile")
	if b.Target != "" && !reStage.MatchString(b.Target) {
		v.errf(at("build", "target"), label("build", "target"), "%q is not a valid Dockerfile stage name", b.Target)
	}
	if len(b.Args) > MaxArgs {
		v.errf(at("build", "args"), label("build", "args"), "%d build args; the limit is %d", len(b.Args), MaxArgs)
	}
	for k, val := range b.Args {
		switch {
		case !reArgKey.MatchString(k):
			v.errf(at("build", "args", k), label("build", "args", k), "%q is not a valid build arg name", k)
		case len(val) > MaxValueBytes:
			v.errf(at("build", "args", k), label("build", "args", k), "value is longer than %d bytes", MaxValueBytes)
		case reSecretish.MatchString(k):
			v.warnf(at("build", "args", k), label("build", "args", k),
				"build args are visible in the image history; put secrets in `run.secrets` instead")
		}
	}

	r := s.Run
	if r.Port == 0 {
		v.errf(at("run"), label("run", "port"), "`run.port` is required: the port the container listens on")
	} else if r.Port < 1 || r.Port > 65535 {
		v.errf(at("run", "port"), label("run", "port"), "port %d is out of range 1-65535", r.Port)
	}
	if h := r.Health; h != nil {
		v.health(at, label, h)
	}
	if r.Resources.CPU != 0 && (r.Resources.CPU < 0.01 || r.Resources.CPU > 64 || math.IsNaN(r.Resources.CPU)) {
		v.errf(at("run", "resources", "cpu"), label("run", "resources", "cpu"), "cpu must be between 0.01 and 64 cores")
	}
	if r.Resources.Memory != "" {
		if n, err := ParseMemory(r.Resources.Memory); err != nil {
			v.errf(at("run", "resources", "memory"), label("run", "resources", "memory"), "%v", err)
		} else if n < minMemory || n > maxMemory {
			v.errf(at("run", "resources", "memory"), label("run", "resources", "memory"), "memory must be between 6Mi and 1Ti")
		}
	}
	if r.Instances < 0 || r.Instances > MaxInstances {
		v.errf(at("run", "instances"), label("run", "instances"), "instances must be between 1 and %d", MaxInstances)
	}
	if r.InstanceType != "" && !reInstanceType.MatchString(r.InstanceType) {
		v.errf(at("run", "instance_type"), label("run", "instance_type"), "%q is not an instance type name", r.InstanceType)
	}
	if d := r.Disk; d != nil {
		v.disk(at, label, d, r.Instances)
	}
	if sl := r.Sleep; sl != nil && sl.After != 0 && !slices.Contains(SleepAfterChoices, sl.After) {
		v.errf(at("run", "sleep", "after"), label("run", "sleep", "after"), "a service sleeps after 5, 10, 15, 30 or 60 minutes, not %d", sl.After)
	}
	if r.Command != "" {
		if _, err := SplitCommand(r.Command); err != nil {
			v.errf(at("run", "command"), label("run", "command"), "%v", err)
		}
	}
	if len(r.Secrets) > MaxSecrets {
		v.errf(at("run", "secrets"), label("run", "secrets"), "%d secrets; the limit is %d", len(r.Secrets), MaxSecrets)
	}
	seen := map[string]bool{}
	for i, name := range r.Secrets {
		switch {
		case !reEnvName.MatchString(name):
			v.errf(at("run", "secrets", i), label("run", "secrets"), "%q is not a valid environment variable name", name)
		case strings.HasPrefix(strings.ToUpper(name), "TRANSFORM_"):
			v.errf(at("run", "secrets", i), label("run", "secrets"), "names starting with TRANSFORM_ are reserved")
		case seen[name]:
			v.errf(at("run", "secrets", i), label("run", "secrets"), "%q is listed twice", name)
		}
		seen[name] = true
	}
}

func (v *validator) health(at func(...any) []any, label func(...string) string, h *Health) {
	modes := 0
	for _, on := range []bool{h.HTTP != "", h.TCP, h.Docker} {
		if on {
			modes++
		}
	}
	switch {
	case modes == 0:
		v.errf(at("run", "health"), label("run", "health"), "`health` needs exactly one of `http: /path`, `tcp: true` or `docker: true`")
	case modes > 1:
		v.errf(at("run", "health"), label("run", "health"), "`health` takes only one of `http`, `tcp` and `docker`")
	}
	if h.HTTP != "" && (!strings.HasPrefix(h.HTTP, "/") || len(h.HTTP) > 512 || strings.ContainsAny(h.HTTP, " \t\r\n\x00")) {
		v.errf(at("run", "health", "http"), label("run", "health", "http"), "`http` must be a path starting with '/', such as /healthz")
	}
	if h.ExpectStatus != 0 && (h.ExpectStatus < 100 || h.ExpectStatus > 599) {
		v.errf(at("run", "health", "expect_status"), label("run", "health", "expect_status"), "expect_status must be an HTTP status code")
	}
	if h.ExpectStatus != 0 && h.HTTP == "" {
		v.errf(at("run", "health", "expect_status"), label("run", "health", "expect_status"), "expect_status only applies to `http` checks")
	}
	if h.Timeout != "" {
		if d, err := ParseDuration(h.Timeout); err != nil {
			v.errf(at("run", "health", "timeout"), label("run", "health", "timeout"), "%v", err)
		} else if d < time.Second || d > 10*time.Minute {
			v.errf(at("run", "health", "timeout"), label("run", "health", "timeout"), "timeout must be between 1s and 10m")
		}
	}
	if h.Interval != "" {
		if d, err := ParseDuration(h.Interval); err != nil {
			v.errf(at("run", "health", "interval"), label("run", "health", "interval"), "%v", err)
		} else if d < time.Second || d > time.Minute {
			v.errf(at("run", "health", "interval"), label("run", "health", "interval"), "interval must be between 1s and 1m")
		}
	}
}

func (v *validator) static(at func(...any) []any, label func(...string) string, s *Service) {
	b := s.Build
	for _, f := range []struct{ key, val string }{{"context", b.Context}, {"dockerfile", b.Dockerfile}, {"target", b.Target}} {
		if f.val != "" {
			v.errf(at("build", f.key), label("build", f.key), "`build.%s` is only for container services", f.key)
		}
	}
	if len(b.Args) > 0 {
		v.errf(at("build", "args"), label("build", "args"), "`build.args` is only for container services")
	}
	switch {
	case b.Image == "":
		v.errf(at("build"), label("build", "image"), "`build.image` is required: the image the build command runs in, such as node:22")
	case !reImage.MatchString(b.Image):
		v.errf(at("build", "image"), label("build", "image"), "%q is not a valid image reference", b.Image)
	}
	switch {
	case strings.TrimSpace(b.Command) == "":
		v.errf(at("build"), label("build", "command"), "`build.command` is required")
	case len(b.Command) > MaxValueBytes || strings.ContainsRune(b.Command, 0):
		v.errf(at("build", "command"), label("build", "command"), "command is too long or contains a NUL byte")
	}
	if b.Output == "" {
		v.errf(at("build"), label("build", "output"), "`build.output` is required: the directory the build writes the site to")
	} else if clean, ok := v.repoPath(at("build", "output"), label("build", "output"), b.Output, "output"); ok && clean == "." {
		v.errf(at("build", "output"), label("build", "output"), "output must be a subdirectory, not the repository root")
	}
	if !runIsZero(s.Run) {
		v.errf(at("run"), label("run"), "`run` is only for container services; static sites are served from storage")
	}
}

func runIsZero(r Run) bool {
	return r.Port == 0 && r.Command == "" && r.Health == nil && r.Resources == (Resources{}) && len(r.Secrets) == 0 &&
		r.InstanceType == "" && r.Instances == 0 && r.Disk == nil && r.Sleep == nil
}

// Disk limits.
const (
	// MinDiskBytes and MaxDiskBytes bound one disk.
	MinDiskBytes = 1 << 30
	MaxDiskBytes = 16 << 40
)

var reMountPath = regexp.MustCompile(`^/[A-Za-z0-9_./-]*$`)

// reservedMounts are places a volume may not cover (or sit inside): they are the container's own.
var reservedMounts = []string{"/", "/proc", "/sys", "/dev"}

// DiskProblem says what is wrong with a disk, or "" when it is fine.
func DiskProblem(d Disk) string {
	p := d.MountPath
	switch {
	case p == "":
		return "`mount_path` is required: where the disk appears inside the container, like /data"
	case len(p) > 255 || !reMountPath.MatchString(p):
		return fmt.Sprintf("%q is not a usable mount path: use an absolute path of letters, digits and . _ / - only", p)
	case path.Clean(p) != p:
		return fmt.Sprintf("%q is not in its simplest form (%s)", p, path.Clean(p))
	}
	for _, r := range reservedMounts {
		if p == r || (r != "/" && strings.HasPrefix(p, r+"/")) {
			return fmt.Sprintf("%s belongs to the container itself and cannot hold a disk", r)
		}
	}
	if d.Size == "" {
		return "`size` is required, like 10Gi"
	}
	n, err := ParseMemory(d.Size)
	switch {
	case err != nil:
		return strings.Replace(err.Error(), "a memory size", "a size", 1)
	case n < MinDiskBytes:
		return "a disk is at least 1Gi"
	case n > MaxDiskBytes:
		return "a disk is at most 16Ti"
	}
	return ""
}

func (v *validator) disk(at func(...any) []any, label func(...string) string, d *Disk, instances int) {
	if why := DiskProblem(*d); why != "" {
		v.errf(at("run", "disk"), label("run", "disk"), "%s", why)
	}
	if instances > 1 {
		v.errf(at("run", "disk"), label("run", "disk"), "a service with a disk runs one instance (run.instances is %d): a volume is on one host", instances)
	}
}

// repoPath checks a repository-relative path and returns its cleaned form.
func (v *validator) repoPath(p []any, label, val, what string) (string, bool) {
	if val == "" {
		return "", true
	}
	clean, err := CleanRepoPath(val)
	if err != nil {
		v.errf(p, label, "%s %q: %v", what, val, err)
		return "", false
	}
	return clean, true
}

// CleanRepoPath normalises a path from the spec and rejects anything that
// could leave the repository.
func CleanRepoPath(p string) (string, error) {
	switch {
	case strings.ContainsAny(p, "\x00\\"):
		return "", errors.New("must not contain backslashes or NUL bytes")
	case strings.HasPrefix(p, "/"):
		return "", errors.New("must be relative to the repository root")
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("must stay inside the repository")
	}
	if clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return "", errors.New("must not point into .git")
	}
	return clean, nil
}

// FormatSize writes a size the way ParseMemory reads it: 10Gi when exact, else a rounded value or plain bytes.
func FormatSize(n int64) string {
	for _, u := range []struct {
		suffix string
		unit   int64
	}{{"Ti", 1 << 40}, {"Gi", 1 << 30}, {"Mi", 1 << 20}, {"Ki", 1 << 10}} {
		if n >= u.unit {
			if n%u.unit == 0 {
				return fmt.Sprintf("%d%s", n/u.unit, u.suffix)
			}
			return fmt.Sprintf("%.1f%s", float64(n)/float64(u.unit), u.suffix)
		}
	}
	return fmt.Sprintf("%d bytes", n)
}

// ParseMemory reads "536870912", "512Mi", "1Gi", "500M" or "1.5Gi" as bytes.
func ParseMemory(s string) (int64, error) {
	units := []struct {
		suffix string
		mult   float64
	}{
		{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40},
		{"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12},
	}
	num, mult := s, 1.0
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			num, mult = strings.TrimSuffix(s, u.suffix), u.mult
			break
		}
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f <= 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, fmt.Errorf("%q is not a memory size; use bytes or a suffix such as 512Mi or 1Gi", s)
	}
	b := f * mult
	if b > math.MaxInt64/2 {
		return 0, fmt.Errorf("%q is too large", s)
	}
	return int64(b), nil
}

// ParseDuration reads "60s", "2m" and similar. A bare number is rejected so
// that 60 is never silently 60 nanoseconds or 60 minutes.
func ParseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration; write it with a unit, such as 60s or 2m", s)
	}
	if d%time.Second != 0 {
		return 0, fmt.Errorf("%q must be a whole number of seconds", s)
	}
	return d, nil
}

// ValidateService checks one service on its own, the way the whole file is checked. Warnings that are
// about the file as a whole (such as watching every file) are included; callers that only care about
// errors filter them.
func ValidateService(name string, s *Service) []Issue {
	var issues []Issue
	v := &validator{add: func(sev Severity, line, col int, path, msg string) {
		issues = append(issues, Issue{Severity: sev, Line: line, Col: col, Path: path, Message: msg})
	}}
	v.service(name, s)
	return issues
}
