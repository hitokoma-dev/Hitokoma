package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// lockedBuffer is a buffer that a command writes to while the test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// firstRun connects an assistant to `hitokoma mcp -first-run` for dir, as Claude Desktop
// starts the bundle, and returns it with what the command wrote to stderr.
func firstRun(t *testing.T, dir string) (*sdk.ClientSession, *lockedBuffer) {
	t.Helper()
	toCmd, fromAssistant := io.Pipe()
	toAssistant, fromCmd := io.Pipe()
	stderr := &lockedBuffer{}
	done := make(chan int, 1)
	go func() { done <- mcpCommand([]string{"-first-run", "-data-dir", dir}, toCmd, fromCmd, stderr) }()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "claude-desktop", Version: "0"}, nil).Connect(t.Context(),
		&sdk.IOTransport{Reader: toAssistant, Writer: fromAssistant, MaxLineLength: -1}, nil)
	if err != nil {
		t.Fatalf("connect over stdio: %v\n%s", err, stderr.String())
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = fromAssistant.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("hitokoma mcp didn't stop when its assistant left")
		}
	})
	return cs, stderr
}

// firstRunHere gives a data folder no hub has run in, its hub on a free port, and a
// browser that records what would have opened.
func firstRunHere(t *testing.T) (dir string, opened func() []string) {
	t.Helper()
	dir = background(t)
	was := firstRunAddr
	firstRunAddr = freeAddr(t)
	t.Cleanup(func() { firstRunAddr = was })
	var mu sync.Mutex
	var seen []string
	wasOpen := openBrowser
	openBrowser = func(address string) error {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, address)
		return nil
	}
	t.Cleanup(func() { openBrowser = wasOpen })
	return dir, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// The first start in a folder where no hub has run sets one up for this machine and opens
// its sign-in page once, never writing the link anywhere; the next start just connects.
func TestTheFirstRunSetsUpAHub(t *testing.T) {
	dir, opened := firstRunHere(t)
	t.Setenv("HITOKOMA_PUBLIC_URL", "https://elsewhere.example") // never for a first start
	cs, stderr := firstRun(t, dir)
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 9 {
		t.Fatalf("the hub's tools: %v, %v", tools, err)
	}
	hub, err := local.Read(dir)
	if err != nil || !strings.HasPrefix(hub.URL, "http://127.0.0.1:") {
		t.Errorf("a hub for this machine: %+v, %v", hub, err)
	}
	if public, err := store.LastPublicURL(t.Context(), dir); err != nil || public != hub.URL {
		t.Errorf("the address the hub keeps for its links: %q, %v", public, err)
	}
	if got := opened(); len(got) != 1 || !strings.HasPrefix(got[0], hub.URL+"/signin#t=") {
		t.Errorf("its sign-in page, opened once: %q", got)
	}
	log, _ := os.ReadFile(filepath.Join(dir, local.LogFile)) //nolint:gosec // the test's own folder
	if strings.Contains(stderr.String(), "#t=") || strings.Contains(string(log), "#t=") ||
		!strings.Contains(stderr.String(), "sign-in page opened in the browser") {
		t.Errorf("the link is in no log, and stderr says what happened:\n%s\n%s", stderr, log)
	}

	again, stderr := firstRun(t, dir)
	if _, err := again.ListTools(t.Context(), nil); err != nil || len(opened()) != 1 || stderr.String() != "" {
		t.Errorf("the second start sets nothing up: %v, %d opened, %q", err, len(opened()), stderr)
	}
}

// Asked not to open a browser, the first start says how to sign in. An empty folder that
// was there already, open to others, is made private before the key goes in it.
func TestTheFirstRunWithoutABrowser(t *testing.T) {
	dir, opened := firstRunHere(t)
	if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // a folder open to others, on purpose
		t.Fatal(err)
	}
	t.Setenv("HITOKOMA_NO_OPEN", "1")
	cs, stderr := firstRun(t, dir)
	if _, err := cs.ListTools(t.Context(), nil); err != nil || len(opened()) != 0 ||
		!strings.Contains(stderr.String(), "To sign in, run: ") {
		t.Errorf("no browser, and the command to sign in: %v, %q, %q", err, opened(), stderr)
	}
	if info, err := os.Stat(dir); err != nil {
		t.Error(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("the folder's mode: %v", info.Mode())
	}
}

// A folder with other things in it is someone's own: a first start set up there leaves
// its permissions as they were.
func TestTheFirstRunKeepsAFoldersPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits")
	}
	dir, _ := firstRunHere(t)
	if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // a folder open to others, on purpose
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HITOKOMA_NO_OPEN", "1")
	cs, _ := firstRun(t, dir)
	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the folder's mode: %v, %v", info, err)
	}
}

// Two assistants starting at once set the hub up once, and one sign-in page opens.
func TestTwoFirstRunsAtOnce(t *testing.T) {
	dir, opened := firstRunHere(t)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			cs, _ := firstRun(t, dir)
			if _, err := cs.ListTools(t.Context(), nil); err != nil {
				t.Errorf("a start: %v", err)
			}
		})
	}
	wg.Wait()
	if got := opened(); len(got) != 1 {
		t.Errorf("one sign-in page: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, setupLock)); !os.IsNotExist(err) {
		t.Errorf("the lock is left behind: %v", err)
	}
}

// A folder where a hub has run is never set up again, even without its address: the usual
// message says what to do.
func TestTheFirstRunLeavesAnUsedFolderAlone(t *testing.T) {
	dir, opened := firstRunHere(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := local.WriteKey(dir, "hk_kept"); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	code := mcpCommand([]string{"-first-run", "-data-dir", dir}, io.NopCloser(strings.NewReader("")), nopWriteCloser{io.Discard}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "No hub has run on") || len(opened()) != 0 || answers(dir) {
		t.Errorf("left alone: %d %q, %d opened", code, stderr.String(), len(opened()))
	}
}

// A sign-in link opens in the browser only at an address on this machine: at a public one,
// mistyped perhaps, the owner runs login and sees where the link goes.
func TestASignInOpensOnlyOnThisMachine(t *testing.T) {
	st, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	opened := browser(t)
	for _, public := range []string{"https://pages.example.com", "http://192.168.1.5:8080", "not a url"} {
		if ok, err := openSignIn(st, public); ok || err != nil {
			t.Errorf("%s: %v, %v", public, ok, err)
		}
	}
	if ok, err := openSignIn(st, "http://127.0.0.1:8080"); !ok || err != nil {
		t.Errorf("this machine: %v, %v", ok, err)
	}
	if len(*opened) != 1 || !strings.HasPrefix((*opened)[0], "http://127.0.0.1:8080/signin#t=") {
		t.Errorf("opened: %q", *opened)
	}
}
