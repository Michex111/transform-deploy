package cli

import "time"

// The shapes of the control plane's answers, with only the fields the commands use.

// Me is GET /api/v1/me.
type Me struct {
	User struct {
		ID          string  `json:"id"`
		Username    string  `json:"username"`
		Email       *string `json:"email"`
		DisplayName string  `json:"display_name"`
	} `json:"user"`
	Orgs []struct {
		Org  Org    `json:"org"`
		Role string `json:"role"`
	} `json:"orgs"`
	AuthMethod      string `json:"auth_method"`
	IsPlatformAdmin bool   `json:"is_platform_admin"`
}

// Org is an organization.
type Org struct {
	ID              string  `json:"id"`
	Slug            string  `json:"slug"`
	Name            string  `json:"name"`
	SuspendedAt     *string `json:"suspended_at"`
	SuspendedReason *string `json:"suspended_reason"`
}

// Project is a connected repository.
type Project struct {
	ID            string `json:"id"`
	FullName      string `json:"full_name"`
	DefaultBranch string `json:"default_branch"`
	ConfigPath    string `json:"config_path"`
}

// ServiceEnv is one service in one environment.
type ServiceEnv struct {
	ID                  string  `json:"id"`
	ServiceID           string  `json:"service_id"`
	ServiceName         string  `json:"service_name"`
	ServiceType         string  `json:"service_type"`
	ServiceStatus       string  `json:"service_status"`
	EnvironmentName     string  `json:"environment_name"`
	DeployedSHA         *string `json:"deployed_sha"`
	CurrentBuildID      *string `json:"current_build_id"`
	CurrentDeploymentID *string `json:"current_deployment_id"`
	Host                *string `json:"host"`
	Port                *int    `json:"port"`
	Suspended           bool    `json:"suspended"`
	Deleted             bool    `json:"deleted"`
}

// Environment is where a branch is deployed.
type Environment struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Branch       string            `json:"branch"`
	AutoDeploy   bool              `json:"auto_deploy"`
	HostSelector map[string]string `json:"host_selector"`
}

// Deployment is one attempt to run a build.
type Deployment struct {
	ID           string     `json:"id"`
	ServiceEnvID string     `json:"service_env_id"`
	BuildID      string     `json:"build_id"`
	PushID       *string    `json:"push_id"`
	Trigger      string     `json:"trigger"`
	Status       string     `json:"status"`
	Error        *string    `json:"error"`
	SHA          string     `json:"sha"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`

	// Filled in by the commands that list several services.
	Service     string `json:"-"`
	Environment string `json:"-"`
}

func (d Deployment) terminal() bool {
	switch d.Status {
	case "succeeded", "failed", "canceled", "superseded", "skipped":
		return true
	}
	return false
}

// Build is a build of a service.
type Build struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	SHA       string    `json:"sha"`
	Error     *string   `json:"error"`
	CreatedAt time.Time `json:"created_at"`
}

// Decision is what a push did to a service.
type Decision struct {
	Service     string  `json:"service"`
	Environment string  `json:"environment"`
	Outcome     string  `json:"outcome"`
	Reason      string  `json:"reason"`
	BuildID     *string `json:"build_id"`
}

// Push is a push the control plane resolved.
type Push struct {
	ID         string     `json:"id"`
	Seq        int64      `json:"seq"`
	Ref        string     `json:"ref"`
	BeforeSHA  string     `json:"before_sha"`
	AfterSHA   string     `json:"after_sha"`
	Pusher     string     `json:"pusher"`
	Message    string     `json:"message"`
	Status     string     `json:"status"`
	Source     string     `json:"source"`
	Note       *string    `json:"note"`
	Error      *string    `json:"error"`
	ReceivedAt time.Time  `json:"received_at"`
	Decisions  []Decision `json:"decisions"`
}

