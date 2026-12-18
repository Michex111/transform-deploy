package config

import (
	"errors"
	"time"
)

// Deploy holds the settings of deployments and secrets.
type Deploy struct {
	// SecretsKeys is the key ring (see secrets.ParseRing). Without it environment
	// variables cannot be stored, and so nothing that needs them can be deployed.
	SecretsKeys string
	// QueueTimeout is how long a deployment command may wait for its host to take it.
	QueueTimeout time.Duration
	// RunTimeout is how long a host may take over a deployment once it accepted it.
	RunTimeout time.Duration
	// PortMin and PortMax bound the host ports handed to services (inclusive).
	PortMin, PortMax int
	// Concurrency is how many deployments one replica drives at once.
	Concurrency int
	// ContainerPids caps the processes in one container (fork bombs).
	ContainerPids int
	// Poll is how often a running deployment looks at its command.
	Poll time.Duration
	// DrainDelay is how long an instance that is about to be replaced or removed stays alive after the router
	// was told to stop sending it requests, so that requests already on their way to it finish.
	DrainDelay time.Duration
	// DiskRetention is how long the data of a disk that was detached, or whose service was deleted, is kept before
	// it is deleted from the host. Attaching the disk again within it brings the data back.
	DiskRetention time.Duration
	// SitesBucket, SitesRegion and SitesEndpoint say where hosts publish static sites.
	// The bucket defaults to the artifact bucket (CP_S3_BUCKET) under SitesPrefix.
	SitesBucket   string
	SitesRegion   string
	SitesEndpoint string
	SitesPrefix   string
}

func (r *reader) loadDeploy() Deploy {
	return Deploy{
		SecretsKeys:   r.secret("CP_SECRETS_KEYS"),
		QueueTimeout:  r.dur("CP_DEPLOY_QUEUE_TIMEOUT", 5*time.Minute),
		RunTimeout:    r.dur("CP_DEPLOY_TIMEOUT", 10*time.Minute),
		PortMin:       r.integer("CP_PORT_MIN", 20000),
		PortMax:       r.integer("CP_PORT_MAX", 29999),
		Concurrency:   r.integer("CP_DEPLOY_CONCURRENCY", 20),
		Poll:          r.dur("CP_DEPLOY_POLL", time.Second),
		DrainDelay:    r.dur("CP_DEPLOY_DRAIN_DELAY", 2*time.Second),
		DiskRetention: r.dur("CP_DISK_RETENTION", 7*24*time.Hour),
		ContainerPids: r.integer("CP_CONTAINER_PIDS", 1024),
		SitesBucket:   r.str("CP_SITES_BUCKET", ""),
		SitesRegion:   r.str("CP_SITES_REGION", ""),
		SitesEndpoint: r.str("CP_SITES_ENDPOINT", ""),
		SitesPrefix:   r.str("CP_SITES_PREFIX", "sites"),
	}
}

func (d Deploy) validate() []error {
	var errs []error
	if d.QueueTimeout < time.Second || d.RunTimeout < time.Second {
		errs = append(errs, errors.New("CP_DEPLOY_QUEUE_TIMEOUT and CP_DEPLOY_TIMEOUT must be at least 1s"))
	}
	if d.DiskRetention < 0 {
		errs = append(errs, errors.New("CP_DISK_RETENTION must not be negative"))
	}
	if d.PortMin < 1024 || d.PortMax > 65535 || d.PortMin > d.PortMax {
		errs = append(errs, errors.New("CP_PORT_MIN and CP_PORT_MAX must satisfy 1024 <= min <= max <= 65535"))
	}
	if d.Concurrency < 1 || d.Concurrency > 500 {
		errs = append(errs, errors.New("CP_DEPLOY_CONCURRENCY must be between 1 and 500"))
	}
	if d.ContainerPids < 16 || d.ContainerPids > 65536 {
		errs = append(errs, errors.New("CP_CONTAINER_PIDS must be between 16 and 65536"))
	}
	if d.DrainDelay < 0 || d.DrainDelay > time.Minute {
		errs = append(errs, errors.New("CP_DEPLOY_DRAIN_DELAY must be between 0 and 1m"))
	}
	if d.Poll < 10*time.Millisecond || d.Poll > time.Minute {
		errs = append(errs, errors.New("CP_DEPLOY_POLL must be between 10ms and 1m"))
	}
	return errs
}
