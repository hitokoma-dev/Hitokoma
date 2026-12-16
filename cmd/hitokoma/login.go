package main

// The commands the owner runs beside the hub: login, key and logout. Each opens the hub's
// database, which must exist: only the hub makes one.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// open reads a command's flags and opens the hub's database, explaining what to do when
// it isn't there or needs the hub to upgrade it first. ok is false when the command should
// stop with code.
func open(name, about string, args []string, stderr io.Writer) (st *store.Store, code int, ok bool) {
	st, _, code, ok = openIn(name, about, args, stderr)
	return st, code, ok
}

// openIn is open, and also says which data folder it opened.
func openIn(name, about string, args []string, stderr io.Writer) (st *store.Store, dir string, code int, ok bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stderr, "Usage: hitokoma %s [flags]\n\n%s\n\nFlags:\n", name, about)
		fs.PrintDefaults()
	}
	dataDir := config.DataDirFlag(fs, os.Getenv)
	var err error
	if err = fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, "", 0, false
		}
		return nil, "", 2, false
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return nil, "", 2, false
	}
	dir, err = config.ResolveDataDir(*dataDir)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return nil, "", 2, false
	}
	st, err = store.OpenForCommand(context.Background(), dir)
	if errors.Is(err, store.ErrNoDatabase) {
		_, _ = fmt.Fprintf(stderr, "There's no hub data in %s.\nStart the hub first (hitokoma setup), "+
			"or point at its data with -data-dir.\n", dir)
		return nil, "", 1, false
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "open the database:", err)
		return nil, "", 1, false
	}
	return st, dir, 0, true
}

// publicURL is the address the hub last started with, so a command's links work wherever
// it's run from.
func publicURL(ctx context.Context, st *store.Store) (string, error) {
	u, err := st.Setting(ctx, store.SettingPublicURL)
	if err != nil {
		return "", err
	}
	if u == "" {
		return "", errors.New("the hub hasn't started on this data yet: start it first (hitokoma)")
	}
	return u, nil
}

func login(args []string, stdout, stderr io.Writer) int {
	st, code, ok := open("login", "Prints a link that signs you in to the hub. It works once, for 10 minutes.", args, stderr)
	if !ok {
		return code
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	public, err := publicURL(ctx, st)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	token, err := st.NewSignInLink(ctx, config.SignInLinkTTL)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "make a sign-in link:", err)
		return 1
	}
	// The link stands alone on its line, flush left, so copying it takes nothing else.
	_, _ = fmt.Fprintf(stdout, "Open this link to sign in. It works once, for 10 minutes:\n\n%s\n", signInURL(public, token))
	return 0
}

func key(args []string, stdout, stderr io.Writer) int {
	st, dir, code, ok := openIn("key", "Makes a new key for your agents and prints it. The old key stops working at once.", args, stderr)
	if !ok {
		return code
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()
	// The key is kept in its file while the database is held, and the change is made only
	// if that worked: the hub and the file never end up with different keys.
	k, err := st.ReplaceKeyAnd(ctx, func(key string) error { return local.WriteKey(dir, key) })
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "The key wasn't replaced; the old one still works.\nmake a key: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Your agents' new key. The old one no longer works:\n\n%s\n\n"+
		"It's kept in %s, where `hitokoma mcp` and the Python package find it: an assistant\n"+
		"connected with `hitokoma mcp` goes on working, and one that isn't connects with:\n\n%s\n\n"+
		"Agents on other machines need the new key.\n",
		k, filepath.Join(dir, local.KeyFile), connectLine(dir))
	return 0
}

func logout(args []string, stdout, stderr io.Writer) int {
	st, code, ok := open("logout", "Signs you out everywhere, voids unused sign-in links and disconnects the apps you allowed, for a lost laptop.", args, stderr)
	if !ok {
		return code
	}
	defer func() { _ = st.Close() }()
	n, err := st.SignOutEverywhere(context.Background())
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "sign out:", err)
		return 1
	}
	switch n {
	case 0:
		_, _ = fmt.Fprintln(stdout, "Nobody was signed in. Unused sign-in links no longer work.")
	case 1:
		_, _ = fmt.Fprintln(stdout, "Signed out: 1 sign-in ended. To sign in again, run: hitokoma login")
	default:
		_, _ = fmt.Fprintf(stdout, "Signed out: %d sign-ins ended. To sign in again, run: hitokoma login\n", n)
	}
	return 0
}
