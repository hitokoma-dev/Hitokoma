// Package version holds build information, set at link time with -ldflags.
package version

var (
	// Version is the release version, or "dev" for local builds.
	Version = "dev"
	// Commit is the short git commit the binary was built from.
	Commit = "unknown"
)
