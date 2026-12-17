package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// The commands this program prints name it as an install does: "hitokoma", on PATH.
// TestOwnName checks how it's named otherwise.
func TestMain(m *testing.M) {
	// A hub started in the background is this program run again: here, the test's own.
	if os.Getenv("HITOKOMA_TEST_AS_PROGRAM") != "" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	program = func() string { return "hitokoma" }
	// Setup writes the skill into the assistants' folders under the home folder: in a
	// test, never the real ones.
	home, err := os.MkdirTemp("", "hitokoma-home")
	if err != nil {
		panic(err)
	}
	for name, value := range map[string]string{"HOME": home, "USERPROFILE": home, "CLAUDE_CONFIG_DIR": "", "CODEX_HOME": "", "GROK_HOME": ""} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// A command names this program as PATH finds it, so a line copied from it runs this
// program: "hitokoma" when PATH leads here, and its own path when it doesn't, as for a
// hub started from a checkout's bin/hitokoma.
func TestOwnName(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", t.TempDir())
	if got := ownName(); got != self && got != `"`+self+`"` {
		t.Errorf("with no hitokoma on PATH, a command names this program's path %q, not %q", self, got)
	}
	if runtime.GOOS == "windows" {
		return // a link named hitokoma isn't a program Windows runs
	}
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "hitokoma"), []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // a program, so it must run
		t.Fatal(err)
	}
	t.Setenv("PATH", elsewhere)
	if got := ownName(); got == "hitokoma" {
		t.Error("another program named hitokoma on PATH isn't this one: a command should name this one's path")
	}
	here := t.TempDir()
	if err := os.Symlink(self, filepath.Join(here, "hitokoma")); err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", here)
	if got := ownName(); got != "hitokoma" {
		t.Errorf("with PATH leading to this program, a command says hitokoma, not %q", got)
	}
}

// The address goes to the system's own opener, by its whole path where it has one.
func TestTheOpenerIsTheSystemsOwn(t *testing.T) {
	const address = "http://127.0.0.1:8080/"
	program, args := opener(address)
	if args[len(args)-1] != address {
		t.Errorf("%s gets %q", program, args)
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return
	}
	if _, err := os.Stat(program); err != nil || !filepath.IsAbs(program) {
		t.Errorf("the opener is %s: %v", program, err)
	}
}

// startedHub is a data directory a hub has started on, at the given public address.
func startedHub(t *testing.T, public string) (dir string, st *store.Store) {
	t.Helper()
	dir = t.TempDir()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetSetting(t.Context(), store.SettingPublicURL, public); err != nil {
		t.Fatal(err)
	}
	return dir, st
}

