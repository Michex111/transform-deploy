package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"
)

// Build holds the build worker's settings.
type Build struct {
	WorkDir        string // checkouts and outputs; use a quota'd or dedicated filesystem
	Sandbox        string // "docker" (a rootless BuildKit container) or "firecracker" (a microVM per build)
	Image          string // rootless BuildKit image (docker sandbox)
	VMImage        string // microVM runner image (firecracker sandbox)
	VMBootTimeout  time.Duration
	Network        string // Docker network builders run on
	DNS            []netip.Addr
	Concurrency    int // builds one worker runs at once
	OrgConcurrency int // builds one organization may run at once, over all workers
	Timeout        time.Duration
	CPUs           float64
	MemoryMB       int
	DiskMB         int
	PIDs           int
	MaxSourceMB    int
	MaxImageMB     int
	MaxArtifactMB  int
	LogMaxKB       int
}

// Registry holds the container registry settings.
type Registry struct {
	// Addr is host:port of the registry as workers and deploy hosts reach it.
	Addr string
	// Insecure makes workers use plain http (development only).
	Insecure bool
	// Service and Issuer must equal the registry's auth.token.service and .issuer.
	Service string
	Issuer  string
	// KeyDir holds token.key; setting it turns the token endpoint on in the api role.
	KeyDir   string
	TokenTTL time.Duration
}

// Blob holds object storage settings: a directory or an S3 bucket.
type Blob struct {
	Dir         string
	S3Endpoint  string
	S3Bucket    string
	S3AccessKey string
	S3SecretKey string
	S3Region    string
	S3Secure    bool
}

// Enabled reports whether any object storage is configured.
func (b Blob) Enabled() bool { return b.Dir != "" || b.S3Endpoint != "" }

// Enabled reports whether the registry is configured.
func (r Registry) Enabled() bool { return r.Addr != "" }

func (r *reader) loadBuild() Build {
	dns := []netip.Addr{}
	for _, s := range r.list("CP_BUILD_DNS", "1.1.1.1,8.8.8.8") {
		a, err := netip.ParseAddr(s)
		if err != nil {
			r.errs = append(r.errs, fmt.Errorf("CP_BUILD_DNS: %q is not an address", s))
			continue
		}
		dns = append(dns, a)
	}
	return Build{
		WorkDir:        r.str("CP_BUILD_WORK_DIR", "data/builds"),
		Sandbox:        r.str("CP_BUILD_SANDBOX", "docker"),
		Image:          r.str("CP_BUILD_IMAGE", "moby/buildkit:v0.35.2-rootless"),
		VMImage:        r.str("CP_BUILD_VM_IMAGE", "transform-vmrunner:dev"),
		VMBootTimeout:  r.dur("CP_BUILD_VM_BOOT_TIMEOUT", 90*time.Second),
		Network:        r.str("CP_BUILD_NETWORK", "cp-build"),
		DNS:            dns,
		Concurrency:    r.integer("CP_BUILD_CONCURRENCY", 2),
		OrgConcurrency: r.integer("CP_BUILD_ORG_CONCURRENCY", 2),
		Timeout:        r.dur("CP_BUILD_TIMEOUT", 30*time.Minute),
		CPUs:           float64(r.integer("CP_BUILD_CPUS", 2)),
		MemoryMB:       r.integer("CP_BUILD_MEMORY_MB", 6144),
		DiskMB:         r.integer("CP_BUILD_DISK_MB", 4096),
		PIDs:           r.integer("CP_BUILD_PIDS", 2048),
		MaxSourceMB:    r.integer("CP_BUILD_MAX_SOURCE_MB", 1024),
		MaxImageMB:     r.integer("CP_BUILD_MAX_IMAGE_MB", 4096),
		MaxArtifactMB:  r.integer("CP_BUILD_MAX_ARTIFACT_MB", 512),
		LogMaxKB:       r.integer("CP_BUILD_LOG_MAX_KB", 8192),
	}
}

func (r *reader) loadRegistry() Registry {
	return Registry{
		Addr:     r.str("CP_REGISTRY_ADDR", ""),
		Insecure: r.boolean("CP_REGISTRY_INSECURE", false),
		Service:  r.str("CP_REGISTRY_SERVICE", "transform-registry"),
		Issuer:   r.str("CP_REGISTRY_ISSUER", "transform-cp"),
		KeyDir:   r.str("CP_REGISTRY_KEY_DIR", ""),
		TokenTTL: r.dur("CP_REGISTRY_TOKEN_TTL", 5*time.Minute),
	}
}

