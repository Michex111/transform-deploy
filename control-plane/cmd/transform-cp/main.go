// Command transform-cp is the control plane server. One binary, several roles.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"transform-deploy/control-plane/internal/config"
	"transform-deploy/control-plane/internal/cpadmin"
	"transform-deploy/control-plane/internal/edge"
	"transform-deploy/control-plane/internal/server"
	"transform-deploy/control-plane/internal/store"
	"transform-deploy/control-plane/internal/version"
)

const usage = `usage: transform-cp <role>

roles:
  api       REST API, login and (later) webhooks and the agent gateway
  migrate   apply database migrations and exit
  worker    build worker: claims build jobs and runs them in isolated BuildKit containers
  edge      HTTP router: serves services and static sites by hostname
  ca        create the agent CA          (transform-cp ca init ...)
  registry  create the registry token key (transform-cp registry init ...)
  secrets   rotate the key that protects environment variables (transform-cp secrets keygen|rewrap)
  hosts     manage deploy hosts          (transform-cp hosts enroll|list|disable|enable ...)
  edges     manage edge routers' tokens  (transform-cp edges add|list|revoke ...)
  archive   read what retention removed  (transform-cp archive get --table T ...)
  version   print the version

Configuration is read from CP_* environment variables; see README.md.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, "transform-cp", version.Version)
		return 0
	case "api":
		return runAPI(stderr)
	case "migrate":
		return runMigrate(stderr)
	case "ca":
		return cpadmin.CA(args[1:], stdout, stderr)
	case "hosts":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return cpadmin.Hosts(ctx, args[1:], os.Getenv, stdout, stderr)
	case "archive":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return cpadmin.Archive(ctx, args[1:], os.Getenv, stdout, stderr)
	case "edges":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return cpadmin.Edges(ctx, args[1:], os.Getenv, stdout, stderr)
	case "registry":
		return cpadmin.Registry(args[1:], stdout, stderr)
	case "secrets":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return cpadmin.Secrets(ctx, args[1:], os.Getenv, stdout, stderr)
	case "worker":
		return runWorker(stderr)
	case "edge":
		return runEdge(stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "transform-cp: unknown role %q\n\n%s", args[0], usage)
		return 2
	}
}

func runMigrate(stderr io.Writer) int {
	dsn, err := config.DatabaseURL(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp migrate:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := store.Migrate(ctx, dsn); err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp migrate:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stderr, "migrations applied")
	return 0
}

func runAPI(stderr io.Writer) int {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp api: invalid configuration:\n"+err.Error())
		return 2
	}
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	log.Info("starting", "version", version.Version, "config", cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.AutoMigrate {
		if err := store.Migrate(ctx, cfg.DatabaseURL); err != nil {
			log.Error("migrate", "err", err)
			return 1
		}
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("database", "err", err)
		return 1
	}
	defer st.Close()

	app, err := server.New(cfg, log, st)
	if err != nil {
		log.Error("build server", "err", err)
		return 1
	}
	if err := app.BootstrapAdmins(ctx); err != nil {
		log.Error("bootstrap", "err", err)
		return 1
	}
	if err := app.Run(ctx); err != nil {
		log.Error("server", "err", err)
		return 1
	}
	return 0
}

func runWorker(stderr io.Writer) int {
	cfg, err := config.LoadWorker(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp worker: invalid configuration:\n"+err.Error())
		return 2
	}
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	log.Info("starting worker", "version", version.Version, "concurrency", cfg.Build.Concurrency, "org_concurrency", cfg.Build.OrgConcurrency)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("database", "err", err)
		return 1
	}
	defer st.Close()
	w, err := server.NewWorker(cfg, log, st)
	if err != nil {
		log.Error("build worker", "err", err)
		return 1
	}
	if err := w.Run(ctx); err != nil {
		log.Error("worker", "err", err)
		return 1
	}
	return 0
}

func runEdge(stderr io.Writer) int {
	cfg, err := config.LoadEdge(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "transform-cp edge: invalid configuration:\n"+err.Error())
		return 2
	}
	log := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	log.Info("starting edge", "version", version.Version, "domain", cfg.Edge.Domain, "tls", cfg.Edge.TLS)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("database", "err", err)
		return 1
	}
	defer st.Close()
	e, err := edge.New(cfg, log, st)
	if err != nil {
		log.Error("build edge", "err", err)
		return 1
	}
	if err := e.Run(ctx); err != nil {
		log.Error("edge", "err", err)
		return 1
	}
	return 0
}