// EnvVar is an environment variable of a service environment.
type EnvVar struct {
	Key       string    `json:"key"`
	Secret    bool      `json:"secret"`
	Value     *string   `json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

// EnvState is a service environment's variables.
type EnvState struct {
	Version int64 `json:"version"`
	// DeployedVersion is the version the running deployment was started with (nil when nothing runs).
	DeployedVersion *int64   `json:"deployed_version"`
	Vars            []EnvVar `json:"vars"`
}

// Domain is a hostname that reaches a service.
type Domain struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	Kind     string `json:"kind"`
	Verified bool   `json:"verified"`
	URL      string `json:"url"`
	DNS      *struct {
		TxtName     string `json:"txt_name"`
		TxtValue    string `json:"txt_value"`
		CNAMETarget string `json:"cname_target"`
	} `json:"dns"`
}

// Host is a deploy host.
type Host struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Status    string     `json:"status"`
	Version   string     `json:"agent_version"`
	CPUs      *int       `json:"cpus"`
	MemTotal  *int64     `json:"mem_total"`
	PrivateIP *string    `json:"private_ip"`
	LastSeen  *time.Time `json:"last_seen_at"`
}

// PlanLimits are what a plan allows. -1 means unlimited.
type PlanLimits struct {
	MaxServices          int      `json:"max_services"`
	MaxInstances         int      `json:"max_instances"`
	InstanceTypes        []string `json:"instance_types"`
	Shell                bool     `json:"shell"`
	DiskMaxGB            int      `json:"disk_max_gb"`
	LogRetentionDays     int      `json:"log_retention_days"`
	MetricsRetentionDays int      `json:"metrics_retention_days"`
	ConcurrentBuilds     int      `json:"concurrent_builds"`
	BuildsPerDay         int      `json:"builds_per_day"`
	MaxDomains           int      `json:"max_domains"`
	EdgeRequestsPerSec   int      `json:"edge_requests_per_sec"`
	EventRetentionDays   int      `json:"event_retention_days"`
}

// Plan is a named set of limits.
type Plan struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Rank   int        `json:"rank"`
	Limits PlanLimits `json:"limits"`
}

// InstanceType is a size a service can run at.
type InstanceType struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	CPU         float64 `json:"cpu"`
	MemoryBytes int64   `json:"memory_bytes"`
}

// PlanState is an organization's plan with what it includes.
type PlanState struct {
	Plan          Plan            `json:"plan"`
	Features      map[string]bool `json:"features"`
	InstanceTypes []InstanceType  `json:"instance_types"`
}

// Event is one entry of the timeline.
type Event struct {
	ID           int64          `json:"id"`
	Kind         string         `json:"kind"`
	ProjectID    *string        `json:"project_id"`
	ServiceEnvID *string        `json:"service_env_id"`
	ActorKind    string         `json:"actor_kind"`
	ActorID      *string        `json:"actor_id"`
	Payload      map[string]any `json:"payload"`
	CreatedAt    time.Time      `json:"created_at"`
}

// DeploymentTarget is where a deployment ran.
type DeploymentTarget struct {
	Instance   int        `json:"instance"`
	Kept       bool       `json:"kept"`
	HostID     string     `json:"host_id"`
	HostName   string     `json:"host_name"`
	Status     string     `json:"status"`
	Port       *int       `json:"port"`
	ErrorCode  *string    `json:"error_code"`
	Detail     *string    `json:"detail"`
	LogTail    *string    `json:"log_tail"`
	FinishedAt *time.Time `json:"finished_at"`
}

// DeploymentEvent is one line of a deployment's own log.
type DeploymentEvent struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// DeploymentDetail is a deployment with where it ran and what happened.
type DeploymentDetail struct {
	Deployment Deployment         `json:"deployment"`
	Targets    []DeploymentTarget `json:"targets"`
	Events     []DeploymentEvent  `json:"events"`
}

// SettingValue is one setting of a service environment and where its value comes from.
type SettingValue struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Doc   string `json:"doc"`
	Value string `json:"value"`
	From  string `json:"from"`
	File  string `json:"file"`
}

// ServiceSettings are a service environment's settings.
type ServiceSettings struct {
	ServiceEnvID string            `json:"service_env_id"`
	Version      int64             `json:"version"`
	Settings     []SettingValue    `json:"settings"`
	Overrides    map[string]string `json:"overrides"`
}

// DeployHook is an address that starts a deploy of one environment when called.
type DeployHook struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Environment string     `json:"environment"`
	Hint        string     `json:"hint"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
}

// ServiceInstance is one copy of a service and where it runs.
type ServiceInstance struct {
	Instance     int        `json:"instance"`
	App          string     `json:"app"`
	Host         string     `json:"host"`
	HostID       string     `json:"host_id"`
	Port         *int       `json:"port"`
	State        string     `json:"state"`
	Draining     bool       `json:"draining"`
	RunningSince *time.Time `json:"running_since"`
	Restarts     *int       `json:"restarts"`
	CPUPct       *float64   `json:"cpu_pct"`
	MemoryBytes  *int64     `json:"memory_bytes"`
}

// InstancesState is how many copies of a service run, their size, and where each one is.
type InstancesState struct {
	InstanceType *string           `json:"instance_type"`
	CPU          *float64          `json:"cpu"`
	MemoryBytes  *int64            `json:"memory_bytes"`
	Deployed     int               `json:"deployed"`
	Desired      *int              `json:"desired"`
	DeploymentID *string           `json:"deployment_id"`
	Instances    []ServiceInstance `json:"instances"`
}

// ConnectSnippet is a command to copy.
type ConnectSnippet struct {
	Title   string `json:"title"`
	Command string `json:"command"`
}

// ConnectInfo is how to reach a service and work with it.
type ConnectInfo struct {
	Service       string           `json:"service"`
	Environment   string           `json:"environment"`
	Type          string           `json:"type"`
	Deployed      bool             `json:"deployed"`
	URL           *string          `json:"url"`
	Port          *int             `json:"port"`
	Protocol      *string          `json:"protocol"`
	Domains       []Domain         `json:"domains"`
	DeployHooks   *[]DeployHook    `json:"deploy_hooks"`
	DeployHookURL *string          `json:"deploy_hook_url"`
	Snippets      []ConnectSnippet `json:"snippets"`
}

// DiskState is a service's persistent disk: whether it is configured, how full it is, and where its data lives.
type DiskState struct {
	Attached    bool       `json:"attached"`
	Origin      *string    `json:"origin"`
	MountPath   *string    `json:"mount_path"`
	SizeBytes   *int64     `json:"size_bytes"`
	UsedBytes   *int64     `json:"used_bytes"`
	UsedAt      *time.Time `json:"used_at"`
	Host        *string    `json:"host"`
	Status      *string    `json:"status"`
	DeleteAfter *time.Time `json:"delete_after"`
	Warning     *string    `json:"warning"`
	Driver      string     `json:"driver"`
	Limit       string     `json:"limit"`
}
