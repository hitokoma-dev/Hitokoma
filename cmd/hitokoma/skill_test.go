package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// ownHome gives the test a home folder of its own, with none of the assistants' own
// folders moved elsewhere.
func ownHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for name, value := range map[string]string{"HOME": home, "USERPROFILE": home, "CLAUDE_CONFIG_DIR": "", "CODEX_HOME": "", "GROK_HOME": ""} {
		t.Setenv(name, value)
	}
	return home
}

// read is a file of the test's own, or "" when there's none.
func read(path string) string {
	b, _ := os.ReadFile(path) //nolint:gosec // a file the test made
	return string(b)
}

// another makes the skill this program carries a different one, as a later release's is.
func another(t *testing.T) {
	t.Helper()
	was := skillFiles
	skillFiles = func() fs.FS {
		return fstest.MapFS{"SKILL.md": {Data: []byte("---\nname: hitokoma\n---\nLater.\n")}}
	}
	t.Cleanup(func() { skillFiles = was })
}

// The program carries the skill as the repository holds it, file for file.
func TestTheSkillIsCarried(t *testing.T) {
	files, err := carried()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join("..", "..", "SKILLS", "hitokoma")
	want := map[string]bool{}
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(src, path)
			b, err := os.ReadFile(path) //nolint:gosec // the repository's own file
			if err != nil {
				return err
			}
			if files[filepath.ToSlash(rel)] != sum(b) {
				t.Errorf("%s isn't carried as it is", rel)
			}
			want[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(want) || !want["SKILL.md"] || !want["scripts/hk.py"] {
		t.Errorf("carried %d files, the repository has %d: %v", len(files), len(want), files)
	}
}

// A copy setup made is its own to bring up to date: the new one takes its place whole,
// with nothing of the old left in it. Python's __pycache__ isn't a change.
func TestSetupsCopy(t *testing.T) {
	folder := filepath.Join(t.TempDir(), ".claude", "skills")
	if err := putSkill(folder); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(folder, skillName)
	kind, n := skillIn(folder)
	if kind != setupsCopy || !current(n) || !exists(filepath.Join(dir, "SKILL.md")) || !exists(filepath.Join(dir, "scripts", "hk.py")) {
		t.Fatalf("a fresh copy: %v, current %v", kind, current(n))
	}
	if err := os.MkdirAll(filepath.Join(dir, "scripts", "__pycache__"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scripts", "__pycache__", "hk.pyc"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if kind, _ := skillIn(folder); kind != setupsCopy {
		t.Errorf("Python's cache makes it %v", kind)
	}
	another(t)
	if kind, n := skillIn(folder); kind != setupsCopy || current(n) {
		t.Fatalf("an older copy: %v, current %v", kind, current(n))
	}
	if err := putSkill(folder); err != nil {
		t.Fatal(err)
	}
	if b := read(filepath.Join(dir, "SKILL.md")); !strings.Contains(b, "Later.") || exists(filepath.Join(dir, "scripts")) {
		t.Errorf("brought up to date, with nothing of the old: %q", b)
	}
	for _, left := range []string{".hitokoma-skill-new", ".hitokoma-skill-old"} {
		if exists(filepath.Join(filepath.Dir(folder), left)) {
			t.Errorf("%s left behind", left)
		}
	}
}

// Every other copy is the owner's: changed, added to, made by hand, or a link.
func TestOwnersCopies(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "skills")
	dir := filepath.Join(folder, skillName)
	for name, change := range map[string]func() error{
		"edited": func() error { return os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("mine"), 0o600) },
		"added to": func() error {
			return os.WriteFile(filepath.Join(dir, "references", "notes.md"), []byte("mine"), 0o600)
		},
		"a file gone":   func() error { return os.Remove(filepath.Join(dir, "scripts", "hk.py")) },
		"without note":  func() error { return os.Remove(filepath.Join(dir, skillNote)) },
		"a broken note": func() error { return os.WriteFile(filepath.Join(dir, skillNote), []byte("{"), 0o600) },
		"a file of the owner's in __pycache__": func() error {
			return errors.Join(os.MkdirAll(filepath.Join(dir, "scripts", "__pycache__"), 0o700),
				os.WriteFile(filepath.Join(dir, "scripts", "__pycache__", "notes.txt"), []byte("mine"), 0o600))
		},
	} {
		if err := errors.Join(os.RemoveAll(dir), putSkill(folder), change()); err != nil {
			t.Fatal(err)
		}
		if kind, _ := skillIn(folder); kind != ownersCopy {
			t.Errorf("%s: %v", name, kind)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if kind, _ := skillIn(folder); kind != noCopy {
		t.Errorf("none: %v", kind)
	}
	elsewhere := filepath.Join(t.TempDir(), "hitokoma")
	if err := putSkill(filepath.Dir(elsewhere)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Skip("no links here:", err)
	}
	if kind, _ := skillIn(folder); kind != ownersCopy {
		t.Errorf("a link to a copy setup made: %v", kind)
	}
	if err := os.RemoveAll(elsewhere); err != nil {
		t.Fatal(err)
	}
	if kind, _ := skillIn(folder); kind != ownersCopy {
		t.Errorf("a link to nothing: %v", kind)
	}
}

// When the new copy can't take the old one's place, the old one is put back, and what an
// earlier run left behind is cleared first.
func TestAFailedSwap(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "skills")
	if err := putSkill(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(filepath.Dir(folder), ".hitokoma-skill-new", "half"), 0o700); err != nil {
		t.Fatal(err)
	}
	another(t)
	was := rename
	t.Cleanup(func() { rename = was })
	calls := 0
	rename = func(from, to string) error {
		if calls++; calls == 2 {
			return errors.New("in use")
		}
		return was(from, to)
	}
	if err := putSkill(folder); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("the error: %v", err)
	}
	if kind, n := skillIn(folder); kind != setupsCopy || current(n) {
		t.Errorf("the old copy, put back: %v, current %v", kind, current(n))
	}
	if exists(filepath.Join(filepath.Dir(folder), ".hitokoma-skill-new")) {
		t.Error("the new copy is left behind")
	}
	rename = was
	if err := putSkill(folder); err != nil {
		t.Fatal(err)
	}
	if kind, n := skillIn(folder); kind != setupsCopy || !current(n) {
		t.Errorf("the next run: %v, current %v", kind, current(n))
	}
}

