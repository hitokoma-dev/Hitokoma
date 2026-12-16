// Package local is what the hub leaves in its data folder for programs on the same
// machine: the agents' key, and the address the hub listens on here. With them,
// `hitokoma mcp` and the Python package reach the hub with nothing to paste.
//
// The two go together. The key in the file is for the hub at the address in the file, and
// is never sent anywhere else: a caller that names another address brings its own key.
package local

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The files' names, in the hub's data folder.
const (
	KeyFile = "key"
	URLFile = "url"
	// PIDFile holds the running hub's process number, for `hitokoma stop`.
	PIDFile = "pid"
	// LogFile holds what a hub running in the background would have said at a terminal.
	LogFile = "hub.log"
	// PreviewFile is there while the owner lets agents see their pages drawn on this
	// machine (`hitokoma preview on`). The hub looks for it on every view_page call.
	PreviewFile = "preview"
)

// ErrNoKey means the data folder has no key file: the hub made its key before it kept
// one there.
var ErrNoKey = errors.New("no key file")

// ErrNoURL means the hub has never started on this data folder, so nothing says where it
// listens.
var ErrNoURL = errors.New("no address file")

// WriteKey keeps the agents' key where programs on this machine find it.
func WriteKey(dataDir, key string) error { return write(dataDir, KeyFile, key) }

// WriteURL records where the hub listens on this machine.
func WriteURL(dataDir, url string) error { return write(dataDir, URLFile, url) }

// SetPreview turns the preview on or off for the hub whose data is in dataDir.
func SetPreview(dataDir string, on bool) error {
	if !on {
		err := os.Remove(filepath.Join(dataDir, PreviewFile))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return write(dataDir, PreviewFile, "on: agents may ask this hub to draw their pages (hitokoma preview off turns it off)")
}

// PreviewOn says whether the owner has turned the preview on.
func PreviewOn(dataDir string) bool {
	_, err := os.Stat(filepath.Join(dataDir, PreviewFile))
	return err == nil
}

// WritePID records the running hub's process number.
func WritePID(dataDir string, pid int) error { return write(dataDir, PIDFile, strconv.Itoa(pid)) }

// ReadPID returns it. After a crash the file names a process that's gone, or by then
// another program's: ask the hub for an answer before trusting it.
func ReadPID(dataDir string) (int, error) {
	s, err := read(dataDir, PIDFile)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(s)
}

// RemovePID forgets a hub that's stopping, unless another has started on the folder since.
func RemovePID(dataDir string, pid int) {
	if is, err := ReadPID(dataDir); err == nil && is == pid {
		_ = os.Remove(filepath.Join(dataDir, PIDFile))
	}
}

// write replaces a file with one that is the owner's alone from the moment it exists: a
// new file made private, then moved into place. Writing through the old path could follow
// a link left there, or keep looser permissions it already had.
func write(dataDir, name, content string) error {
	if dataDir == "" {
		return errors.New("no data folder to write " + name + " in")
	}
	f, err := os.CreateTemp(dataDir, "."+name+"-*") // made with 0600, and never an existing file
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.WriteString(content + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(dataDir, name))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write %s: %w", filepath.Join(dataDir, name), err)
	}
	return nil
}

// Hub is the hub on this machine, as its data folder describes it.
type Hub struct {
	URL string // where it listens here, such as http://127.0.0.1:8080
	Key string // the agents' key
}

// Read returns the hub's address and key from its data folder: both, or an error saying
// which is missing.
func Read(dataDir string) (Hub, error) {
	url, err := read(dataDir, URLFile)
	if errors.Is(err, os.ErrNotExist) {
		return Hub{}, ErrNoURL
	}
	if err != nil {
		return Hub{}, err
	}
	key, err := read(dataDir, KeyFile)
	if errors.Is(err, os.ErrNotExist) {
		return Hub{}, ErrNoKey
	}
	if err != nil {
		return Hub{}, err
	}
	return Hub{URL: url, Key: key}, nil
}

func read(dataDir, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, name)) //nolint:gosec // one of the hub's two files, in its own folder
	if err != nil {
		return "", err
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", fmt.Errorf("%s is empty", filepath.Join(dataDir, name))
	}
	return s, nil
}
