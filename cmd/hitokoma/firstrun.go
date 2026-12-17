package main

// `hitokoma mcp -first-run`: an assistant that installs Hitokoma itself, such as Claude
// Desktop from its bundle, has no terminal to run setup in. Its first start sets the hub
// up instead: it starts a hub for this machine and opens the hub's sign-in page in the
// owner's browser, once. Only a data folder where no hub has ever run is set up; any other
// is left as it is, with the usual message.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// firstRunAddr is where a first start runs the hub; empty for the usual address, or any free
// one on this machine when another program has that. A variable, so tests use a free port.
var firstRunAddr = ""

// setupLock is held while a first start sets a hub up, so two assistants starting at once
// set it up once and open one sign-in page.
const setupLock = "setup.lock"

// fresh says whether no hub has ever run in dir: no database and no key.
func fresh(dir string) bool {
	_, db := os.Stat(filepath.Join(dir, store.File))
	_, key := os.Stat(filepath.Join(dir, local.KeyFile))
	return errors.Is(db, fs.ErrNotExist) && errors.Is(key, fs.ErrNotExist)
}

// setUpFirst sets a hub up in dir, which has none, and returns it. A second start while
// the first is setting up waits for the first one's hub. ok is false when dir isn't fresh,
// so there's nothing to set up.
func setUpFirst(dir string, stderr io.Writer) (hub local.Hub, ok bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return local.Hub{}, false, err
	}
	unlock, mine, err := lockSetup(dir)
	if err != nil {
		return local.Hub{}, false, err
	}
	defer unlock()
	if !mine {
		hub, err := waitForHub(dir, time.Minute)
		return hub, err == nil, err
	}
	// Another start may have set the hub up between this one's first look and the lock.
	if hub, err := local.Read(dir); !errors.Is(err, local.ErrNoURL) {
		return hub, err == nil, err
	}
	if !fresh(dir) {
		return local.Hub{}, false, nil
	}
	// The folder will hold the key and every page: private to its owner, as the hub makes
	// one, even if it was there already and empty. A folder with other things in it is
	// someone's own, and keeps its permissions.
	if empty, err := holdsOnlyTheLock(dir); err != nil {
		return local.Hub{}, false, err
	} else if empty {
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a folder: its owner needs the execute bit to open it
			return local.Hub{}, false, fmt.Errorf("couldn't make %s private to you (%w): point -data-dir at a folder of your own", dir, err)
		}
	}
	// A hub for this machine alone, whatever this process was started with: a sign-in page
	// opens only for an address on this machine.
	if err := os.Unsetenv("HITOKOMA_PUBLIC_URL"); err != nil {
		return local.Hub{}, false, err
	}
	// Nobody here can choose another port, as setup's -addr would: the address is kept in
	// the data folder, so any free one does. The usual one, or one near it, rather than one
	// of the ports the system hands out to programs, which another may hold next time.
	addr := firstRunAddr
	for port := 8080; addr == "" && port < 8100; port++ {
		if a := net.JoinHostPort("127.0.0.1", strconv.Itoa(port)); !listening(a) {
			addr = a
		}
	}
	if addr == "" {
		if addr, err = freeLoopbackAddr(); err != nil {
			return local.Hub{}, false, err
		}
	}
	if err := ensureHub(dir, addr, ""); err != nil {
		return local.Hub{}, false, err
	}
	if hub, err = local.Read(dir); err != nil {
		return local.Hub{}, false, err
	}
	if u, err := url.Parse(hub.URL); err != nil || !config.IsLoopback(u.Hostname()) {
		return hub, true, nil
	}
	st, err := store.OpenForCommand(context.Background(), dir)
	if err != nil {
		return local.Hub{}, false, err
	}
	defer func() { _ = st.Close() }()
	login := command(dir, "login")
	if os.Getenv("HITOKOMA_NO_OPEN") == "" {
		opened, err := openSignIn(st, hub.URL)
		if err != nil {
			return local.Hub{}, false, err
		}
		if opened {
			_, _ = fmt.Fprintf(stderr, "Hitokoma's hub started, and its sign-in page opened in the browser. "+
				"If it didn't, run: %s\n", login)
			return hub, true, nil
		}
	}
	_, _ = fmt.Fprintf(stderr, "Hitokoma's hub started. To sign in, run: %s\n", login)
	return hub, true, nil
}

// holdsOnlyTheLock says whether dir is empty but for the setup lock.
func holdsOnlyTheLock(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	return len(entries) == 1 && entries[0].Name() == setupLock, nil
}

// lockSetup takes the setup lock in dir. mine is false when another start holds it; a lock
// older than two minutes was left by one that stopped, and is taken over.
func lockSetup(dir string) (unlock func(), mine bool, err error) {
	path := filepath.Join(dir, setupLock)
	for range 2 {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the hub's own folder
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, true, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, false, err
		}
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) > 2*time.Minute {
			_ = os.Remove(path)
			continue
		}
		return func() {}, false, nil
	}
	return func() {}, false, nil
}

// waitForHub waits for another start to finish setting up the hub in dir.
func waitForHub(dir string, limit time.Duration) (local.Hub, error) {
	deadline := time.Now().Add(limit)
	for {
		hub, err := local.Read(dir)
		if err == nil || !errors.Is(err, local.ErrNoURL) || time.Now().After(deadline) {
			if errors.Is(err, local.ErrNoURL) {
				err = errors.New("another assistant is setting up Hitokoma's hub, and it hasn't finished. Try again in a minute")
			}
			return hub, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// freeLoopbackAddr is an address on this machine that no program listens at now.
func freeLoopbackAddr() (string, error) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String(), nil
}

// openSignIn makes a sign-in link and opens it in the owner's browser. The link is never
// printed: it works once, and whoever has it signs in as the owner. opened is false when
// there's no browser to open it in, and for an address that isn't on this machine: a
// mistyped public name would hand the link to whoever holds it, so the owner signs in
// there with `hitokoma login`, which shows where the link goes.
func openSignIn(st *store.Store, public string) (opened bool, err error) {
	if u, err := url.Parse(public); err != nil || !config.IsLoopback(u.Hostname()) {
		return false, nil
	}
	token, err := st.NewSignInLink(context.Background(), config.SignInLinkTTL)
	if err != nil {
		return false, fmt.Errorf("make a sign-in link: %w", err)
	}
	return openBrowser(signInURL(public, token)) == nil, nil
}
