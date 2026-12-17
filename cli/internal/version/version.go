// Package version holds the build version, set with -ldflags at release time.
package version

// Version is overridden by `-ldflags "-X transform-deploy/cli/internal/version.Version=..."`.
var Version = "dev"
