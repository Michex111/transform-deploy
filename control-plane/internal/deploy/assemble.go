package deploy

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	pb "transform-deploy/control-plane/gen/deployer/v1"
	"transform-deploy/control-plane/internal/agentgw"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/core/spec"

	"github.com/google/uuid"
)

// Var is one environment variable with its value in the clear. It exists only
// while a command is being assembled.
type Var struct {
	Key    string
	Value  string
	Secret bool
}

// ReservedName reports whether users may not set a variable of that name: the
// platform sets it.
func ReservedName(name string) bool {
	return name == "PORT" || strings.HasPrefix(strings.ToUpper(name), "TRANSFORM_")
}

// MissingSecretsError lists secrets that the service declares and nobody set.
type MissingSecretsError struct{ Names []string }

func (e *MissingSecretsError) Error() string {
	return "secrets declared in transform.yaml have no value: " + strings.Join(e.Names, ", ") + " (set them in the service environment's variables)"
}

// Input is everything a deployment command is made of.
type Input struct {
	OrgID, ServiceID, ServiceEnvID uuid.UUID
	ServiceName, EnvName, Sha      string
	Type                           string // container or static
	Artifact                       string // image digest, or the static archive's sha256
	Spec                           spec.RuntimeSpec
	HostPort                       int
	// HostIP is the address the host publishes the port on: the host's private address, so that
	// only the edge router (and not the internet) reaches it. Empty means this machine only.
	HostIP string
	// Pids caps the processes of a container; 0 = no cap.
	Pids int
	// Instance is which copy of the service this is (0 for the first or only one).
	Instance int
	Vars     []Var

	// Container services.
	RegistryAddr string
	Ticket       string // pull ticket for the image's repository

	// Static services.
	ArtifactURL string
	Site        SiteTarget
}

// SiteTarget is where a host publishes static sites.
type SiteTarget struct {
	Bucket, Region, Endpoint, Prefix string
}

// Command is an assembled command and the secret values inside it.
type Command struct {
	Msg *pb.ControlMessage
	// Secrets are the values the host must keep out of its logs; the control
	// plane also removes them from anything the host sends back.
	Secrets []string
}

// App is the name of the service environment's first container (or its site) on a host.
func App(serviceEnvID uuid.UUID) string { return InstanceApp(serviceEnvID, 0) }

// InstanceApp is the name of one instance's container on a host.
func InstanceApp(serviceEnvID uuid.UUID, instance int) string {
	return agentgw.InstanceApp(serviceEnvID, instance)
}

