// Command mcpb builds Hitokoma's MCP bundle, hitokoma-mcp.mcpb: what Claude Desktop, and
// other clients that take bundles, install in one step. It's a zip of manifest.json, the
// icon, the licence, the launcher and the program for each system the bundle runs on.
// GoReleaser runs it before a release's builds, and the release carries the bundle beside
// the archives, in checksums.txt. Run from the repository's root:
//
//	go run ./packaging/mcpb -version 0.4.0 -commit 1a2b3c4
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"time"
)

// Target is a system the bundle carries the program for.
type Target struct{ OS, Arch string }

// Path is where the program for t sits in the bundle: launch.sh and the manifest's
// Windows entry name these paths.
func (t Target) Path() string {
	name := "hitokoma"
	if t.OS == "windows" {
		name += ".exe"
	}
	return path.Join("server", t.OS, t.Arch, name)
}

// Targets are the systems the bundle runs on. Windows on Arm runs the amd64 program.
var Targets = []Target{
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"linux", "amd64"}, {"linux", "arm64"},
	{"windows", "amd64"},
}

// placeholder is the version manifest.json holds in the repository, put in place by Build.
const placeholder = `"version": "0.0.0"`

// semver is the shape of a version a bundle may carry.
var semver = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// madeAt is every file's time in the bundle, so that building one commit twice makes the
// same file.
var madeAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func main() {
	version := flag.String("version", "", "the version, as 0.4.0")
	commit := flag.String("commit", "", "the commit it's built from")
	out := flag.String("out", filepath.Join("build", "hitokoma-mcp.mcpb"), "where to write the bundle")
	flag.Parse()
	sum, err := Build(Options{Version: *version, Commit: *commit, Out: *out, Targets: Targets})
	if err != nil {
		fmt.Fprintln(os.Stderr, "mcpb:", err)
		os.Exit(1)
	}
	fmt.Printf("%s  %s\n", sum, *out)
}

// Options say what Build makes.
type Options struct {
	Version, Commit string
	// Out is the bundle's path. Its folder is made if need be.
	Out string
	// Root is the repository's root; empty for the working directory.
	Root    string
	Targets []Target
}

// Build compiles the program for each target with the release's flags, writes the bundle
// and returns its SHA-256 in hex.
func Build(o Options) (string, error) {
	if !semver.MatchString(o.Version) {
		return "", fmt.Errorf("-version %q isn't a version such as 0.4.0", o.Version)
	}
	dir := filepath.Join(o.Root, "packaging", "mcpb")
	manifest, err := os.ReadFile(filepath.Join(dir, "manifest.json")) //nolint:gosec // the repository's own file
	if err != nil {
		return "", err
	}
	if bytes.Count(manifest, []byte(placeholder)) != 1 {
		return "", fmt.Errorf("manifest.json should hold %s once, for the version", placeholder)
	}
	manifest = bytes.Replace(manifest, []byte(placeholder), fmt.Appendf(nil, `"version": %q`, o.Version), 1)

	work, err := os.MkdirTemp("", "hitokoma-mcpb-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(work) }()
	gocmd := os.Getenv("GO")
	if gocmd == "" {
		gocmd = "go"
	}
	ldflags := "-s -w -X github.com/hitokoma-dev/hitokoma/internal/version.Version=" + o.Version +
		" -X github.com/hitokoma-dev/hitokoma/internal/version.Commit=" + o.Commit
	for _, t := range o.Targets {
		cmd := exec.CommandContext(context.Background(), gocmd, "build", "-trimpath", "-ldflags", ldflags, //nolint:gosec // the go command, with this program's own arguments
			"-o", filepath.Join(work, filepath.FromSlash(t.Path())), "./cmd/hitokoma")
		cmd.Dir = o.Root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.OS, "GOARCH="+t.Arch)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("build for %s/%s: %w", t.OS, t.Arch, err)
		}
	}

	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	add := func(name string, mode os.FileMode, body io.Reader) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: madeAt}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err == nil {
			_, err = io.Copy(w, body)
		}
		return err
	}
	file := func(name, from string, mode os.FileMode) error {
		f, err := os.Open(from) //nolint:gosec // the repository's files and the programs built here
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		return add(name, mode, f)
	}
	err = errors.Join(
		add("manifest.json", 0o644, bytes.NewReader(manifest)),
		file("icon.png", filepath.Join(dir, "icon.png"), 0o644),
		file("LICENSE", filepath.Join(o.Root, "LICENSE"), 0o644),
		file("server/launch.sh", filepath.Join(dir, "launch.sh"), 0o755),
	)
	for _, t := range o.Targets {
		err = errors.Join(err, file(t.Path(), filepath.Join(work, filepath.FromSlash(t.Path())), 0o755))
	}
	if err = errors.Join(err, zw.Close()); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(o.Out), 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(o.Out, zipped.Bytes(), 0o644); err != nil { //nolint:gosec // a file to publish
		return "", err
	}
	sum := sha256.Sum256(zipped.Bytes())
	return hex.EncodeToString(sum[:]), nil
}
