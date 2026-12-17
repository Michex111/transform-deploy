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
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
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
	ID        string     `json:"id"`
	Ref       string     `json:"ref"`
	AfterSHA  string     `json:"after_sha"`
	Status    string     `json:"status"`
	Note      *string    `json:"note"`
	Error     *string    `json:"error"`
	Decisions []Decision `json:"decisions"`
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
	Version int64    `json:"version"`
	Vars    []EnvVar `json:"vars"`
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
