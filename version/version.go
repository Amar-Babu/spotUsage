// Package version holds build-time metadata injected via -ldflags by both
// the backend and the CLI, so `spotusage version` and the backend's startup
// log always agree on what's actually running.
package version

var (
	Version   = "dev"
	Commit    = "none"
	BuildDate = "unknown"
)