// Setup asks once for the assistants without the skill, and adds it where they read it: a
// copy for Claude Code, and one in ~/.agents/skills that Codex, Grok Build and VS Code
// all read. Run again, it asks nothing and keeps its copies up to date.
func TestSetupAddsTheSkill(t *testing.T) {
	dir, _ := startedHub(t, "http://127.0.0.1:8080")
	browser(t)
	standIns(t, map[string]string{"claude": "", "codex": "", "grok": "", "code": ""})
	home, _ := os.UserHomeDir()
	setup := func(answers string) string {
		t.Helper()
		var out bytes.Buffer
		if err := (setupRun{dir: dir, out: &out, terminal: true, owner: strings.NewReader(answers)}).run(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	said := setup("\n\n")
	for _, want := range []string{
		"Add the Hitokoma skill for Claude Code, Codex, Grok Build and VS Code? [Y/n]",
		"Skill        added in ~/.claude/skills\n",
		"Skill        added in ~/.agents/skills\n",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("setup should say %q:\n%s", want, said)
		}
	}
	for folder, want := range map[string]bool{".claude": true, ".agents": true, ".grok": false, ".copilot": false, ".codex": false} {
		if got := exists(filepath.Join(home, folder, "skills", skillName, "SKILL.md")); got != want {
			t.Errorf("a copy in %s: %v", folder, got)
		}
	}
	said = setup("\n")
	if strings.Contains(said, "Add the Hitokoma skill") || strings.Count(said, "Skill        up to date in") != 2 {
		t.Errorf("again, nothing to ask:\n%s", said)
	}
	another(t)
	said = setup("\n")
	if strings.Count(said, "Skill        brought up to date in") != 2 {
		t.Errorf("a later release brings its copies up to date:\n%s", said)
	}
	if b := read(filepath.Join(home, ".agents", "skills", skillName, "SKILL.md")); !strings.Contains(b, "Later.") {
		t.Errorf("the copy now: %q", b)
	}
}

// An assistant that already has the skill, in any folder it reads, gets no second copy,
// and a copy setup didn't make is left as it is.
func TestSetupLeavesTheOwnersCopy(t *testing.T) {
	dir, _ := startedHub(t, "http://127.0.0.1:8080")
	browser(t)
	standIns(t, map[string]string{"codex": ""})
	home, _ := os.UserHomeDir()
	codex := filepath.Join(t.TempDir(), "codex")
	t.Setenv("CODEX_HOME", codex)
	mine := filepath.Join(codex, "skills", skillName)
	if err := os.MkdirAll(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("my own"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := (setupRun{dir: dir, out: &out, yes: true}).run(); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	if strings.Contains(said, "Add the Hitokoma skill") || !strings.Contains(said, "Skill        left as it is in "+filepath.Join(codex, "skills")) {
		t.Errorf("setup said:\n%s", said)
	}
	if exists(filepath.Join(home, ".agents", "skills", skillName)) {
		t.Error("a second copy for Codex")
	}
	if b := read(filepath.Join(mine, "SKILL.md")); b != "my own" {
		t.Errorf("the owner's copy is now %q", b)
	}
}

// No adds nothing, and says how to add it later. With nobody to ask it's a no, but a copy
// setup made before is still brought up to date: the owner agreed to that one.
func TestSetupAsksBeforeTheSkill(t *testing.T) {
	dir, _ := startedHub(t, "http://127.0.0.1:8080")
	browser(t)
	standIns(t, map[string]string{"claude": "", "codex": ""})
	home, _ := os.UserHomeDir()
	var out bytes.Buffer
	if err := (setupRun{dir: dir, out: &out, terminal: true, owner: strings.NewReader("\nn\n")}).run(); err != nil {
		t.Fatal(err)
	}
	said := out.String()
	if strings.Count(said, " connected\n") != 2 || !strings.Contains(said, "Add the Hitokoma skill for Claude Code and Codex? [Y/n]") ||
		!strings.Contains(said, "To add the skill later: "+skillLater) || strings.Contains(said, "Skill        added") {
		t.Errorf("a no:\n%s", said)
	}
	if exists(filepath.Join(home, ".claude", "skills")) || exists(filepath.Join(home, ".agents", "skills")) {
		t.Error("a no wrote a folder of skills")
	}
	claude := filepath.Join(home, ".claude", "skills")
	if err := putSkill(claude); err != nil {
		t.Fatal(err)
	}
	another(t)
	out.Reset()
	if err := (setupRun{dir: dir, out: &out}).run(); err != nil {
		t.Fatal(err)
	}
	said = out.String()
	if !strings.Contains(said, "Skill        brought up to date in ~/.claude/skills") || !strings.Contains(said, "To add the skill later") {
		t.Errorf("nobody to ask:\n%s", said)
	}
	if exists(filepath.Join(home, ".agents", "skills")) {
		t.Error("nobody agreed to a copy for Codex")
	}
}

// One copy in ~/.agents/skills serves every assistant that reads it there.
func TestOneCopyForTheOthers(t *testing.T) {
	dir, _ := startedHub(t, "http://127.0.0.1:8080")
	browser(t)
	standIns(t, map[string]string{"agy": "", "grok": "", "code": ""})
	home, _ := os.UserHomeDir()
	var out bytes.Buffer
	if err := (setupRun{dir: dir, out: &out, yes: true}).run(); err != nil {
		t.Fatal(err)
	}
	if said := out.String(); strings.Count(said, "Skill        added in") != 1 || !strings.Contains(said, "Skill        added in ~/.agents/skills\n") {
		t.Errorf("setup said:\n%s", said)
	}
	for _, folder := range []string{".grok", ".copilot", ".gemini", ".claude", ".cursor"} {
		if exists(filepath.Join(home, folder)) {
			t.Errorf("a copy in %s too", folder)
		}
	}
}

// What a run that was cut short left beside the folder never reaches the new copy, and a
// copy it had moved aside comes back before setup looks.
func TestARunCutShort(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "skills")
	parent := filepath.Dir(folder)
	for _, left := range []string{".hitokoma-skill-new", ".hitokoma-skill-old"} {
		if err := os.MkdirAll(filepath.Join(parent, left), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, left, "stale.md"), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := putSkill(folder); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(folder, skillName)
	if kind, n := skillIn(folder); kind != setupsCopy || !current(n) || exists(filepath.Join(dir, "stale.md")) {
		t.Errorf("the copy: %v, current %v", kind, current(n))
	}
	for _, left := range []string{".hitokoma-skill-new", ".hitokoma-skill-old"} {
		if exists(filepath.Join(parent, left)) {
			t.Errorf("%s left behind", left)
		}
	}
	// Cut short between the two renames: the only copy is the one moved aside.
	if err := os.Rename(dir, filepath.Join(parent, ".hitokoma-skill-old")); err != nil {
		t.Fatal(err)
	}
	recoverSkill(folder)
	if kind, _ := skillIn(folder); kind != setupsCopy || exists(filepath.Join(parent, ".hitokoma-skill-old")) {
		t.Errorf("put back: %v", kind)
	}
}

// A copy the owner put there while setup waited for an answer isn't replaced.
func TestACopyThatCameMeanwhile(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "skills")
	mine := filepath.Join(folder, skillName)
	if err := os.MkdirAll(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("my own"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := putSkill(folder); err == nil || read(filepath.Join(mine, "SKILL.md")) != "my own" {
		t.Errorf("replaced the owner's copy: %v", err)
	}
	if exists(filepath.Join(filepath.Dir(folder), ".hitokoma-skill-new")) {
		t.Error("the new copy is left behind")
	}
}

// A new copy goes where no assistant that has the skill reads it: Grok Build reads
// ~/.agents/skills before ~/.claude/skills, so a copy there would take the owner's place.
// Grok Build reads ~/.claude/skills itself, wherever CLAUDE_CONFIG_DIR puts Claude Code's.
func TestANewCopyTakesNoOnesPlace(t *testing.T) {
	dir, _ := startedHub(t, "http://127.0.0.1:8080")
	browser(t)
	standIns(t, map[string]string{"claude": "", "codex": "", "grok": ""})
	home, _ := os.UserHomeDir()
	mine := filepath.Join(home, ".claude", "skills", skillName)
	if err := os.MkdirAll(mine, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "SKILL.md"), []byte("my own"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := (setupRun{dir: dir, out: &out, yes: true}).run(); err != nil {
		t.Fatal(err)
	}
	if said := out.String(); !strings.Contains(said, "Skill        added in ~/.codex/skills\n") || exists(filepath.Join(home, ".agents")) {
		t.Errorf("setup said:\n%s", said)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "elsewhere"))
	if err := os.Rename(filepath.Join(home, ".claude"), filepath.Join(home, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := (setupRun{dir: dir, out: &out, yes: true}).run(); err != nil {
		t.Fatal(err)
	}
	// Codex has its copy by now, and reads ~/.agents/skills too: Grok Build gets its own.
	if said := out.String(); !strings.Contains(said, "Skill        added in ~/.grok/skills\n") || exists(filepath.Join(home, ".agents")) {
		t.Errorf("Grok Build doesn't read the skills under CLAUDE_CONFIG_DIR:\n%s", said)
	}
}
