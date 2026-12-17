package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/packaging/internal/program"
)

// made builds the packages with the program for systems, and returns their folder.
func made(t *testing.T, systems []System) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "npm")
	err := Build(Options{Source: program.Source{Root: "../..", Version: "0.0.1-test", Commit: "test"}, Out: out, Systems: systems})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func read(t *testing.T, folder string) (p packageJSON, all map[string]any) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(folder, "package.json")) //nolint:gosec // the test's own folder
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &all); err != nil {
		t.Fatal(err)
	}
	return p, all
}

// The package people install asks for every system's package at this very version, runs no
// script when it's installed, and is the one the MCP Registry's entry names.
func TestThePackagePeopleInstall(t *testing.T) {
	p, all := read(t, filepath.Join(made(t, nil), "hitokoma"))
	if p.Name != "hitokoma" || p.Version != "0.0.1-test" || p.Bin["hitokoma"] != "bin/hitokoma.js" {
		t.Errorf("the package: %+v", p)
	}
	if len(p.Optional) != len(Systems) {
		t.Errorf("it asks for %v", p.Optional)
	}
	for _, s := range Systems {
		if p.Optional[s.Package()] != "0.0.1-test" {
			t.Errorf("%s is asked for at %q", s.Package(), p.Optional[s.Package()])
		}
	}
	for _, never := range []string{"scripts", "dependencies", "bundleDependencies", "os", "cpu"} {
		if _, there := all[never]; there {
			t.Errorf("package.json has %s", never)
		}
	}

	body, err := os.ReadFile("../../server.json")
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Name       string
		Repository struct{ URL string }
		Packages   []struct{ RegistryType, Identifier string }
	}
	if err := json.Unmarshal(body, &entry); err != nil {
		t.Fatal(err)
	}
	if p.MCPName != entry.Name || p.Repo["url"] != "git+"+entry.Repository.URL+".git" {
		t.Errorf("the registry's entry is %s at %s, the package says %s at %s", entry.Name, entry.Repository.URL, p.MCPName, p.Repo["url"])
	}
	if !slices.ContainsFunc(entry.Packages, func(e struct{ RegistryType, Identifier string }) bool {
		return e.RegistryType == "npm" && e.Identifier == p.Name
	}) {
		t.Errorf("the registry's entry has no npm package %s: %+v", p.Name, entry.Packages)
	}
}

// Making the packages again replaces them and nothing else: a folder given by mistake, such
// as the checkout itself, loses nothing.
func TestOnlyThePackagesAreReplaced(t *testing.T) {
	out := t.TempDir()
	o := Options{Source: program.Source{Root: "../..", Version: "0.0.1-test"}, Out: out}
	own := filepath.Join(out, "own.txt")
	stale := filepath.Join(out, "hitokoma", "bin", "stale.js")
	if err := errors.Join(put(own, nil, 0o600), Build(o), put(stale, nil, 0o600), Build(Options{Source: o.Source, Out: out, Systems: nil})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); err != nil {
		t.Errorf("another file in the folder: %v", err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("a package from before is still there")
	}
	// This very repository, cloned as hitokoma.
	checkout, err := os.ReadFile("../../package.json")
	if err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(out, "hitokoma", "notes.txt")
	if err := errors.Join(put(mine, nil, 0o600), put(filepath.Join(out, "hitokoma", "package.json"), checkout, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := Build(o); err == nil || !strings.Contains(err.Error(), "give -out another folder") {
		t.Errorf("a folder of that name that isn't a package: %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("a folder that isn't a package: %v", err)
	}
}

// Every system GoReleaser builds a release for has a package.
func TestEverySystemHasAPackage(t *testing.T) {
	body, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	list := func(key string) []string {
		m := regexp.MustCompile(key + `: \[(.*)\]`).FindSubmatch(body)
		if m == nil {
			t.Fatalf(".goreleaser.yaml has no %s list", key)
		}
		return strings.Split(string(m[1]), ", ")
	}
	var want, got []string
	for _, goos := range list("goos") {
		for _, arch := range list("goarch") {
			want = append(want, goos+"/"+arch)
		}
	}
	for _, s := range Systems {
		got = append(got, s.OS+"/"+s.Arch)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("packages for %v, releases for %v", got, want)
	}
}

// madeHere builds the packages with the program for this machine alone, or skips the test.
func madeHere(t *testing.T) (out string, host System) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("needs node")
	}
	i := slices.IndexFunc(Systems, func(s System) bool { return s.OS == runtime.GOOS && s.Arch == runtime.GOARCH })
	if i < 0 {
		t.Skipf("no package for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	return made(t, []System{Systems[i]}), Systems[i]
}

// install puts the program's package where npm does, inside the one people install.
func install(t *testing.T, out string, host System) {
	t.Helper()
	modules := filepath.Join(out, "hitokoma", "node_modules", "@hitokoma")
	if err := os.MkdirAll(modules, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(out, host.Folder()), filepath.Join(modules, host.Folder())); err != nil {
		t.Fatal(err)
	}
}

// The launcher runs the program from the package for this machine, with its arguments and
// its exit code. Where npm left that package out, it says so and what to do.
func TestTheLauncherRunsTheProgram(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the program")
	}
	out, host := madeHere(t)
	p, _ := read(t, filepath.Join(out, host.Folder()))
	if p.Name != host.Package() || !slices.Equal(p.OS, []string{host.Platform}) || !slices.Equal(p.CPU, []string{host.CPU}) {
		t.Errorf("the program's package: %+v", p)
	}
	launch := func(args ...string) (string, int) {
		cmd := exec.CommandContext(t.Context(), "node", append([]string{filepath.Join(out, "hitokoma", "bin", "hitokoma.js")}, args...)...) //nolint:gosec // the launcher just made
		said, _ := cmd.CombinedOutput()
		return string(said), cmd.ProcessState.ExitCode()
	}
	if said, code := launch("version"); code != 1 || !strings.Contains(said, "npm didn't install "+host.Package()) || !strings.Contains(said, "Install hitokoma again") {
		t.Errorf("without the program's package: %d %s", code, said)
	}
	install(t, out, host)
	if said, code := launch("version"); code != 0 || !strings.Contains(said, "0.0.1-test") {
		t.Errorf("hitokoma version: %d %s", code, said)
	}
	if said, code := launch("stop", "unexpected"); code != 2 || !strings.Contains(said, "unexpected arguments") {
		t.Errorf("the program's exit code: %d %s", code, said)
	}
}
