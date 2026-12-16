package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// freeAddr is an address on this machine that nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// background lets hubs run in the background as this test's own program, and gives a data
// folder whose hub is stopped when the test ends.
func background(t *testing.T) (dir string) {
	t.Helper()
	t.Setenv("HITOKOMA_TEST_AS_PROGRAM", "1")
	dir = filepath.Join(t.TempDir(), "data")
	t.Cleanup(func() {
		if answers(dir) {
			if err := stopHub(dir); err != nil {
				t.Errorf("stop the hub: %v", err)
			}
		}
	})
	return dir
}

// browser records what would have opened.
func browser(t *testing.T) *[]string {
	t.Helper()
	var opened []string
	was := openBrowser
	openBrowser = func(address string) error {
		opened = append(opened, address)
		return nil
	}
	t.Cleanup(func() { openBrowser = was })
	return &opened
}

// standIns puts programs of the clients' names on PATH, alone there. Each writes down how
// it was called, and runs the given lines of shell after that. The test gets a home folder
// of its own, for the skill.
func standIns(t *testing.T, programs map[string]string) (calls func() string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	ownHome(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	for name, then := range programs {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> '" + log + "'\n" + then + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil { //nolint:gosec // a program, so it must run
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	was := applications
	applications = t.TempDir()
	t.Cleanup(func() { applications = was })
	return func() string {
		b, _ := os.ReadFile(log) //nolint:gosec // the test's own file
		return string(b)
	}
}

// From nothing: the hub runs on after setup, the assistants are told where it is, and the
// owner gets one link to sign in with.
func TestSetupFromNothing(t *testing.T) {
	dir := background(t)
	opened := browser(t)
	calls := standIns(t, map[string]string{"claude": "", "codex": "", "code": ""})
	addr := freeAddr(t)
	if err := ensureHub(dir, addr, ""); err != nil {
		t.Fatal(err)
	}
	if !answers(dir) {
		t.Fatal("the hub should go on running")
	}
	self, _ := os.Executable()
	var out bytes.Buffer
	s := setupRun{dir: dir, out: &out, terminal: true, owner: strings.NewReader("\n\n")}
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	hub := self + " mcp -data-dir " + dir
	for _, want := range []string{
		"claude mcp add -s user hitokoma -- " + hub + "\n",
		"codex mcp add hitokoma -- " + hub + "\n",
		`code --add-mcp {"name":"hitokoma","command":"` + self + `","args":["mcp","-data-dir","` + dir + `"]}` + "\n",
	} {
		if !strings.Contains(calls(), want) {
			t.Errorf("expected the call %q in:\n%s", want, calls())
		}
	}
	for _, want := range []string{"running at http://" + addr, "Found Claude Code, Codex and VS Code. Connect them? [Y/n]",
		"Add the Hitokoma skill for Claude Code, Codex and VS Code? [Y/n]", "Skill        added in ~/.agents/skills", "Make me a Hitokoma page"} {
		if !strings.Contains(said, want) {
			t.Errorf("setup should say %q:\n%s", want, said)
		}
	}
	if strings.Count(said, " connected\n") != 3 {
		t.Errorf("three connected:\n%s", said)
	}
	if len(*opened) != 1 || !strings.Contains((*opened)[0], "/signin#t=") || strings.Contains(said, "signin#t=") || !strings.Contains(said, "hitokoma login") {
		t.Errorf("the sign-in link opens, and isn't printed as well: %v\n%s", *opened, said)
	}

	// Again, signed in by now: the same hub, and no second link.
	st, err := store.OpenForCommand(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	_, token, _ := strings.Cut((*opened)[0], "#t=")
	if _, err := st.SignIn(t.Context(), token, 1<<40); err != nil {
		t.Fatal(err)
	}
	pid, _ := local.ReadPID(dir)
	if err := ensureHub(dir, "", ""); err != nil {
		t.Fatal(err)
	}
	if now, _ := local.ReadPID(dir); now != pid || pid == 0 {
		t.Errorf("a hub of this version isn't restarted: %d, then %d", pid, now)
	}
	out.Reset()
	s.owner = strings.NewReader("y\n")
	if err := s.run(); err != nil || len(*opened) != 1 || strings.Contains(out.String(), "signin#t=") {
		t.Errorf("a second run: %v, opened %v\n%s", err, *opened, out.String())
	}

	// A second hub on the folder, at whatever address, is refused.
	if code, _, errOut := runCmd("-addr", freeAddr(t), "-data-dir", dir); code != 1 || !strings.Contains(errOut, "already running") {
		t.Errorf("a second hub: %d %q", code, errOut)
	}

	// And stopped.
	if code, said, errOut := runCmd("stop", "-data-dir", dir); code != 0 || !strings.Contains(said, "Stopped") || !strings.Contains(said, "-addr "+addr) || answers(dir) {
		t.Errorf("stop: %d %q %q", code, said, errOut)
	}
	if code, said, _ := runCmd("stop", "-data-dir", dir); code != 0 || !strings.Contains(said, "isn't running") {
		t.Errorf("stop with no hub: %d %q", code, said)
	}
}

// Nothing is connected that the owner didn't agree to: not on a no, not when the answer
// never comes, and not where nobody can answer. Each time the commands are there to use.
func TestSetupAsksFirst(t *testing.T) {
	dir, st := startedHub(t, "http://127.0.0.1:8080")
	_ = st
	opened := browser(t)
	calls := standIns(t, map[string]string{"claude": ""})
	for name, s := range map[string]setupRun{
		"no":           {terminal: true, owner: strings.NewReader("n\n")},
		"end of input": {terminal: true, owner: strings.NewReader("")},
		"no terminal":  {},
	} {
		var out bytes.Buffer
		s.dir, s.out = dir, &out
		if err := s.run(); err != nil {
			t.Fatal(err)
		}
		said := out.String()
		if calls() != "" || !strings.Contains(said, "Nothing was connected") || !strings.Contains(said, "claude mcp add -s user hitokoma -- ") {
			t.Errorf("%s: called %q, said:\n%s", name, calls(), said)
		}
		if strings.Contains(said, "Make me a Hitokoma page") {
			t.Errorf("%s: no assistant to ask yet:\n%s", name, said)
		}
	}
	// With no terminal an agent may be reading: it's told the command, never the link.
	*opened = nil
	var out bytes.Buffer
	if err := (setupRun{dir: dir, out: &out, yes: true}).run(); err != nil {
		t.Fatal(err)
	}
	if said := out.String(); strings.Contains(said, "signin#t=") || len(*opened) != 0 || !strings.Contains(said, "hitokoma login") {
		t.Errorf("without a terminal: opened %v, said:\n%s", *opened, said)
	}
	if !strings.Contains(calls(), "claude mcp add") {
		t.Errorf("-yes connects without asking: %q", calls())
	}
	// The preview runs page code on this machine: setup says how to turn it on, and never
	// does, -yes or not.
	if said := out.String(); !strings.Contains(said, "preview on -data-dir") || local.PreviewOn(dir) {
		t.Errorf("the preview: on %v, said:\n%s", local.PreviewOn(dir), said)
	}
}

// Claude Code won't add over an entry it has: the old one goes first. One that fails says
// why, with the command to run by hand, and the others are still connected.
func TestSetupWhenAClientRefuses(t *testing.T) {
	dir, _ := startedHub(t, "http://127.0.0.1:8080")
	browser(t)
	once := filepath.Join(t.TempDir(), "removed")
	calls := standIns(t, map[string]string{
		"claude": `case "$2" in remove) : > '` + once + `';; add) [ -e '` + once + `' ] || { echo "already exists"; exit 1; };; esac`,
		"codex":  `echo "config.toml is broken" >&2; exit 1`,
		"agy":    "",
	})
	var out bytes.Buffer
	if err := (setupRun{dir: dir, out: &out, yes: true}).run(); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	if got := strings.Count(calls(), "claude mcp add"); got != 2 || !strings.Contains(calls(), "claude mcp remove -s user hitokoma") {
		t.Errorf("Claude Code's old entry should be replaced:\n%s", calls())
	}
	for _, want := range []string{"Claude Code  connected", "Codex        not connected: config.toml is broken", "To do it yourself: codex mcp add hitokoma -- ", "Antigravity  connected"} {
		if !strings.Contains(said, want) {
			t.Errorf("setup should say %q:\n%s", want, said)
		}
	}
}

// Cursor takes the hub from a link, which it asks the owner about.
func TestTheLinkForCursor(t *testing.T) {
	opened := browser(t)
	hub := []string{"/home/me & co/hitokoma", "mcp"}
	for _, c := range clients() {
		if c.name != "Cursor" {
			continue
		}
		if err := c.connect("cursor", hub); err != nil {
			t.Fatal(err)
		}
	}
	if len(*opened) != 1 {
		t.Fatalf("opened %v", *opened)
	}
	u, err := url.Parse((*opened)[0])
	if err != nil || u.Scheme != "cursor" || u.Host != "anysphere.cursor-deeplink" || u.Path != "/mcp/install" || u.Query().Get("name") != "hitokoma" {
		t.Fatalf("the link: %v, %v", u, err)
	}
	raw, err := base64.StdEncoding.DecodeString(u.Query().Get("config"))
	var got struct {
		Name    string
		Command string
		Args    []string
	}
	if err != nil || json.Unmarshal(raw, &got) != nil || got.Command != hub[0] || len(got.Args) != 1 || got.Args[0] != "mcp" || got.Name != "" {
		t.Errorf("the link's config: %s, %v", raw, err)
	}
}

// An assistant opened while the hub is down starts it, and it stays up when the assistant
// goes. Several at once start one hub.
func TestAnAssistantStartsTheHub(t *testing.T) {
	dir := background(t)
	if err := startHub(dir, freeAddr(t), ""); err != nil {
		t.Fatal(err)
	}
	if err := stopHub(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := local.ReadPID(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a stopped hub leaves no process number: %v", err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			in, w := io.Pipe()
			_ = w.Close() // an assistant that leaves as soon as it's connected
			var stderr bytes.Buffer
			if code := mcpCommand([]string{"-data-dir", dir}, in, nopWriteCloser{io.Discard}, &stderr); code != 0 {
				t.Errorf("hitokoma mcp with the hub down: %d %q", code, stderr.String())
			}
		})
	}
	wg.Wait()
	if !answers(dir) {
		t.Fatal("the hub should run on after its assistants have gone")
	}
	cs := assistant(t, dir)
	if tools, err := cs.ListTools(t.Context(), nil); err != nil || len(tools.Tools) == 0 {
		t.Errorf("an assistant on the hub it started: %v", err)
	}
}

// A hub others reach is never started for its owner: without its address its links would
// be wrong. They're told the whole command.
func TestAPublicHubIsItsOwnersToStart(t *testing.T) {
	t.Setenv("HITOKOMA_TEST_AS_PROGRAM", "1")
	dir, _ := startedHub(t, "https://pages.example.com")
	addr := freeAddr(t)
	_ = local.WriteURL(dir, "http://"+addr)
	_ = local.WriteKey(dir, "hk_any")
	in, w := io.Pipe()
	_ = w.Close()
	var stderr bytes.Buffer
	code := mcpCommand([]string{"-data-dir", dir}, in, nopWriteCloser{io.Discard}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "-public-url https://pages.example.com") || listening(addr) {
		t.Errorf("hitokoma mcp: %d %q", code, stderr.String())
	}
	if err := ensureHub(dir, "", ""); err == nil || !strings.Contains(err.Error(), "hitokoma setup -data-dir") || !strings.Contains(err.Error(), "-public-url https://pages.example.com") || listening(addr) {
		t.Errorf("hitokoma setup: %v", err)
	}
}

// A port that's taken is named, with the way round it.
func TestSetupOnATakenPort(t *testing.T) {
	dir := background(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	addr := ln.Addr().String()
	if err := ensureHub(dir, addr, ""); err == nil || !strings.Contains(err.Error(), "another program is using "+addr) || !strings.Contains(err.Error(), "-addr") {
		t.Errorf("a taken port: %v", err)
	}
}

// Setup never puts a hub on the network, whatever the environment says.
func TestSetupStaysOnThisMachine(t *testing.T) {
	dir := background(t)
	for _, addr := range []string{":8080", "0.0.0.0:8080", "192.168.1.5:8080", "nonsense"} {
		if err := ensureHub(dir, addr, ""); err == nil || !strings.Contains(err.Error(), "this machine alone") {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

// After a crash another program can have the hub's old port, and say yes to everything: a
// development server does. It isn't the hub, it's never shown the key, and the process
// number left behind isn't trusted.
func TestAnotherProgramOnTheHubsPort(t *testing.T) {
	var shown []string
	dev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "" {
			shown = append(shown, a)
		}
		_, _ = w.Write([]byte("<!doctype html><title>app</title>"))
	}))
	t.Cleanup(dev.Close)
	dir := t.TempDir()
	_ = local.WriteURL(dir, dev.URL)
	_ = local.WriteKey(dir, "hk_secret")
	_ = local.WritePID(dir, os.Getpid()) // recycled: this very test
	if code, said, _ := runCmd("stop", "-data-dir", dir); code != 0 || !strings.Contains(said, "isn't running") {
		t.Errorf("stop: %d %q", code, said)
	}
	if err := ensureHub(dir, "", ""); err == nil || !strings.Contains(err.Error(), "another program is using") {
		t.Errorf("setup: %v", err)
	}
	if len(shown) != 0 {
		t.Errorf("the key went to another program: %v", shown)
	}
}

// On a Mac, VS Code's command is inside the app until its owner puts it on PATH: the
// command to run by hand names it there.
func TestAnAppThatIsNotOnPath(t *testing.T) {
	standIns(t, nil)
	app := filepath.Join(applications, "Visual Studio Code.app/Contents/Resources/app/bin/code")
	if err := os.MkdirAll(filepath.Dir(app), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(app, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range clients() {
		if c.name == "VS Code" && (c.find() != app || !strings.HasPrefix(c.byHand([]string{"hitokoma", "mcp"}), `"`+app+`" --add-mcp '{`)) {
			t.Errorf("found %q, by hand: %s", c.find(), c.byHand([]string{"hitokoma", "mcp"}))
		}
	}
}

// Asked for a public address, setup runs the hub there, in the background and still on
// this machine alone. Its owner can move it, and nobody else starts it without one.
func TestSetupWithAPublicAddress(t *testing.T) {
	dir := background(t)
	addr := freeAddr(t)
	public := func() string {
		last, _ := store.LastPublicURL(t.Context(), dir)
		return last
	}
	if err := ensureHub(dir, addr, "http://pages.example.com"); err == nil || answers(dir) {
		t.Errorf("plain http elsewhere is refused before anything starts: %v", err)
	}
	if err := ensureHub(dir, addr, "https://pages.example.com:443/"); err != nil || !answers(dir) || public() != "https://pages.example.com" {
		t.Fatalf("started at %q: %v", public(), err)
	}
	pid, _ := local.ReadPID(dir)
	if err := ensureHub(dir, "", ""); err != nil {
		t.Errorf("setup again, without the address, leaves it running: %v", err)
	}
	if err := ensureHub(dir, "", "https://pages.example.com"); err != nil {
		t.Error(err)
	}
	if now, _ := local.ReadPID(dir); now != pid {
		t.Errorf("the same address doesn't restart it: %d, then %d", pid, now)
	}
	if err := ensureHub(dir, "", "https://other.example.com"); err != nil || !answers(dir) || public() != "https://other.example.com" {
		t.Errorf("moved to %q: %v", public(), err)
	}
	if hub, _ := local.Read(dir); hostPort(hub.URL) != addr {
		t.Errorf("it listens where it did, at %s: %s", addr, hub.URL)
	}
	if code, said, _ := runCmd("stop", "-data-dir", dir); code != 0 || !strings.Contains(said, "hitokoma setup -data-dir") || !strings.Contains(said, "-public-url https://other.example.com") {
		t.Errorf("stop names the way back: %d %q", code, said)
	}
}

// Setup never prints a sign-in link: an agent may be running it, even at a terminal.
func TestSetupNeverPrintsTheLink(t *testing.T) {
	dir := background(t)
	standIns(t, nil)
	if err := ensureHub(dir, freeAddr(t), ""); err != nil {
		t.Fatal(err)
	}
	was := openBrowser
	t.Cleanup(func() { openBrowser = was })
	openBrowser = func(string) error { return errors.New("no browser here") }
	for _, s := range []setupRun{
		{dir: dir, terminal: true, owner: strings.NewReader("\n")},
		{dir: dir, terminal: true, noOpen: true},
		{dir: dir},
	} {
		var out bytes.Buffer
		s.out = &out
		if err := s.run(); err != nil || strings.Contains(out.String(), "#t=") || !strings.Contains(out.String(), "login") {
			t.Errorf("%+v: %v\n%s", s, err, out.String())
		}
	}
}
