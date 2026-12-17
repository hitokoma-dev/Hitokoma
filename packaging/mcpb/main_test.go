package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/guide"
	hubmcp "github.com/hitokoma-dev/hitokoma/internal/mcp"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

// manifest is what the tests read of manifest.json.
type manifest struct {
	Version string `json:"version"`
	Icon    string `json:"icon"`
	Server  struct {
		Type       string `json:"type"`
		EntryPoint string `json:"entry_point"`
		MCPConfig  struct {
			Command   string   `json:"command"`
			Args      []string `json:"args"`
			Overrides map[string]struct {
				Command string
				Args    []string
			} `json:"platform_overrides"`
		} `json:"mcp_config"`
	} `json:"server"`
	Tools []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"tools"`
	Compatibility struct {
		Platforms []string `json:"platforms"`
	} `json:"compatibility"`
}

func readManifest(t *testing.T, body []byte) manifest {
	t.Helper()
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The bundle lists the tools the hub offers, every one: Claude Desktop shows the list
// before installing.
func TestTheManifestListsTheHubsTools(t *testing.T) {
	body, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	m := readManifest(t, body)
	hub := testutil.New(t)
	ct, st := sdk.NewInMemoryTransports()
	if _, err := hubmcp.NewServer(hub.Pages, guide.Load(nil)).Connect(t.Context(), st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var offered, listed []string
	for _, tool := range res.Tools {
		offered = append(offered, tool.Name)
	}
	for _, tool := range m.Tools {
		listed = append(listed, tool.Name)
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
	}
	slices.Sort(offered)
	slices.Sort(listed)
	if !slices.Equal(offered, listed) {
		t.Errorf("the manifest lists %v, the hub offers %v", listed, offered)
	}
}

// The manifest starts the programs where Build puts them: through launch.sh with /bin/sh on
// macOS and Linux, the program itself on Windows; always with -first-run, and the version
// left for Build to fill in.
func TestTheManifestStartsTheBundlesPrograms(t *testing.T) {
	body, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	m := readManifest(t, body)
	c := m.Server.MCPConfig
	win := c.Overrides["win32"]
	if m.Version != "0.0.0" || m.Server.Type != "binary" || m.Server.EntryPoint != "server/launch.sh" ||
		c.Command != "/bin/sh" || !slices.Equal(c.Args, []string{"${__dirname}/server/launch.sh", "mcp", "-first-run"}) ||
		win.Command != "${__dirname}/"+Path(Target{OS: "windows", Arch: "amd64"}) || !slices.Equal(win.Args, []string{"mcp", "-first-run"}) ||
		len(c.Overrides) != 1 || m.Icon != "icon.png" {
		t.Errorf("the manifest: %+v", m)
	}
	if !slices.Equal(m.Compatibility.Platforms, []string{"darwin", "win32", "linux"}) {
		t.Errorf("platforms: %v", m.Compatibility.Platforms)
	}
	launch, err := os.ReadFile("launch.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(launch), `program="$here/$os/$arch/hitokoma"`) {
		t.Error("launch.sh doesn't run server/<os>/<arch>/hitokoma")
	}
	for _, target := range Targets {
		if target.OS != "windows" && !strings.Contains(string(launch), "arch="+target.Arch) {
			t.Errorf("launch.sh never picks %s", target.Arch)
		}
	}
}

// A bundle built for this machine, unpacked with every file readable and writable by its
// owner alone, as Claude Desktop on macOS unpacks one, starts the program it carries. Built
// twice, it's the same file.
func TestABundleStartsUnpackedWithoutExecuteBits(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the program")
	}
	host := Target{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if !slices.Contains(Targets, host) {
		t.Skipf("the bundle has no program for %s/%s", host.OS, host.Arch)
	}
	out := filepath.Join(t.TempDir(), "hitokoma-mcp.mcpb")
	build := func() string {
		sum, err := Build(Options{Version: "0.0.1-test", Commit: "test", Out: out, Root: "../..", Targets: []Target{host}})
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	if first, second := build(), build(); first != second {
		t.Errorf("two builds of one commit differ: %s, %s", first, second)
	}

	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	dir := t.TempDir()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		to := filepath.Join(dir, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			t.Fatal(err)
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"manifest.json", "icon.png", "LICENSE", "server/launch.sh", Path(host)}
	if !slices.Equal(names, want) {
		t.Errorf("the bundle holds %v, want %v", names, want)
	}
	body, err := os.ReadFile(filepath.Join(dir, "manifest.json")) //nolint:gosec // the test's own folder
	if err != nil || readManifest(t, body).Version != "0.0.1-test" {
		t.Errorf("the manifest's version: %s, %v", body, err)
	}

	var cmd *exec.Cmd
	if host.OS == "windows" {
		cmd = exec.CommandContext(t.Context(), filepath.Join(dir, filepath.FromSlash(Path(host))), "version") //nolint:gosec // the program just built
	} else {
		cmd = exec.CommandContext(t.Context(), "/bin/sh", filepath.Join(dir, "server", "launch.sh"), "version") //nolint:gosec // the launcher just unpacked
	}
	got, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(got), "0.0.1-test") {
		t.Errorf("the bundle's program: %s, %v", got, err)
	}
}

// server.json, the MCP Registry's entry, describes the bundle as the manifest and the hub
// do, starts the npm package as the manifest starts the bundle, and holds placeholders that
// the release workflow fills in.
func TestTheRegistryEntry(t *testing.T) {
	body, err := os.ReadFile("../../server.json")
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		Name, Title, Description, Version string
		Icons                             []struct{ Src string }
		Packages                          []struct {
			RegistryType, Identifier, Version, FileSha256 string
			Transport                                     struct{ Type string }
			PackageArguments                              []struct{ Type, Value string }
		}
	}
	if err := json.Unmarshal(body, &entry); err != nil {
		t.Fatal(err)
	}
	manifestBody, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Description string }
	if err := json.Unmarshal(manifestBody, &m); err != nil {
		t.Fatal(err)
	}
	id := hubmcp.Identity()
	if entry.Name != "io.github.hitokoma-dev/hitokoma" || entry.Title != id.Title ||
		entry.Description != id.Description || m.Description != id.Description || len(entry.Description) > 100 {
		t.Errorf("the entry says %q %q %q; the manifest %q; the hub %q %q",
			entry.Name, entry.Title, entry.Description, m.Description, id.Title, id.Description)
	}
	if entry.Version != "0.0.0" || len(entry.Icons) != 1 || !strings.Contains(entry.Icons[0].Src, "/v0.0.0/packaging/mcpb/icon.png") ||
		len(entry.Packages) != 2 || entry.Packages[0].RegistryType != "mcpb" || entry.Packages[0].Transport.Type != "stdio" ||
		!strings.HasSuffix(entry.Packages[0].Identifier, "/releases/download/v0.0.0/hitokoma-mcp.mcpb") ||
		entry.Packages[0].FileSha256 != strings.Repeat("0", 64) {
		t.Errorf("the placeholders the release fills in: %+v", entry)
	}
	npm := entry.Packages[len(entry.Packages)-1]
	var args []string
	for _, a := range npm.PackageArguments {
		args = append(args, a.Value)
	}
	if npm.RegistryType != "npm" || npm.Version != "0.0.0" || npm.Transport.Type != "stdio" || !slices.Equal(args, []string{"mcp", "-first-run"}) {
		t.Errorf("the npm package: %+v", npm)
	}
}
