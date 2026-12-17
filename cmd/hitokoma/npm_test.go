package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// runFrom has this program run from path, for the test.
func runFrom(t *testing.T, path string) {
	t.Helper()
	was := self
	self = func() (string, error) { return path, nil }
	t.Cleanup(func() { self = was })
}

// npmFolder is a node_modules folder with the hitokoma package in it, as npm lays one out,
// and the program's own package inside hitokoma's. It returns the launcher and the program.
func npmFolder(t *testing.T, modules string) (launcher, program string) {
	t.Helper()
	launcher = filepath.Join(modules, "hitokoma", "bin", "hitokoma.js")
	program = filepath.Join(modules, "hitokoma", "node_modules", "@hitokoma", "linux-x64", "bin", "hitokoma")
	for _, file := range []string{launcher, program} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // a program, so it must run
			t.Fatal(err)
		}
	}
	return launcher, program
}

// onPath puts npm's launcher on PATH in bin, as npm does: a link on macOS and Linux, a
// batch file on Windows.
func onPath(t *testing.T, bin, launcher string) {
	t.Helper()
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	var err error
	if runtime.GOOS == "windows" {
		err = os.WriteFile(filepath.Join(bin, "hitokoma.cmd"), []byte("@ECHO off\r\n\"%_prog%\" \"%~dp0\\node_modules\\hitokoma\\bin\\hitokoma.js\" %*\r\n"), 0o600)
	} else {
		err = os.Symlink(launcher, filepath.Join(bin, "hitokoma"))
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

// A command names an npm install by what stays: "hitokoma" for a global one, whose launcher
// is on PATH, and the package for one npx runs, since npm may clear its cache, or for one
// project's. A launcher on PATH that belongs to another install isn't this program's name.
func TestOwnNameFromNpm(t *testing.T) {
	prefix := t.TempDir()
	modules, bin := filepath.Join(prefix, "lib", "node_modules"), filepath.Join(prefix, "bin")
	if runtime.GOOS == "windows" {
		modules, bin = filepath.Join(prefix, "node_modules"), prefix
	}
	launcher, program := npmFolder(t, modules)
	onPath(t, bin, launcher)
	runFrom(t, program)
	if got := ownName(); got != "hitokoma" {
		t.Errorf("installed with npm install -g, it's named %q", got)
	}
	if runtime.GOOS == "windows" {
		runFrom(t, strings.Replace(program, "node_modules", "Node_Modules", 1))
		if got := ownName(); got != "hitokoma" {
			t.Errorf("the same folder in other letters: it's named %q", got)
		}
		if err := os.WriteFile(filepath.Join(bin, "hitokoma.cmd"), []byte("@echo off\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, want := ownName(), "npx -y hitokoma@"+version.Version; got != want {
			t.Errorf("another command of that name is on PATH: it's named %q, want %q", got, want)
		}
		onPath(t, bin, launcher)
	}

	_, another := npmFolder(t, filepath.Join(t.TempDir(), "node_modules"))
	runFrom(t, another)
	if got, want := ownName(), "npx -y hitokoma@"+version.Version; got != want {
		t.Errorf("PATH leads to another install: it's named %q, want %q", got, want)
	}

	cache := filepath.Join(t.TempDir(), "_npx", "1a2b3c", "node_modules")
	launcher, cached := npmFolder(t, cache)
	onPath(t, filepath.Join(cache, ".bin"), launcher)
	runFrom(t, cached)
	if got, want := ownName(), "npx -y hitokoma@"+version.Version; got != want {
		t.Errorf("run by npx, it's named %q, want %q", got, want)
	}

	project := filepath.Join(t.TempDir(), "node_modules")
	launcher, local := npmFolder(t, project)
	onPath(t, filepath.Join(project, ".bin"), launcher)
	runFrom(t, local)
	if got, want := ownName(), "npx -y hitokoma@"+version.Version; got != want {
		t.Errorf("a project's own copy is named %q, want %q", got, want)
	}

	if runtime.GOOS != "windows" {
		onPath(t, filepath.Join(t.TempDir(), "bin"), launcher)
		if got, want := ownName(), "npx -y hitokoma@"+version.Version; got != want {
			t.Errorf("a project's own copy, linked to from PATH, is named %q, want %q", got, want)
		}
	}

	installed := filepath.Join(t.TempDir(), "_npx", "hitokoma")
	runFrom(t, installed)
	if got := ownName(); got != quoted(installed) {
		t.Errorf("a program npm didn't install is named by its path, not %q", got)
	}
}

// The line an assistant runs, copied from the hub's home page, works with npx on Windows,
// where npx is a batch file.
func TestTheLineForAnAssistantFromNpx(t *testing.T) {
	was := program
	program = npxLine
	t.Cleanup(func() { program = was })
	want := "npx -y hitokoma@" + version.Version + " mcp"
	if runtime.GOOS == "windows" {
		want = "cmd /c " + want
	}
	if got := mcpLine(t.TempDir()); !strings.HasPrefix(got, want+" -data-dir ") {
		t.Errorf("the line %q, want %q", got, want)
	}
}

// A hub npx started says on its screens what works there: the commands that connect an
// assistant, since setup connects none from npm's cache, and how to sign in again. The
// sign-in screens are shown to anyone, so they name no folder.
func TestTheScreensOfAHubFromNpx(t *testing.T) {
	_, cached := npmFolder(t, filepath.Join(t.TempDir(), "_npx", "1a2b3c", "node_modules"))
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	if setupLine(dir) == "" || loginLine() != "hitokoma login" {
		t.Errorf("a hub installed as usual: setup %q, login %q", setupLine(dir), loginLine())
	}
	runFrom(t, cached)
	if got, want := loginLine(), "npx -y hitokoma@"+version.Version+" login"; setupLine(dir) != "" || got != want {
		t.Errorf("a hub from npx: setup %q, login %q, want %q", setupLine(dir), got, want)
	}
}

// So does what a new hub says in the terminal it was started in.
func TestTheWelcomeOfAHubFromNpx(t *testing.T) {
	_, cached := npmFolder(t, filepath.Join(t.TempDir(), "_npx", "1a2b3c", "node_modules"))
	t.Setenv("PATH", t.TempDir())
	runFrom(t, cached)
	dir, st := startedHub(t, "http://127.0.0.1:8080")
	cfg := config.Config{PublicURL: "http://127.0.0.1:8080", DataDir: dir, NoOpen: true}
	var out bytes.Buffer
	if err := welcome(t.Context(), st, cfg, slog.New(slog.DiscardHandler), &out, true, true); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"` + loginLine() + `" prints another`, "Connect Claude Code", connectLine(dir)} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the welcome lacks %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "setup") {
		t.Errorf("setup connects nothing from npm's cache: %s", out.String())
	}
}

// Setup run by npx starts the hub and signs the owner in, and connects no assistant: its
// settings would keep a path in npm's cache. It says what to do instead.
func TestSetupFromNpxConnectsNothing(t *testing.T) {
	dir := background(t)
	opened := browser(t)
	calls := standIns(t, map[string]string{"claude": "", "codex": ""})
	if err := ensureHub(dir, freeAddr(t), ""); err != nil {
		t.Fatal(err)
	}
	_, cached := npmFolder(t, filepath.Join(t.TempDir(), "_npx", "1a2b3c", "node_modules"))
	runFrom(t, cached)
	was := program
	program = ownName
	t.Cleanup(func() { program = was })
	var out bytes.Buffer
	s := setupRun{dir: dir, out: &out, terminal: true, yes: true, owner: strings.NewReader("")}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	if calls() != "" || strings.Contains(said, "_npx") || strings.Contains(said, "export PATH") {
		t.Errorf("the cache's path goes nowhere: called %q\n%s", calls(), said)
	}
	if !strings.Contains(said, "npm install -g hitokoma\n  hitokoma setup -data-dir ") || len(*opened) != 1 {
		t.Errorf("it says how to connect them, and opens the sign-in: %v\n%s", *opened, said)
	}
}