func (r *reader) loadBlob() Blob {
	return Blob{
		Dir:         r.str("CP_BLOB_DIR", ""),
		S3Endpoint:  r.str("CP_S3_ENDPOINT", ""),
		S3Bucket:    r.str("CP_S3_BUCKET", ""),
		S3AccessKey: r.secret("CP_S3_ACCESS_KEY"),
		S3SecretKey: r.secret("CP_S3_SECRET_KEY"),
		S3Region:    r.str("CP_S3_REGION", "us-east-1"),
		S3Secure:    r.boolean("CP_S3_SECURE", true),
	}
}

func (b Build) validate() []error {
	var errs []error
	if b.Concurrency < 1 || b.Concurrency > 64 {
		errs = append(errs, errors.New("CP_BUILD_CONCURRENCY must be between 1 and 64"))
	}
	if b.OrgConcurrency < 1 {
		errs = append(errs, errors.New("CP_BUILD_ORG_CONCURRENCY must be at least 1"))
	}
	if b.Timeout < time.Minute {
		errs = append(errs, errors.New("CP_BUILD_TIMEOUT must be at least 1m"))
	}
	if b.CPUs < 1 || b.MemoryMB < 512 || b.DiskMB < 256 || b.PIDs < 128 {
		errs = append(errs, errors.New("CP_BUILD_CPUS, _MEMORY_MB, _DISK_MB and _PIDS are below the minimum a build needs (1, 512, 256, 128)"))
	}
	if b.DiskMB > b.MemoryMB {
		errs = append(errs, errors.New("CP_BUILD_DISK_MB must not exceed CP_BUILD_MEMORY_MB: scratch space is memory-backed and counts against the memory limit"))
	}
	if b.MaxSourceMB < 1 || b.MaxImageMB < 1 || b.MaxArtifactMB < 1 || b.LogMaxKB < 16 {
		errs = append(errs, errors.New("CP_BUILD_MAX_*_MB and CP_BUILD_LOG_MAX_KB must be positive (log at least 16)"))
	}
	switch b.Sandbox {
	case "docker":
	case "firecracker":
		if b.MemoryMB-b.DiskMB < 512 {
			errs = append(errs, errors.New("CP_BUILD_MEMORY_MB must exceed CP_BUILD_DISK_MB by at least 512 with CP_BUILD_SANDBOX=firecracker: the VM's own memory is what is left after the scratch disk"))
		}
		if b.VMImage == "" || strings.ContainsAny(b.VMImage, " \t\n") {
			errs = append(errs, errors.New("CP_BUILD_VM_IMAGE is not an image reference"))
		}
		if b.VMBootTimeout < 10*time.Second {
			errs = append(errs, errors.New("CP_BUILD_VM_BOOT_TIMEOUT must be at least 10s"))
		}
	default:
		errs = append(errs, fmt.Errorf("CP_BUILD_SANDBOX must be docker or firecracker, not %q", b.Sandbox))
	}
	if b.Image == "" || strings.ContainsAny(b.Image, " \t\n") {
		errs = append(errs, errors.New("CP_BUILD_IMAGE is not an image reference"))
	}
	for _, d := range b.DNS {
		if !d.IsGlobalUnicast() || d.IsPrivate() {
			errs = append(errs, fmt.Errorf("CP_BUILD_DNS: %s must be a public address (private ranges are unreachable from a builder)", d))
		}
	}
	return errs
}

func (r Registry) validate(insecureOK bool, needKey bool) []error {
	var errs []error
	if r.Addr == "" {
		if r.KeyDir != "" {
			errs = append(errs, errors.New("CP_REGISTRY_ADDR is required with CP_REGISTRY_KEY_DIR"))
		}
		return errs
	}
	if strings.Contains(r.Addr, "://") || strings.Contains(r.Addr, "/") {
		errs = append(errs, errors.New("CP_REGISTRY_ADDR is host:port, without a scheme or path"))
	}
	if r.Insecure && !insecureOK {
		errs = append(errs, errors.New("CP_REGISTRY_INSECURE needs CP_ALLOW_INSECURE_HTTP=true (development only)"))
	}
	if needKey && r.KeyDir == "" {
		errs = append(errs, errors.New("CP_REGISTRY_KEY_DIR is required (run `transform-cp registry init`)"))
	}
	if r.Service == "" || r.Issuer == "" {
		errs = append(errs, errors.New("CP_REGISTRY_SERVICE and CP_REGISTRY_ISSUER must not be empty"))
	}
	return errs
}

