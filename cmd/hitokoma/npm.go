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
	"runtime"
	"slices"
	"strings"

	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// self is this program's own path. A variable, so tests run it from an npm folder.
var self = os.Executable

// passing says whether the program at path is one npm put there for now.
func passing(path string) bool {
	modules := func(folder string) bool { return strings.EqualFold(folder, "node_modules") }
	if !slices.ContainsFunc(strings.Split(filepath.ToSlash(path), "/"), modules) {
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
// install that path, this program, belongs to. npm lays a global install out in one way: on
// macOS and Linux bin/hitokoma is a link into lib/node_modules beside bin, and on Windows
// hitokoma.cmd, beside node_modules, starts the launcher in it. A link made by hand to one project's copy is neither.
func npmLauncher(found, path string) bool {
	real := func(path string) string {
		if to, err := filepath.EvalSymlinks(path); err == nil {
			return to
		}
		return path
	}
	bin := real(filepath.Dir(found))
	modules := real(filepath.Join(filepath.Dir(bin), "lib", "node_modules"))
	if runtime.GOOS == "windows" {
		modules = real(filepath.Join(bin, "node_modules"))
		if !strings.EqualFold(filepath.Base(found), "hitokoma.cmd") {
			return false
		}
		body, err := os.ReadFile(found) //nolint:gosec // the command on PATH, read to see what it starts
		starts := strings.ToLower(strings.ReplaceAll(string(body), "/", `\`))
		if err != nil || !strings.Contains(starts, `\node_modules\hitokoma\bin\hitokoma.js`) {
			return false
		}
	} else if real(found) != real(filepath.Join(modules, "hitokoma", "bin", "hitokoma.js")) {
		return false
	}
	// npm puts the program's own package inside hitokoma's, or beside it.
	in, err := filepath.Rel(modules, real(path))
	if err != nil {
		return false
	}
	first, _, _ := strings.Cut(filepath.ToSlash(in), "/")
	return strings.EqualFold(first, "hitokoma") || strings.EqualFold(first, "@hitokoma")
}
