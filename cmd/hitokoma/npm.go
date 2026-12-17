package main

// Hitokoma as npm installs it. `npm install -g hitokoma` puts the program in npm's global
// folder, where it stays, and a launcher named hitokoma on PATH. `npx hitokoma` puts both in
// npm's cache, which npm may clear: a command or a setting that outlives this run names the
// package there, never the program's path.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// self is this program's own path. A variable, so tests run it from an npm folder.
var self = os.Executable

// fromNpx says whether the program at path is in npx's cache.
func fromNpx(path string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "_npx")
}

// npxLine runs this version of the program from npm, whatever the cache holds.
func npxLine() string { return "npx -y hitokoma@" + version.Version }

// npmLauncher says whether found, the hitokoma on PATH, is the launcher of the npm install
// that path, this program, belongs to. On macOS and Linux it's a link into the package; on
// Windows a .cmd file beside node_modules.
func npmLauncher(found, path string) bool {
	modules := filepath.Join(filepath.Dir(found), "node_modules")
	if to, err := filepath.EvalSymlinks(found); err == nil {
		if before, ok := strings.CutSuffix(to, filepath.FromSlash("/hitokoma/bin/hitokoma.js")); ok {
			modules = before
		}
	}
	if filepath.Base(filepath.Dir(found)) == ".bin" || filepath.Base(modules) != "node_modules" {
		return false // one project's own, on PATH only while npm runs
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
