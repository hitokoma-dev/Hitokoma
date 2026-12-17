// Command npm makes Hitokoma's npm packages, each in its own folder: `hitokoma`, the
// command people install, and one package under @hitokoma/ for each system, with the
// program for it. npm installs the one that matches the machine, since the first lists them
// all as optional dependencies, so nothing is downloaded by an install script. Run from the
// repository's root; publish.mjs publishes the folders.
//
//	go run ./packaging/npm -version 0.4.1 -commit 1a2b3c4
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hitokoma-dev/hitokoma/packaging/internal/program"
)

// System is a system with a package of its own: as Go names it, and as Node does.
type System struct {
	program.Target
	Platform, CPU string
}

// Package is the name of the package that holds the program for s. hitokoma.js looks for
// it by this name.
func (s System) Package() string { return "@hitokoma/" + s.Folder() }

// Folder is the package's folder in the output.
func (s System) Folder() string { return s.Platform + "-" + s.CPU }

// Systems are the ones the release has programs for.
var Systems = []System{
	{program.Target{OS: "darwin", Arch: "amd64"}, "darwin", "x64"},
	{program.Target{OS: "darwin", Arch: "arm64"}, "darwin", "arm64"},
	{program.Target{OS: "linux", Arch: "amd64"}, "linux", "x64"},
	{program.Target{OS: "linux", Arch: "arm64"}, "linux", "arm64"},
	{program.Target{OS: "windows", Arch: "amd64"}, "win32", "x64"},
	{program.Target{OS: "windows", Arch: "arm64"}, "win32", "arm64"},
}

// packageJSON is what each package says of itself, in the order it's written.
type packageJSON struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	// MCPName ties the package to its entry in the MCP Registry, which checks it.
	MCPName  string            `json:"mcpName,omitempty"`
	Keywords []string          `json:"keywords,omitempty"`
	Homepage string            `json:"homepage"`
	Bugs     string            `json:"bugs"`
	License  string            `json:"license"`
	Repo     map[string]string `json:"repository"`
	Bin      map[string]string `json:"bin,omitempty"`
	Files    []string          `json:"files"`
	OS       []string          `json:"os,omitempty"`
	CPU      []string          `json:"cpu,omitempty"`
	Engines  map[string]string `json:"engines"`
	// Optional are the systems' packages, each at this very version.
	Optional map[string]string `json:"optionalDependencies,omitempty"`
	// PreferUnplugged has Yarn keep the program as a file, so it can be run.
	PreferUnplugged bool `json:"preferUnplugged,omitempty"`
}

func describe(name, version, description string) packageJSON {
	return packageJSON{
		Name: name, Version: version, Description: description,
		Homepage: "https://hitokoma.dev",
		Bugs:     "https://github.com/hitokoma-dev/Hitokoma/issues",
		License:  "Apache-2.0",
		// npm publishes from GitHub only for the repository named here, letter for letter.
		Repo:    map[string]string{"type": "git", "url": "git+https://github.com/hitokoma-dev/Hitokoma.git"},
		Files:   []string{"bin"},
		Engines: map[string]string{"node": ">=18"},
	}
}

func main() {
	var o Options
	flag.StringVar(&o.Version, "version", "", "the version, as 0.4.1")
	flag.StringVar(&o.Commit, "commit", "", "the commit it's built from")
	flag.StringVar(&o.Out, "out", filepath.Join("build", "npm"), "the folder to make the packages in; a package there from before is replaced")
	flag.Parse()
	o.Systems = Systems
	if err := Build(o); err != nil {
		fmt.Fprintln(os.Stderr, "npm:", err)
		os.Exit(1)
	}
}

// Options say what Build makes.
type Options struct {
	program.Source
	// Out is the folder the packages are made in. One made there before is replaced; what
	// else it holds is left alone.
	Out string
	// Systems are the ones to build programs for. The package people install lists them all
	// either way.
	Systems []System
}

