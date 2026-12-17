package main

// Hitokoma as npm installs it. `npm install -g hitokoma` puts the program in npm's global
// folder, where it stays, and a launcher named hitokoma on PATH. Anywhere else under a
// node_modules folder it's there for now: in the cache of npx, or of another such command,
// which may be cleared, or in one project. A command or a setting that outlives this run
// then names the package, never the program's path.

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// self is this program's own path. A variable, so tests run it from an npm folder.
var self = os.Executable

// passing says whether the program at path is one npm put there for now.
func passing(path string) bool {
	if !slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "node_modules") {
		return false
	}
	found, err := exec.LookPath("hitokoma")
	return err != nil || !npmLauncher(found, path)
}

// passingSelf is passing for this program.
func passingSelf() bool {
	path, err := self()
	return err == nil && passing(path)
}

// npxLine runs this version of the program from npm, whatever the cache holds.
func npxLine() string { return "npx -y hitokoma@" + version.Version }

// npmLauncher says whether found, the hitokoma on PATH, is the launcher of the global npm
// install that path, this program, belongs to. On macOS and Linux it's a link into the
// package; on Windows a .cmd file beside node_modules.
func npmLauncher(found, path string) bool {
	if filepath.Base(filepath.Dir(found)) == ".bin" {
		return false // one project's own, on PATH only while npm runs
	}
	modules := filepath.Join(filepath.Dir(found), "node_modules")
	if to, err := filepath.EvalSymlinks(found); err == nil {
		if before, ok := strings.CutSuffix(to, filepath.FromSlash("/hitokoma/bin/hitokoma.js")); ok {
			modules = before
		}
	}
	if to, err := filepath.EvalSymlinks(modules); err == nil {
		modules = to
	}
	if to, err := filepath.EvalSymlinks(path); err == nil {
		path = to
	}
	// npm puts the program's own package inside hitokoma's, or beside it.
	in, err := filepath.Rel(modules, path)
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(filepath.ToSlash(in), "/")
	return first == "hitokoma" || first == "@hitokoma"
}
