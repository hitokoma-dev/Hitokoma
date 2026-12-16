package main

// The skill shows an assistant how to make a page in few calls. Setup gives it to the
// assistants it finds, in a folder each reads skills from, once the owner agrees. A copy
// setup made carries a note of what it wrote, so a later setup brings it up to date. Any
// other copy is the owner's: setup reads it as there, and leaves it as it is.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/hitokoma-dev/hitokoma"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

const (
	// skillName is the skill's folder in a folder of skills.
	skillName = "hitokoma"
	// skillNote is the file setup leaves in a copy it made.
	skillNote = ".hitokoma-setup"
	// skillLater adds the skill for an owner who said no, or who runs the hub in Docker.
	skillLater = "npx skills add -g hitokoma-dev/Hitokoma"
)

// skillFiles is the skill this program carries. A variable, so tests can give another.
var skillFiles = hitokoma.Skill

// rename is os.Rename. A variable, so tests can make it fail.
var rename = os.Rename

// The folders of skills the assistants read, under the home folder or the one an
// environment variable puts in its place.
func claudeSkills(home string) string {
	return filepath.Join(envOr("CLAUDE_CONFIG_DIR", home, ".claude"), "skills")
}
func codexSkills(home string) string {
	return filepath.Join(envOr("CODEX_HOME", home, ".codex"), "skills")
}
func grokSkills(home string) string {
	return filepath.Join(envOr("GROK_HOME", home, ".grok"), "skills")
}
func agentsSkills(home string) string { return filepath.Join(home, ".agents", "skills") }

func envOr(name, home, usual string) string {
	if dir := os.Getenv(name); dir != "" {
		return dir
	}
	return filepath.Join(home, usual)
}

// note is what setup wrote in a copy: the program's version, and each file's SHA-256 by
// its path, with / between folders.
type note struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

// copyKind is what a folder of skills holds by the skill's name.
type copyKind int

const (
	noCopy     copyKind = iota
	setupsCopy          // one setup made, and nobody has changed since
	ownersCopy          // anything else: a copy made by hand or by npx, an edited one, a link
)

// skillIn says what folder holds by the skill's name. It never follows a link, and what
// it can't read is the owner's.
func skillIn(folder string) (copyKind, note) {
	dir := filepath.Join(folder, skillName)
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return noCopy, note{}
	}
	if err != nil || !info.IsDir() {
		return ownersCopy, note{}
	}
	n, err := readNote(dir)
	if err != nil || !matches(dir, n.Files) {
		return ownersCopy, note{}
	}
	return setupsCopy, n
}

func readNote(dir string) (note, error) {
	var n note
	path := filepath.Join(dir, skillNote)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return n, errors.New("no note")
	}
	b, err := os.ReadFile(path) //nolint:gosec // setup's own note, in a folder of skills
	if err != nil {
		return n, err
	}
	err = json.Unmarshal(b, &n)
	return n, err
}

var errChanged = errors.New("changed")

// matches reports whether dir holds exactly these files, as plain files with these sums.
// Python's .pyc files in __pycache__ don't count: it writes them as it runs the scripts.
func matches(dir string, files map[string]string) bool {
	seen := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case rel == "." || rel == skillNote || d.IsDir():
			return nil
		case !d.Type().IsRegular():
			return errChanged
		case filepath.Base(filepath.Dir(path)) == "__pycache__" && strings.HasSuffix(d.Name(), ".pyc"):
			return nil
		}
		b, err := os.ReadFile(path) //nolint:gosec // a file of the skill's copy
		if err != nil {
			return err
		}
		if want, ok := files[rel]; !ok || want != sum(b) {
			return errChanged
		}
		seen++
		return nil
	})
	return err == nil && seen == len(files)
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// carried is the skill this program carries, as a note lists it.
func carried() (map[string]string, error) {
	files := map[string]string{}
	src := skillFiles()
	err := fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(src, path)
		files[path] = sum(b)
		return err
	})
	return files, err
}

// current reports whether a copy setup made is this program's.
func current(n note) bool {
	files, err := carried()
	return err == nil && maps.Equal(files, n.Files)
}

// writeSkill writes the skill this program carries into dir, with its note.
func writeSkill(dir string) error {
	n := note{Version: version.Version, Files: map[string]string{}}
	src := skillFiles()
	err := fs.WalkDir(src, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		to := filepath.Join(dir, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(to, 0o700)
		}
		b, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		n.Files[path] = sum(b)
		return os.WriteFile(to, b, 0o600)
	})
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, skillNote), append(b, '\n'), 0o600)
}

// putSkill puts the skill this program carries in folder, in place of a copy setup made
// there. The new copy is written in full beside the folder of skills, never in it: an
// assistant loads any folder there that holds a SKILL.md, half-written or not. The old copy
// is put back if the new one can't take its place.
func putSkill(folder string) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	folder, err := filepath.EvalSymlinks(folder) // renames stay on the folder's own disk
	if err != nil {
		return err
	}
	fresh := filepath.Join(filepath.Dir(folder), ".hitokoma-skill-new")
	old := filepath.Join(filepath.Dir(folder), ".hitokoma-skill-old")
	// What a run that was cut short left.
	if err := errors.Join(os.RemoveAll(fresh), os.RemoveAll(old)); err != nil {
		return err
	}
	if err := writeSkill(fresh); err != nil {
		return errors.Join(err, os.RemoveAll(fresh))
	}
	// The owner may have put a copy there while setup waited for an answer.
	if kind, _ := skillIn(folder); kind == ownersCopy {
		return errors.Join(errors.New("a copy setup didn't make is there now"), os.RemoveAll(fresh))
	}
	dir := filepath.Join(folder, skillName)
	_, err = os.Lstat(dir)
	aside := err == nil
	if aside {
		if err := rename(dir, old); err != nil {
			return errors.Join(err, os.RemoveAll(fresh))
		}
	}
	if err := rename(fresh, dir); err != nil {
		if aside {
			err = errors.Join(err, rename(old, dir))
		}
		return errors.Join(err, os.RemoveAll(fresh))
	}
	_ = os.RemoveAll(old)
	return nil
}

// recoverSkill puts back the copy a run moved aside, when the run was cut short before the
// new one took its place. Only setup's own copies are ever moved aside.
func recoverSkill(folder string) {
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return
	}
	old := filepath.Join(filepath.Dir(folder), ".hitokoma-skill-old")
	if _, err := os.Lstat(filepath.Join(folder, skillName)); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if info, err := os.Lstat(old); err == nil && info.IsDir() {
		_ = rename(old, filepath.Join(folder, skillName))
	}
}

// shown is a folder as setup names it: under ~ when it's in the home folder.
func shown(path, home string) string {
	if runtime.GOOS == "windows" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		return "~/" + filepath.ToSlash(rel)
	}
	return path
}