// Build writes the packages' folders: Out/hitokoma, and one for each system.
func Build(o Options) error {
	if err := o.Check(); err != nil {
		return err
	}
	out, err := filepath.Abs(o.Out)
	if err != nil {
		return err
	}
	folders := []string{"hitokoma"}
	for _, s := range Systems {
		folders = append(folders, s.Folder())
	}
	for _, folder := range folders {
		if old := filepath.Join(out, folder); !replaceable(old) {
			return fmt.Errorf("%s isn't a package made here: give -out another folder", old)
		}
	}
	for _, folder := range folders {
		if err := os.RemoveAll(filepath.Join(out, folder)); err != nil {
			return err
		}
	}
	dir := filepath.Join(o.Root, "packaging", "npm")

	root := describe("hitokoma", o.Version, "A self-hosted home for the pages your agents build: an MCP server and its hub, on your own machine.")
	root.MCPName = "io.github.hitokoma-dev/hitokoma"
	root.Keywords = []string{"mcp", "mcp-server", "agents", "dashboard", "self-hosted"}
	root.Bin = map[string]string{"hitokoma": "bin/hitokoma.js"}
	root.Optional = map[string]string{}
	for _, s := range Systems {
		root.Optional[s.Package()] = o.Version
	}
	main := filepath.Join(out, "hitokoma")
	err = errors.Join(
		write(main, root),
		copyFile(filepath.Join(dir, "hitokoma.js"), filepath.Join(main, "bin", "hitokoma.js"), 0o755),
		copyFile(filepath.Join(dir, "README.md"), filepath.Join(main, "README.md"), 0o644),
		copyFile(filepath.Join(o.Root, "LICENSE"), filepath.Join(main, "LICENSE"), 0o644),
	)
	if err != nil {
		return err
	}
	for _, s := range o.Systems {
		p := describe(s.Package(), o.Version, fmt.Sprintf("The Hitokoma program for %s on %s. Install `hitokoma`, which brings it.", s.Platform, s.CPU))
		p.OS, p.CPU, p.PreferUnplugged = []string{s.Platform}, []string{s.CPU}, true
		folder := filepath.Join(out, s.Folder())
		readme := fmt.Sprintf("# %s\n\nThe [Hitokoma](https://www.npmjs.com/package/hitokoma) program for %s on %s.\nInstall `hitokoma`, which brings the one for your machine.\n", p.Name, s.Platform, s.CPU)
		err := errors.Join(
			write(folder, p),
			put(filepath.Join(folder, "README.md"), []byte(readme), 0o644),
			copyFile(filepath.Join(o.Root, "LICENSE"), filepath.Join(folder, "LICENSE"), 0o644),
			o.Build(s.Target, filepath.Join(folder, "bin", s.Name())),
		)
		if err != nil {
			return err
		}
	}
	return nil
}

// replaceable says whether folder holds a package Build made, or nothing is there. A checkout
// of this repository is a folder named hitokoma too, with a package.json of that name.
func replaceable(folder string) bool {
	if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	body, err := os.ReadFile(filepath.Join(folder, "package.json")) //nolint:gosec // the folder this was asked to fill
	if err != nil {
		return false
	}
	var p packageJSON
	return json.Unmarshal(body, &p) == nil && slices.Equal(p.Files, []string{"bin"}) &&
		(p.MCPName != "" || strings.HasPrefix(p.Name, "@hitokoma/"))
}

// write writes a package's package.json in its folder.
func write(folder string, p packageJSON) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // >=18 reads as typed
	enc.SetIndent("", "  ")
	if err := enc.Encode(p); err != nil {
		return err
	}
	return put(filepath.Join(folder, "package.json"), b.Bytes(), 0o644)
}

func copyFile(from, to string, mode os.FileMode) error {
	body, err := os.ReadFile(from) //nolint:gosec // the repository's own files
	if err != nil {
		return err
	}
	return put(to, body, mode)
}

func put(to string, body []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil { //nolint:gosec // files to publish
		return err
	}
	return os.WriteFile(to, body, mode) //nolint:gosec // in the folder this was asked to fill
}
