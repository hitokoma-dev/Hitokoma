// Command gen writes internal/licenses/go.txt: the licence texts of the Go modules the
// hitokoma program links, and Go's own. Their licences ask that the notice travel with
// every copy, and a released binary is a copy. Run it with `make notices`.
package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Every system a release is built for: a module linked on any of them is listed.
var targets = [][2]string{
	{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

// The files of a module that carry its terms. A module's test data and its own
// dependencies' notices for tests are left out by name below.
var carries = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents|authors)([-._].*)?$`)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	type module struct{ path, version, dir string }
	found := map[string]module{}
	for _, t := range targets {
		cmd := exec.CommandContext(context.Background(), "go", "list", "-deps", "-f",
			`{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}`, "./cmd/hitokoma")
		cmd.Env = append(os.Environ(), "GOOS="+t[0], "GOARCH="+t[1], "CGO_ENABLED=0")
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("list what hitokoma links on %s/%s: %w", t[0], t[1], err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if f := strings.Fields(line); len(f) == 3 {
				found[f[0]] = module{f[0], f[1], f[2]}
			}
		}
	}
	var paths []string
	for p := range found {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var b bytes.Buffer
	b.WriteString("The hitokoma program is built with Go and links these Go modules. Each is used under its\n" +
		"own licence, given here in full.\n")
	section := func(title, text string) {
		rule := strings.Repeat("=", 78)
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n\n%s\n", rule, title, rule, strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")))
	}
	goroot, err := exec.CommandContext(context.Background(), "go", "env", "GOROOT").Output()
	if err != nil {
		return fmt.Errorf("find Go's own licence: %w", err)
	}
	goLicence, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(goroot)), "LICENSE")) //nolint:gosec // Go's own folder
	if err != nil {
		return fmt.Errorf("read Go's own licence: %w", err)
	}
	section("Go (the language's runtime and standard library)", string(goLicence))
	for _, p := range paths {
		m := found[p]
		entries, err := os.ReadDir(m.dir)
		if err != nil {
			return err
		}
		var files []string
		for _, e := range entries {
			if !e.IsDir() && carries.MatchString(e.Name()) {
				files = append(files, e.Name())
			}
		}
		if len(files) == 0 {
			return fmt.Errorf("%s has no licence file: its licence can't be passed on", p)
		}
		sort.Strings(files)
		for _, f := range files {
			text, err := os.ReadFile(filepath.Join(m.dir, f)) //nolint:gosec // a module's own folder, from go list
			if err != nil {
				return err
			}
			section(fmt.Sprintf("%s %s: %s", m.path, m.version, f), string(text))
		}
	}
	// A source file like any other in the repository, for everyone to read.
	return os.WriteFile(filepath.Join("internal", "licenses", "go.txt"), b.Bytes(), 0o644) //nolint:gosec
}
