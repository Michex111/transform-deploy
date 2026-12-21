package agentgw

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// MaxInstanceIndex is the highest instance number an app name can carry.
const MaxInstanceIndex = 999

// reAppName is the agent-side name InstanceApp gives an instance of a service environment.
var reAppName = regexp.MustCompile(`^s-([0-9a-f]{12})(?:-([0-9]{1,3}))?$`)

// AppName is the agent-side name of a service environment's first instance (the only one, unless it
// runs several). It is the name containers had before instances existed, so what already runs keeps its
// name and is replaced in place.
func AppName(serviceEnvID uuid.UUID) string { return InstanceApp(serviceEnvID, 0) }

// InstanceApp is the agent-side name of one instance: s-<12 hex digits of the id>, and -N for every
// instance after the first.
func InstanceApp(serviceEnvID uuid.UUID, instance int) string {
	name := "s-" + strings.ReplaceAll(serviceEnvID.String(), "-", "")[:12]
	if instance > 0 {
		name += "-" + strconv.Itoa(instance)
	}
	return name
}

// ParseApp splits an agent-side app name into the 12 hex digits that identify the service environment
// and the instance. ok is false for a name that is not one of ours.
func ParseApp(app string) (prefix string, instance int, ok bool) {
	m := reAppName.FindStringSubmatch(app)
	if m == nil {
		return "", 0, false
	}
	if m[2] != "" {
		n, err := strconv.Atoi(m[2])
		// "-0" and "-007" are not names InstanceApp makes: one instance, one name.
		if err != nil || n < 1 || m[2] != strconv.Itoa(n) {
			return "", 0, false
		}
		instance = n
	}
	return m[1], instance, true
}

// VolumeName is the name of a service environment's persistent disk on its host: transform-vol-<32 hex digits>.
func VolumeName(serviceEnvID uuid.UUID) string {
	return "transform-vol-" + strings.ReplaceAll(serviceEnvID.String(), "-", "")
}

// reSandboxApp is the agent-side name of a sandbox: x- and the 32 hex digits of its id. The agent hardens a
// container with such a name further than a service's.
var reSandboxApp = regexp.MustCompile(`^x-([0-9a-f]{32})$`)

// SandboxApp is the agent-side name of a sandbox.
func SandboxApp(id uuid.UUID) string { return "x-" + strings.ReplaceAll(id.String(), "-", "") }

// ParseSandboxApp returns the 32 hex digits of a sandbox's id from its agent-side name; ok is false for any
// other name.
func ParseSandboxApp(app string) (hex string, ok bool) {
	m := reSandboxApp.FindStringSubmatch(app)
	if m == nil {
		return "", false
	}
	return m[1], true
}
