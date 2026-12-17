// Package program builds the hitokoma program for the packages made in this folder, with
// the flags the release's own builds have (.goreleaser.yaml).
package program

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
)

// Target is a system the program is built for, as Go names it.
type Target struct{ OS, Arch string }

// Name is the program's file name on t.
func (t Target) Name() string {
	if t.OS == "windows" {
		return "hitokoma.exe"
	}
	return "hitokoma"
}

// Source is what the program is built from.
type Source struct {
	// Root is the repository's root; empty for the working directory.
	Root            string
	Version, Commit string
}

// semver is the shape of a version a package may carry.
var semver = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// Check refuses a version no package may carry.
func (s Source) Check() error {
	if !semver.MatchString(s.Version) {
		return fmt.Errorf("-version %q isn't a version such as 0.4.0", s.Version)
	}
	return nil
}

// Build compiles the program for t and writes it to out, an absolute path. GO names the go
// command when it isn't on PATH.
func (s Source) Build(t Target, out string) error {
	gocmd := os.Getenv("GO")
	if gocmd == "" {
		gocmd = "go"
	}
	ldflags := "-s -w -X github.com/hitokoma-dev/hitokoma/internal/version.Version=" + s.Version +
		" -X github.com/hitokoma-dev/hitokoma/internal/version.Commit=" + s.Commit
	cmd := exec.CommandContext(context.Background(), gocmd, "build", "-trimpath", "-ldflags", ldflags, //nolint:gosec // the go command, with this program's own arguments
		"-o", out, "./cmd/hitokoma")
	cmd.Dir = s.Root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.OS, "GOARCH="+t.Arch)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build for %s/%s: %w", t.OS, t.Arch, err)
	}
	return nil
}
