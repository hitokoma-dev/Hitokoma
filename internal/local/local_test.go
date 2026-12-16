package local_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/local"
)

func TestTheKeyAndTheAddressGoTogether(t *testing.T) {
	dir := t.TempDir()
	if _, err := local.Read(dir); !errors.Is(err, local.ErrNoURL) {
		t.Errorf("an empty folder: %v, want ErrNoURL", err)
	}
	if err := local.WriteURL(dir, "http://127.0.0.1:8080"); err != nil {
		t.Fatal(err)
	}
	// The address alone isn't enough: a hub from before it kept a key file.
	if _, err := local.Read(dir); !errors.Is(err, local.ErrNoKey) {
		t.Errorf("no key file: %v, want ErrNoKey", err)
	}
	if err := local.WriteKey(dir, "hk_first"); err != nil {
		t.Fatal(err)
	}
	hub, err := local.Read(dir)
	if err != nil || hub != (local.Hub{URL: "http://127.0.0.1:8080", Key: "hk_first"}) {
		t.Errorf("both files: %+v, %v", hub, err)
	}
	// A new key replaces the old; nothing else is left behind.
	if err := local.WriteKey(dir, "hk_second"); err != nil {
		t.Fatal(err)
	}
	if hub, _ := local.Read(dir); hub.Key != "hk_second" {
		t.Errorf("after a new key: %+v", hub)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 2 {
		t.Errorf("the folder should hold the two files and nothing else: %v", left)
	}
	if err := os.WriteFile(filepath.Join(dir, local.KeyFile), []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := local.Read(dir); err == nil {
		t.Error("an empty key file should be an error")
	}
}

// The key is the owner's alone from the moment its file exists, whatever was at its path
// before: a file others could read, or a link to somewhere else.
func TestTheKeyFileIsPrivateFromTheStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps a file private by its folder, not by these permission bits")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, local.KeyFile)
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil { //nolint:gosec // loose on purpose: the key must not keep it
		t.Fatal(err)
	}
	if err := local.WriteKey(dir, "hk_secret"); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the key file's permissions: %v, want 0600", info.Mode().Perm())
	}

	// A link left where the key goes: the key replaces the link, and isn't written through it.
	elsewhere := filepath.Join(t.TempDir(), "readable-by-all")
	if err := os.WriteFile(elsewhere, []byte("untouched"), 0o644); err != nil { //nolint:gosec // any file of someone else's
		t.Fatal(err)
	}
	_ = os.Remove(path)
	if err := os.Symlink(elsewhere, path); err != nil {
		t.Fatal(err)
	}
	if err := local.WriteKey(dir, "hk_secret"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(elsewhere); string(b) != "untouched" { //nolint:gosec // the test's own file
		t.Errorf("the key was written through a link, to %s: %q", elsewhere, b)
	}
	if info, _ := os.Lstat(path); info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0o600 {
		t.Errorf("the key's path after replacing a link: %v", info.Mode())
	}
}