func runCmd(args ...string) (code int, out, errOut string) {
	var stdout, stderr bytes.Buffer
	code = run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// The token comes after the #, which a browser never sends: no proxy or log sees it.
var linkRe = regexp.MustCompile(`(?m)^https://pages\.example\.com/signin#t=([A-Za-z0-9_-]{43})$`)

// login prints a link at the address the hub started with, wherever it's run from, and
// the link works once.
func TestLogin(t *testing.T) {
	dir, st := startedHub(t, "https://pages.example.com")
	code, out, errOut := runCmd("login", "-data-dir", dir)
	m := linkRe.FindStringSubmatch(out)
	if code != 0 || m == nil {
		t.Fatalf("login: code %d\n%s\n%s", code, out, errOut)
	}
	if _, err := st.SignIn(t.Context(), m[1], time.Hour); err != nil {
		t.Errorf("signing in with the printed link: %v", err)
	}
}

func TestKey(t *testing.T) {
	dir, st := startedHub(t, "https://pages.example.com")
	old, _ := st.EnsureKey(t.Context())
	code, out, _ := runCmd("key", "-data-dir", dir)
	// The key stands alone on its line, flush left, so copying it takes nothing else.
	m := regexp.MustCompile(`(?m)^(hk_[A-Za-z0-9_-]{43})$`).FindStringSubmatch(out)
	if code != 0 || m == nil {
		t.Fatalf("key: code %d\n%s", code, out)
	}
	if ok, _ := st.KeyValid(t.Context(), m[1]); !ok {
		t.Error("the printed key should be the hub's key")
	}
	if ok, _ := st.KeyValid(t.Context(), old); ok {
		t.Error("the old key should stop working")
	}
	// The key is kept where programs on this machine find it, so connecting an assistant
	// takes no key: the line names this hub's data folder, which isn't the usual one.
	if kept, err := os.ReadFile(filepath.Join(dir, local.KeyFile)); err != nil || strings.TrimSpace(string(kept)) != m[1] { //nolint:gosec // the test's own folder
		t.Errorf("the key file should hold the new key: %q, %v", kept, err)
	}
	want := `claude mcp add -s user hitokoma -- hitokoma mcp -data-dir "` + dir + `"`
	if !strings.Contains(out, want) || strings.Contains(out, "Bearer") {
		t.Errorf("the output should carry the line that connects an assistant, with no key in it:\n%s", out)
	}
}

func TestLogout(t *testing.T) {
	dir, st := startedHub(t, "http://127.0.0.1:8080")
	link, _ := st.NewSignInLink(t.Context(), time.Minute)
	session, _ := st.SignIn(t.Context(), link, time.Hour)
	code, out, _ := runCmd("logout", "-data-dir", dir)
	if code != 0 || !strings.Contains(out, "1 sign-in ended") {
		t.Errorf("logout: code %d, %s", code, out)
	}
	if live, _ := st.SessionLive(t.Context(), session); live {
		t.Error("logout should end every session")
	}
	if code, out, _ := runCmd("logout", "-data-dir", dir); code != 0 || !strings.Contains(out, "Nobody was signed in") {
		t.Errorf("logout with nobody signed in: code %d, %s", code, out)
	}
}

// A command run where no hub has started says so and makes nothing.
func TestCommandsNeedAHub(t *testing.T) {
	empty := t.TempDir()
	for _, cmd := range []string{"login", "key", "logout"} {
		code, out, errOut := runCmd(cmd, "-data-dir", empty)
		if code != 1 || out != "" || !strings.Contains(errOut, "There's no hub data in "+empty) || !strings.Contains(errOut, "-data-dir") {
			t.Errorf("%s with no hub: code %d, out %q, err %q", cmd, code, out, errOut)
		}
	}
	if _, err := store.OpenForCommand(t.Context(), empty); err == nil {
		t.Error("a command made a database")
	}
}

func TestUsage(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		code, out, _ := runCmd(arg)
		for _, want := range []string{"setup", "stop", "login", "key", "logout", "health", "version", "-public-url", "-data-dir"} {
			if !strings.Contains(out, want) {
				t.Errorf("hitokoma %s should mention %s", arg, want)
			}
		}
		if code != 0 {
			t.Errorf("hitokoma %s: code %d, want 0", arg, code)
		}
	}
	// Asking a command for its usage isn't an error.
	for _, cmd := range []string{"setup", "stop", "mcp", "login", "key", "logout", "health", "serve"} {
		if code, _, _ := runCmd(cmd, "-h"); code != 0 {
			t.Errorf("hitokoma %s -h: code %d, want 0", cmd, code)
		}
	}
	if code, _, errOut := runCmd("nonsense"); code != 2 || !strings.Contains(errOut, `unknown command "nonsense"`) {
		t.Errorf("an unknown command: code %d, %s", code, errOut)
	}
	if code, _, errOut := runCmd("login", "extra"); code != 2 || !strings.Contains(errOut, "unexpected arguments") {
		t.Errorf("a stray word: code %d, %s", code, errOut)
	}
	if code, out, _ := runCmd("version"); code != 0 || !strings.HasPrefix(out, "hitokoma ") {
		t.Errorf("version: code %d, %q", code, out)
	}
}

// With no terminal, as in a container, a new hub puts no secret in its output or its log:
// it says which commands print them.
func TestANewHubShowsNoSecretsWithoutATerminal(t *testing.T) {
	dir, st := startedHub(t, "http://127.0.0.1:8080")
	var out, logs bytes.Buffer
	cfg := config.Config{PublicURL: "http://127.0.0.1:8080", DataDir: dir}
	isNew, err := makeKey(t.Context(), st, dir)
	if err != nil || !isNew {
		t.Fatalf("a new hub's key: %v, %v", isNew, err)
	}
	if err := welcome(t.Context(), st, cfg, slog.New(slog.NewJSONHandler(&logs, nil)), &out, false, isNew); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("nothing is printed without a terminal: %q", out.String())
	}
	got := logs.String()
	if regexp.MustCompile(`hk_[A-Za-z0-9_-]{20,}|signin#t=`).MatchString(got) {
		t.Errorf("the log carries a secret: %s", got)
	}
	for _, want := range []string{"hitokoma mcp", "hitokoma login"} {
		if !strings.Contains(got, want) {
			t.Errorf("the log should name %q: %s", want, got)
		}
	}
	// The key was still made, and kept in the data folder for `hitokoma mcp` to find.
	if again, _ := st.EnsureKey(t.Context()); again != "" {
		t.Error("a new hub should have made its key")
	}
	key, err := os.ReadFile(filepath.Join(dir, local.KeyFile)) //nolint:gosec // the test's own folder
	if ok, _ := st.KeyValid(t.Context(), strings.TrimSpace(string(key))); err != nil || !ok {
		t.Errorf("the key file should hold the hub's key: %v", err)
	}
}