func (b Blob) validate() []error {
	var errs []error
	if b.Dir != "" && b.S3Endpoint != "" {
		errs = append(errs, errors.New("set either CP_BLOB_DIR or CP_S3_ENDPOINT, not both"))
	}
	if b.S3Endpoint != "" {
		if strings.Contains(b.S3Endpoint, "://") {
			errs = append(errs, errors.New("CP_S3_ENDPOINT is host:port, without a scheme (use CP_S3_SECURE)"))
		}
		if b.S3Bucket == "" || b.S3AccessKey == "" || b.S3SecretKey == "" {
			errs = append(errs, errors.New("CP_S3_BUCKET, CP_S3_ACCESS_KEY and CP_S3_SECRET_KEY are required with CP_S3_ENDPOINT"))
		}
	}
	return errs
}

// Worker is the configuration of the worker role, which needs far less than the api.
type Worker struct {
	Env               string
	LogLevel          slog.Level
	DatabaseURL       string
	MetricsAddr       string
	AllowInsecureHTTP bool
	SessionSecret     []byte // derives the registry ticket key, as in the api role
	GitHub            GitHub
	Build             Build
	Registry          Registry
	Blob              Blob
	ShutdownGrace     time.Duration
}

// LoadWorker reads and validates the worker role's configuration.
func LoadWorker(get Getenv) (*Worker, error) {
	r := &reader{get: get}
	w := &Worker{
		Env:               r.str("CP_ENV", "development"),
		DatabaseURL:       r.secret("CP_DATABASE_URL"),
		MetricsAddr:       r.str("CP_WORKER_METRICS_ADDR", "127.0.0.1:9465"),
		AllowInsecureHTTP: r.boolean("CP_ALLOW_INSECURE_HTTP", false),
		ShutdownGrace:     r.dur("CP_SHUTDOWN_GRACE", 30*time.Second),
	}
	w.GitHub = GitHub{
		AppID:  int64(r.integer("CP_GITHUB_APP_ID", 0)),
		APIURL: strings.TrimRight(r.str("CP_GITHUB_API_URL", "https://api.github.com"), "/"),
		WebURL: strings.TrimRight(r.str("CP_GITHUB_WEB_URL", "https://github.com"), "/"),
	}
	if k := r.secret("CP_GITHUB_PRIVATE_KEY"); k != "" {
		w.GitHub.PrivateKeyPEM = []byte(k)
	}
	if s := r.secret("CP_SESSION_SECRET"); s != "" {
		w.SessionSecret = []byte(s)
	}
	w.Build, w.Registry, w.Blob = r.loadBuild(), r.loadRegistry(), r.loadBlob()
	lvl := r.str("CP_LOG_LEVEL", "info")

	errs := append([]error{}, r.errs...)
	if w.Env != "development" && w.Env != "production" {
		errs = append(errs, fmt.Errorf("CP_ENV must be development or production, got %q", w.Env))
	}
	if err := w.LogLevel.UnmarshalText([]byte(lvl)); err != nil {
		errs = append(errs, fmt.Errorf("CP_LOG_LEVEL: %w", err))
	}
	if w.DatabaseURL == "" {
		errs = append(errs, errors.New("CP_DATABASE_URL is required"))
	}
	if len(w.SessionSecret) < 32 {
		errs = append(errs, errors.New("CP_SESSION_SECRET is required and must be at least 32 bytes (the same as the api role)"))
	}
	if w.GitHub.AppID == 0 || len(w.GitHub.PrivateKeyPEM) == 0 {
		errs = append(errs, errors.New("CP_GITHUB_APP_ID and CP_GITHUB_PRIVATE_KEY are required: builds fetch code as the GitHub App"))
	}
	if !w.AllowInsecureHTTP {
		for name, v := range map[string]string{"CP_GITHUB_API_URL": w.GitHub.APIURL, "CP_GITHUB_WEB_URL": w.GitHub.WebURL} {
			if !strings.HasPrefix(v, "https://") {
				errs = append(errs, fmt.Errorf("%s must be https", name))
			}
		}
	}
	if w.Env == "production" && w.AllowInsecureHTTP {
		errs = append(errs, errors.New("CP_ALLOW_INSECURE_HTTP is not allowed in production"))
	}
	if !w.Registry.Enabled() {
		errs = append(errs, errors.New("CP_REGISTRY_ADDR is required: container builds are pushed there"))
	}
	errs = append(errs, w.Build.validate()...)
	errs = append(errs, w.Registry.validate(w.AllowInsecureHTTP, false)...)
	errs = append(errs, w.Blob.validate()...)
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return w, nil
}

// LoadBlob reads the object storage settings alone, for commands that only need it.
func LoadBlob(get Getenv) (Blob, error) {
	r := &reader{get: get}
	b := r.loadBlob()
	if err := errors.Join(r.errs...); err != nil {
		return Blob{}, err
	}
	return b, nil
}
