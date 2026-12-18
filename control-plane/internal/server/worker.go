package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"transform-deploy/control-plane/internal/build"
	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/entitlements"
	"transform-deploy/control-plane/internal/gitprovider"
	"transform-deploy/control-plane/internal/jobs"
	"transform-deploy/control-plane/internal/registry"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/store/db"
	"transform-deploy/core/gitmirror"
)

// Worker is a fully wired worker role: it claims build jobs and runs them.
type Worker struct {
	Cfg     *config.Worker
	Log     *slog.Logger
	Store   *store.Store
	Runner  *build.Runner
	Builder build.Sandbox
	Jobs    *jobs.Client
	Metrics *prometheus.Registry

	finished *prometheus.CounterVec
	duration prometheus.Histogram
}

// NewWorker builds the worker role. It does not contact Docker; Run does.
func NewWorker(cfg *config.Worker, log *slog.Logger, st *store.Store) (*Worker, error) {
	g := cfg.GitHub
	prov, err := gitprovider.NewGitHub(gitprovider.Config{
		AppID: g.AppID, APIURL: g.APIURL, WebURL: g.WebURL, PrivateKeyPEM: g.PrivateKeyPEM,
	})
	if err != nil {
		return nil, fmt.Errorf("github app: %w", err)
	}
	secret, err := registry.TicketSecret(cfg.SessionSecret)
	if err != nil {
		return nil, err
	}
	b := cfg.Build
	dc := build.DockerConfig{
		Image: b.Image, Network: b.Network, DNS: b.DNS,
		Limits: build.Limits{
			CPUs: b.CPUs, MemoryBytes: int64(b.MemoryMB) << 20, DiskBytes: int64(b.DiskMB) << 20, PIDs: int64(b.PIDs),
			Timeout: b.Timeout, MaxSourceBytes: int64(b.MaxSourceMB) << 20, MaxImageBytes: int64(b.MaxImageMB) << 20,
			MaxArtifactBytes: int64(b.MaxArtifactMB) << 20,
		},
	}
	var builder build.Sandbox
	switch b.Sandbox {
	case "firecracker":
		dc.Image = b.VMImage
		builder, err = build.NewFirecrackerBuilder(build.FirecrackerConfig{DockerConfig: dc, BootTimeout: b.VMBootTimeout}, log)
	default:
		builder, err = build.NewDockerBuilder(dc, log)
	}
	if err != nil {
		return nil, err
	}
	log.Info("build sandbox", "sandbox", b.Sandbox, "image", dc.Image)
	host, _ := os.Hostname()
	plans := entitlements.New(entitlements.StoreSource{Q: st.Queries})
	r := &build.Runner{
		Cfg: build.RunnerConfig{
			WorkerID: fmt.Sprintf("%s-%d-%s", host, os.Getpid(), time.Now().Format("150405")), WorkDir: b.WorkDir,
			OrgConcurrency: b.OrgConcurrency, LogMaxBytes: int64(b.LogMaxKB) << 10, Limits: builder.Limits(),
			// The plan decides how many builds an organization runs at once; the setting above
			// only applies if the plan cannot be read.
			OrgLimit: func(ctx context.Context, org uuid.UUID) (int, error) {
				p, err := plans.PlanOf(ctx, org)
				if err != nil {
					return 0, err
				}
				return p.Limits.ConcurrentBuilds, nil
			},
		},
		Store: st, Log: log, Provider: prov, Builder: builder,
		Mirror:   &gitmirror.Mirror{AllowInsecureHTTP: cfg.AllowInsecureHTTP},
		Registry: &registry.Client{Addr: cfg.Registry.Addr, Insecure: cfg.Registry.Insecure},
		Tickets:  registry.Tickets{Secret: secret},
	}
	if cfg.Blob.Enabled() {
		bs, err := OpenBlob(context.Background(), cfg.Blob, cfg.AllowInsecureHTTP)
		if err != nil {
			return nil, err
		}
		r.Blob = bs
	}
	if err := r.Init(); err != nil {
		return nil, err
	}
	jc, err := jobs.NewBuildClient(st.Pool, log, r, b.Concurrency, b.Timeout+10*time.Minute)
	if err != nil {
		return nil, err
	}
	w := &Worker{Cfg: cfg, Log: log, Store: st, Runner: r, Builder: builder, Jobs: jc, Metrics: prometheus.NewRegistry()}
	w.finished = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "cp_builds_finished_total", Help: "Builds that reached a final state, by status and failure class.",
	}, []string{"status", "failure"})
	w.duration = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name: "cp_build_duration_seconds", Help: "Time from a worker starting a build to its final state.",
		Buckets: []float64{5, 15, 30, 60, 120, 300, 600, 1200, 1800},
	})
	w.Metrics.MustRegister(w.finished, w.duration, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	r.Finished = func(ctx context.Context, bd db.Build) {
		fail := ""
		if bd.Failure != nil {
			fail = *bd.Failure
		}
		w.finished.WithLabelValues(bd.Status, fail).Inc()
		if bd.StartedAt != nil && bd.FinishedAt != nil {
			w.duration.Observe(bd.FinishedAt.Sub(*bd.StartedAt).Seconds())
		}
		if bd.Status == "succeeded" {
			// The deployments that wait for this build are planned by the api role. If this
			// insert is lost (we crash here), its periodic sweep finds them.
			if err := jc.BuildFinished(context.WithoutCancel(ctx), bd.ID); err != nil {
				log.ErrorContext(ctx, "schedule the deployments of a finished build", "build_id", bd.ID.String(), "err", err)
			}
		}
	}
	return w, nil
}

// Run serves until ctx is cancelled: it checks Docker, then runs builds.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.Builder.Preflight(ctx); err != nil {
		return fmt.Errorf("builder: %w", err)
	}
	if err := w.Jobs.Start(ctx); err != nil {
		return fmt.Errorf("start jobs: %w", err)
	}
	jctx, stopJanitor := context.WithCancel(ctx)
	defer stopJanitor()
	go w.Runner.RunJanitor(jctx, w.Builder, time.Minute)

	var srv *http.Server
	errc := make(chan error, 1)
	if w.Cfg.MetricsAddr != "" {
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", promhttp.HandlerFor(w.Metrics, promhttp.HandlerOpts{}))
		mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte("ok\n")) })
		srv = &http.Server{Addr: w.Cfg.MetricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
		if err != nil {
			return fmt.Errorf("listen %s: %w", srv.Addr, err)
		}
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	w.Log.InfoContext(ctx, "worker started", "worker", w.Runner.WorkerID(), "concurrency", w.Cfg.Build.Concurrency)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	w.Log.InfoContext(ctx, "worker shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), w.Cfg.ShutdownGrace)
	defer cancel()
	var errs []error
	if srv != nil {
		errs = append(errs, srv.Shutdown(sctx))
	}
	// Running builds are handed back to the queue; another worker finishes them.
	errs = append(errs, w.Jobs.Stop(sctx))
	return errors.Join(errs...)
}