func TestHealthCommand(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	t.Cleanup(srv.Close)
	if code := health([]string{"-addr", strings.TrimPrefix(srv.URL, "http://")}); code != 0 {
		t.Errorf("a healthy hub: code %d", code)
	}
	// An address nothing listens on.
	closed := httptest.NewServer(nil)
	addr := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()
	if code := health([]string{"-addr", addr}); code != 1 {
		t.Errorf("no hub: code %d, want 1", code)
	}
}

// A new hub started at a terminal says how to get in and how to connect an assistant,
// with no key to paste: the key is never printed. Its sign-in link opens in the browser
// when the hub is on this machine and nobody said not to.
func TestANewHubAtATerminal(t *testing.T) {
	var opened []string
	was := openBrowser
	openBrowser = func(address string) error {
		opened = append(opened, address)
		return nil
	}
	t.Cleanup(func() { openBrowser = was })
	quiet := slog.New(slog.DiscardHandler)
	link := regexp.MustCompile(`(?m)^(http\S+/signin#t=\S+)$`)

	dir, st := startedHub(t, "http://127.0.0.1:8080")
	var out bytes.Buffer
	cfg := config.Config{PublicURL: "http://127.0.0.1:8080", DataDir: dir}
	isNew, err := makeKey(t.Context(), st, dir)
	if err != nil || !isNew {
		t.Fatalf("a new hub's key: %v, %v", isNew, err)
	}
	if err := welcome(t.Context(), st, cfg, quiet, &out, true, isNew); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	m := link.FindStringSubmatch(said)
	if m == nil {
		t.Fatalf("the first run should print a sign-in link on a line of its own:\n%s", said)
	}
	for _, want := range []string{`hitokoma setup -data-dir "` + dir + `"`, filepath.Join(dir, "key")} {
		if !strings.Contains(said, want) {
			t.Errorf("the first run should say %q:\n%s", want, said)
		}
	}
	if regexp.MustCompile(`hk_[A-Za-z0-9_-]{20,}`).MatchString(said) || strings.Contains(said, "Bearer") {
		t.Errorf("the key is never printed, and nobody is told to paste one:\n%s", said)
	}
	if len(opened) != 1 || opened[0] != m[1] {
		t.Errorf("the browser should open the sign-in link: %v", opened)
	}

	// A second start opens nothing and prints no link.
	out.Reset()
	if isNew, _ = makeKey(t.Context(), st, dir); isNew {
		t.Error("the hub is new only once")
	}
	if err := welcome(t.Context(), st, cfg, quiet, &out, true, isNew); err != nil {
		t.Fatal(err)
	}
	if len(opened) != 1 || link.MatchString(out.String()) || !strings.Contains(out.String(), "hitokoma login") {
		t.Errorf("a later start: opened %v, said:\n%s", opened, out.String())
	}

	// Told not to, or a hub that others reach: the link is printed and nothing opens.
	for name, cfg := range map[string]config.Config{
		"-no-open":                  {PublicURL: "http://127.0.0.1:8080", NoOpen: true},
		"a hub at a public address": {PublicURL: "https://pages.example.com"},
	} {
		dir, st := startedHub(t, cfg.PublicURL)
		cfg.DataDir = dir
		out.Reset()
		isNew, _ := makeKey(t.Context(), st, dir)
		if err := welcome(t.Context(), st, cfg, quiet, &out, true, isNew); err != nil {
			t.Fatal(err)
		}
		if len(opened) != 1 || !link.MatchString(out.String()) {
			t.Errorf("%s: opened %v, said:\n%s", name, opened, out.String())
		}
	}
}

func TestTheNullDeviceIsNoTerminal(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = null.Close() }()
	if isTerminal(null) {
		t.Error("output thrown away isn't a terminal someone reads")
	}
	if isTerminal(&bytes.Buffer{}) {
		t.Error("a buffer isn't a terminal")
	}
}