// Assemble builds the command that deploys in. It checks that every declared
// secret has a value and never returns a command with a hole in it.
func Assemble(in Input) (*Command, error) {
	if in.Type == spec.TypeStatic {
		return assembleStatic(in)
	}
	var missing []string
	have := map[string]Var{}
	for _, v := range in.Vars {
		have[v.Key] = v
	}
	for _, name := range in.Spec.Secrets {
		if _, ok := have[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, &MissingSecretsError{Names: missing}
	}

	env := map[string]string{
		"TRANSFORM_SERVICE":     in.ServiceName,
		"TRANSFORM_ENVIRONMENT": in.EnvName,
		"TRANSFORM_COMMIT":      in.Sha,
	}
	if in.Spec.Port > 0 {
		env["PORT"] = strconv.Itoa(in.Spec.Port)
	}
	secretKeys := map[string]bool{}
	for _, name := range in.Spec.Secrets {
		secretKeys[name] = true
	}
	var secrets []string
	for _, v := range in.Vars {
		if ReservedName(v.Key) {
			continue // a variable stored before the name was reserved cannot override the platform's
		}
		env[v.Key] = v.Value
		if v.Secret {
			secretKeys[v.Key] = true
		}
	}
	keys := make([]string, 0, len(secretKeys))
	for k := range secretKeys {
		keys = append(keys, k)
		if v, ok := env[k]; ok && v != "" {
			secrets = append(secrets, v)
		}
	}
	sort.Strings(keys)

	if in.RegistryAddr == "" {
		return nil, fmt.Errorf("CP_REGISTRY_ADDR is not set, so images cannot be pulled")
	}
	dc := &pb.DeployContainer{
		App:          InstanceApp(in.ServiceEnvID, in.Instance),
		Image:        in.RegistryAddr + "/" + registry.RepoName(in.OrgID, in.ServiceID) + "@" + in.Artifact,
		Env:          env,
		SecretKeys:   keys,
		RegistryAuth: registry.DockerAuth(in.RegistryAddr, in.Ticket),
		Command:      in.Spec.Command,
	}
	if in.Spec.Port > 0 {
		hostIP := in.HostIP
		if hostIP == "" {
			hostIP = "127.0.0.1" // never "every interface": a service nobody can route to is safer than one anybody can reach
		}
		dc.Ports = []*pb.PortMapping{{HostPort: uint32(in.HostPort), ContainerPort: uint32(in.Spec.Port), HostIp: hostIP}} //nolint:gosec // validated ranges
	}
	// Limits are the reservation placement counted on, so a host is never promised more than it can give.
	need := needOf(in.Spec)
	dc.Resources = &pb.Resources{
		NanoCpus:    uint64(need.CPU * 1e9), //nolint:gosec // positive, small
		MemoryBytes: uint64(need.Memory),    //nolint:gosec // positive
		PidsLimit:   uint32(in.Pids),        //nolint:gosec // validated range
	}
	// One network per organization: its services reach each other and nobody else's.
	dc.Network = in.OrgID.String()
	dc.Health = healthFor(in.Spec, in.HostPort)
	if in.Spec.DiskPath != "" && in.Spec.DiskBytes > 0 {
		dc.Volumes = []*pb.VolumeMount{{Name: agentgw.VolumeName(in.ServiceEnvID), MountPath: in.Spec.DiskPath, SizeBytes: uint64(in.Spec.DiskBytes)}}
	}
	return &Command{Msg: &pb.ControlMessage{Payload: &pb.ControlMessage_DeployContainer{DeployContainer: dc}}, Secrets: secrets}, nil
}

func healthFor(rs spec.RuntimeSpec, hostPort int) *pb.HealthCheck {
	h := rs.Health
	if h == nil {
		if rs.Port == 0 {
			return nil // no port to probe: the host's own "still running" check applies
		}
		// A declared port that nothing listens on is a failed deploy, not a running one.
		return &pb.HealthCheck{Check: &pb.HealthCheck_Tcp{Tcp: &pb.TcpCheck{Port: uint32(hostPort)}}} //nolint:gosec // port range checked
	}
	out := &pb.HealthCheck{TimeoutSecs: uint32(h.TimeoutSecs), IntervalSecs: uint32(h.IntervalSecs)} //nolint:gosec // bounded by validation
	switch h.Kind {
	case "http":
		out.Check = &pb.HealthCheck_Http{Http: &pb.HttpCheck{Port: uint32(hostPort), Path: h.Path, ExpectStatus: uint32(h.ExpectStatus)}} //nolint:gosec // as above
	case "tcp":
		out.Check = &pb.HealthCheck_Tcp{Tcp: &pb.TcpCheck{Port: uint32(hostPort)}} //nolint:gosec // as above
	default:
		out.Check = &pb.HealthCheck_Docker{Docker: &pb.DockerHealthCheck{}}
	}
	return out
}

func assembleStatic(in Input) (*Command, error) {
	if in.ArtifactURL == "" || in.Site.Bucket == "" {
		return nil, fmt.Errorf("static sites need S3 object storage (CP_S3_*) and a sites bucket (CP_SITES_BUCKET)")
	}
	prefix := strings.Trim(in.Site.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return &Command{Msg: &pb.ControlMessage{Payload: &pb.ControlMessage_DeployStaticSite{DeployStaticSite: &pb.DeployStaticSite{
		Site:        App(in.ServiceEnvID),
		ArtifactUrl: in.ArtifactURL,
		Sha256:      strings.TrimPrefix(in.Artifact, "sha256:"),
		Target: &pb.S3Target{
			Bucket: in.Site.Bucket, Region: in.Site.Region, Endpoint: in.Site.Endpoint,
			Prefix: prefix + in.OrgID.String() + "/" + in.ServiceEnvID.String(),
		},
	}}}}, nil
}
