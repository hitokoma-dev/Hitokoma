package main

// `hitokoma setup`: from a fresh install to an assistant that can make a page. It starts
// the hub in the background, connects the assistants it finds here and gives them the
// skill once the owner agrees, and signs the owner in. Running it again is safe, and is how to connect one installed
// later.

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// client is an assistant setup can connect. Each is told through its own command or link,
// never by writing its settings file: the format is its maker's to change.
type client struct {
	name    string
	program string // its command, as PATH finds it
	app     string // where macOS keeps its command when PATH doesn't lead there
	// add is what its command takes before the hub's own (`hitokoma mcp`).
	add []string
	// remove clears an earlier entry, for a client that won't add over one.
	remove []string
	// json has it take the hub's command as one JSON object, after add.
	json bool
	// link opens the client at a screen where the owner confirms, in place of a command.
	link func(server []string) string
	// skills are the folders of skills it reads, under the home folder. Setup adds the
	// skill in the first, ~/.agents/skills where it reads that, since most of them do,
	// unless an assistant that has the skill reads that folder too: it might then see the
	// new copy in place of its own.
	skills func(home string) []string
}

// applications is where macOS keeps its apps. A variable, so tests find none of the real ones.
var applications = "/Applications"

func clients() []client {
	vscode := client{name: "VS Code", program: "code", add: []string{"--add-mcp"}, json: true,
		app: "Visual Studio Code.app/Contents/Resources/app/bin/code",
		skills: func(home string) []string {
			return []string{agentsSkills(home), filepath.Join(home, ".copilot", "skills"), filepath.Join(home, ".claude", "skills")}
		}}
	if runtime.GOOS == "windows" {
		// There `code` is a batch file, which doesn't pass JSON's quotes on.
		vscode.link = func(server []string) string {
			return "vscode:mcp/install?" + escaped(serverJSON("hitokoma", server))
		}
	}
	return []client{
		{name: "Claude Code", program: "claude", add: []string{"mcp", "add", "-s", "user", "hitokoma", "--"},
			remove: []string{"mcp", "remove", "-s", "user", "hitokoma"},
			skills: func(home string) []string { return []string{claudeSkills(home)} }},
		{name: "Codex", program: "codex", add: []string{"mcp", "add", "hitokoma", "--"},
			skills: func(home string) []string { return []string{agentsSkills(home), codexSkills(home)} }},
		{name: "Antigravity", program: "agy", add: []string{"mcp", "add", "hitokoma", "--"},
			skills: func(home string) []string {
				return []string{agentsSkills(home), filepath.Join(home, ".gemini", "config", "skills"), filepath.Join(home, ".gemini", "skills")}
			}},
		{name: "Grok Build", program: "grok", add: []string{"mcp", "add", "hitokoma", "--"},
			skills: func(home string) []string {
				return []string{agentsSkills(home), grokSkills(home), filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".cursor", "skills")}
			}},
		vscode,
		{name: "Cursor", program: "cursor", app: "Cursor.app/Contents/Resources/app/bin/cursor",
			link: func(server []string) string {
				config := base64.StdEncoding.EncodeToString([]byte(serverJSON("", server)))
				return "cursor://anysphere.cursor-deeplink/mcp/install?name=hitokoma&config=" + url.QueryEscape(config)
			},
			skills: func(home string) []string { return []string{filepath.Join(home, ".cursor", "skills")} }},
	}
}

// find returns the client's command, or "" when it isn't on this machine.
func (c client) find() string {
	if path, err := exec.LookPath(c.program); err == nil {
		return path
	}
	if c.app != "" {
		if path := filepath.Join(applications, c.app); exists(path) {
			return path
		}
	}
	return ""
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// args are what the client's command takes to add the hub.
func (c client) args(server []string) []string {
	if c.json {
		return append(append([]string{}, c.add...), serverJSON("hitokoma", server))
	}
	return append(append([]string{}, c.add...), server...)
}

// byHand is how the owner adds the hub to the client without setup.
func (c client) byHand(server []string) string {
	if c.link != nil {
		return "in its MCP settings, add a server named hitokoma that runs: " + shellLine(server)
	}
	program := c.program
	if _, err := exec.LookPath(program); err != nil {
		program = quoted(c.find())
	}
	if c.json {
		return program + " " + strings.Join(c.add, " ") + " '" + serverJSON("hitokoma", server) + "'"
	}
	return program + " " + strings.Join(c.add, " ") + " " + shellLine(server)
}

// connect adds the hub to the client. program is its command, as find gave it.
func (c client) connect(program string, server []string) error {
	if c.link != nil {
		return openBrowser(c.link(server))
	}
	err := tell(program, c.args(server))
	if err != nil && c.remove != nil && tell(program, c.remove) == nil {
		err = tell(program, c.args(server))
	}
	return err
}

// tell runs a client's command and returns what it said if it failed.
func tell(program string, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program, args...).CombinedOutput() //nolint:gosec // a client's command, found on PATH, given the hub's own
	if err == nil {
		return nil
	}
	if said := strings.TrimSpace(string(out)); said != "" {
		lines := strings.Split(said, "\n")
		return errors.New(strings.TrimSpace(lines[len(lines)-1]))
	}
	return err
}

// serverJSON is the hub's command as VS Code and Cursor write one down. Cursor takes the
// name beside it, not in it.
func serverJSON(name string, server []string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // a path with & in it reads as typed
	_ = enc.Encode(struct {
		Name    string   `json:"name,omitempty"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}{name, server[0], server[1:]})
	return strings.TrimSpace(b.String())
}

// escaped is text as a link carries it, with spaces as %20.
func escaped(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func shellLine(words []string) string {
	line := make([]string, len(words))
	for i, w := range words {
		line[i] = quoted(w)
	}
	return strings.Join(line, " ")
}

// hubCommand is the command a client runs to reach the hub: this program by its whole path,
// since an app started from the desktop has a PATH of its own.
func hubCommand(dataDir string) ([]string, error) {
	path, err := self()
	if err != nil {
		return nil, err
	}
	words := []string{path, "mcp"}
	if usual, err := config.ResolveDataDir(""); err != nil || usual != dataDir {
		words = append(words, "-data-dir", dataDir)
	}
	return words, nil
}

// openTerminal is where the owner answers. A variable, so tests answer for them.
var openTerminal = func() (io.ReadCloser, error) { return os.OpenFile(terminalPath, os.O_RDWR, 0) }

func setup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, "Usage: hitokoma setup [flags]\n\nStarts the hub in the background, connects the assistants on this machine and gives\n"+
			"them the Hitokoma skill once you agree, then opens the sign-in. Run it again to connect\n"+
			"one you installed later, or to bring the skill up to date.\n"+
			"With -public-url, the hub answers at that https address too, from a tunnel or proxy.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	addr := fs.String("addr", os.Getenv("HITOKOMA_ADDR"), "address for the hub to listen on; default 127.0.0.1:8080, or where it last did (env HITOKOMA_ADDR)")
	dataDir := config.DataDirFlag(fs, os.Getenv)
	noOpen := fs.Bool("no-open", os.Getenv("HITOKOMA_NO_OPEN") != "", "don't open the sign-in link in a browser (env HITOKOMA_NO_OPEN)")
	yes := fs.Bool("yes", false, "connect every assistant found and add the skill, without asking")
	public := fs.String("public-url", "", "the https address a tunnel or proxy gives the hub, such as https://pages.example.com;\n"+
		"the hub still listens on this machine alone")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		return 2
	}
	dir, err := config.ResolveDataDir(*dataDir)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	if err := ensureHub(dir, *addr, *public); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	s := setupRun{dir: dir, out: stdout, yes: *yes, noOpen: *noOpen}
	if isTerminal(stdout) {
		s.terminal = true
		if tty, err := openTerminal(); err == nil {
			defer func() { _ = tty.Close() }()
			s.owner = tty
		}
	}
	if err := s.run(); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// ensureHub leaves the hub running, as this program's version of it. With a public address
// it runs at that address: one its owner has just asked for.
func ensureHub(dir, addr, public string) error {
	if addr == "" {
		addr = defaultAddr
		if hub, err := local.Read(dir); err == nil {
			addr = hostPort(hub.URL)
		}
	}
	// Whoever runs setup wants their assistants connected, not a hub on the network.
	if host, _, err := net.SplitHostPort(addr); err != nil || !config.IsLoopback(host) {
		return fmt.Errorf("setup runs a hub for this machine alone, at an address such as 127.0.0.1:8181, not %s.\n"+
			"For one that other machines reach, put it behind https and add -public-url with that address", addr)
	}
	if public != "" {
		var err error
		if public, err = config.PublicURL(public); err != nil {
			return err
		}
	}
	last, known := publicElsewhere(dir)
	// One that others reach is its owner's to start and restart, after an update too,
	// unless they're asking for it now.
	elsewhere := known && last != "" && public == ""
	if answers(dir) {
		hub, err := local.Read(dir)
		if err != nil || elsewhere || (runningVersion(hub.URL) == version.Version && (public == "" || public == last)) {
			return err
		}
		if err := stopHub(dir); err != nil {
			return fmt.Errorf("the running hub didn't stop: %w", err)
		}
	}
	if elsewhere {
		return fmt.Errorf("this hub is open to other machines, at %s, so it's yours to start:\n\n  %s", last, startLine(dir))
	}
	taken := fmt.Errorf("another program is using %s. Give the hub another port:\n\n  %s -addr 127.0.0.1:8181", addr, command(dir, "setup"))
	if listening(addr) {
		return taken
	}
	err := startHub(dir, addr, public)
	if errors.Is(err, errPortTaken) {
		return taken
	}
	return err
}

// setupRun is setup once the hub is up.
type setupRun struct {
	dir      string
	out      io.Writer
	terminal bool      // someone reads out
	owner    io.Reader // where the owner answers, or nil when nobody can
	yes      bool
	noOpen   bool
	// answers reads owner: one reader for every question, so none takes another's answer.
	answers *bufio.Reader
}

func (s setupRun) say(format string, a ...any) { _, _ = fmt.Fprintf(s.out, format, a...) }

func (s setupRun) run() error {
	st, err := store.OpenForCommand(context.Background(), s.dir)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer func() { _ = st.Close() }()
	public, err := publicURL(context.Background(), st)
	if err != nil {
		return err
	}
	s.say("\nHitokoma is running at %s\n", public)
	if s.owner != nil {
		s.answers = bufio.NewReader(s.owner)
	}
	found := assistants()
	connected, err := s.connect(found)
	if err != nil {
		return err
	}
	s.skill(found)
	if err := s.signIn(st, public); err != nil {
		return err
	}
	if connected {
		s.say("\nReopen your assistant and ask:\n\n  Make me a Hitokoma page of this week's commits.\n" +
			"\nYou can close this window: the hub keeps running, and your assistant starts it when it isn't.\n")
	} else {
		s.say("\nYou can close this window: the hub keeps running.\n")
	}
	// Never turned on here, with -yes either: it runs page code on this machine, so it's
	// the owner's own choice.
	if !local.PreviewOn(s.dir) {
		s.say("\n%s\n", previewLine(s.dir))
	}
	if name := program(); name != "hitokoma" && name != npxLine() && runtime.GOOS != "windows" {
		s.say("To type hitokoma by name, add this line to ~/.zshrc, ~/.bashrc or the like:\n\n  export PATH=\"%s:$PATH\"\n",
			filepath.Dir(strings.Trim(name, `"`)))
	}
	s.say("\n")
	return nil
}

// here is a client on this machine, with its command as find gave it.
type here struct {
	client
	path string
}

// assistants are the clients on this machine.
func assistants() []here {
	var found []here
	for _, c := range clients() {
		if path := c.find(); path != "" {
			found = append(found, here{c, path})
		}
	}
	return found
}

// connect adds the hub to the assistants found here, if the owner says so. It reports
// whether any took it.
func (s setupRun) connect(found []here) (bool, error) {
	// An assistant keeps the program's path, and npm may clear this one away.
	if path, err := self(); err != nil {
		return false, err
	} else if fromNpx(path) {
		s.say("\nnpx runs Hitokoma from a cache that npm may clear, so no assistant was connected to it.\n"+
			"Install it to connect them:\n\n  npm install -g hitokoma\n  %s\n", commandOf("hitokoma", s.dir, "setup"))
		return false, nil
	}
	server, err := hubCommand(s.dir)
	if err != nil {
		return false, err
	}
	var names []string
	for _, c := range found {
		names = append(names, c.name)
	}
	if len(found) == 0 {
		s.say("\nNo assistant found here. Install one and run %s again, or have any app\nthat speaks MCP over stdio run:\n\n  %s\n",
			command(s.dir, "setup"), shellLine(server))
		return false, nil
	}
	them := "them"
	if len(names) == 1 {
		them = "it"
	}
	if !s.yes && !s.agrees(fmt.Sprintf("Found %s. Connect %s?", list(names), them)) {
		s.say("\nNothing was connected. To do it yourself:\n\n")
		for _, c := range found {
			s.say("  %s\n    %s\n", c.name, c.byHand(server))
		}
		return false, nil
	}
	s.say("\n")
	connected := false
	for _, c := range found {
		switch err := c.connect(c.path, server); {
		case err != nil:
			s.say("  %-12s not connected: %v\n               To do it yourself: %s\n", c.name, err, c.byHand(server))
			continue
		case c.link != nil:
			s.say("  %-12s confirm it in the window that opened\n", c.name)
		default:
			s.say("  %-12s connected\n", c.name)
		}
		connected = true
	}
	return connected, nil
}

// agrees asks the owner a question, once for all the assistants it names. Nobody to ask
// is a no.
func (s setupRun) agrees(question string) bool {
	if s.answers == nil {
		return false
	}
	s.say("\n%s [Y/n] ", question)
	line, err := s.answers.ReadString('\n')
	if err != nil {
		s.say("\n")
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true
	}
	return false
}

// skill gives the skill to the assistants found here that have none, once the owner
// agrees, and brings the copies setup made before up to date. An assistant has it when a
// folder it reads holds one, whoever put it there, and a copy added for one serves every
// other that reads its folder. A new copy goes where no assistant that has one reads it.
// It never fails setup: what it can't do, it says.
func (s setupRun) skill(found []here) {
	if len(found) == 0 {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		s.say("\nNo home folder to add the skill in. To add it: %s\n", skillLater)
		return
	}
	var (
		lacking []string            // the assistants with none
		add     []string            // the folders to add it in
		setups  []string            // the folders with a copy setup made
		owners  []string            // the folders with the owner's copy
		notes   = map[string]note{} // the setup copies' notes
		looked  = map[string]copyKind{}
		adding  = map[string]bool{}
	)
	has := map[string]bool{} // the assistants with a copy, by name
	for _, c := range found {
		for _, folder := range c.skills(home) {
			kind, seen := looked[folder]
			if !seen {
				recoverSkill(folder)
				var n note
				kind, n = skillIn(folder)
				looked[folder] = kind
				switch kind {
				case setupsCopy:
					setups, notes[folder] = append(setups, folder), n
				case ownersCopy:
					owners = append(owners, folder)
				}
			}
			has[c.name] = has[c.name] || kind != noCopy
		}
	}
	readByOneWithIt := func(folder string) bool {
		return slices.ContainsFunc(found, func(c here) bool { return has[c.name] && slices.Contains(c.skills(home), folder) })
	}
	for _, c := range found {
		if has[c.name] {
			continue
		}
		lacking = append(lacking, c.name)
		folders := c.skills(home)
		if slices.ContainsFunc(folders, func(f string) bool { return adding[f] }) {
			continue // a copy added for another serves it
		}
		folder := folders[0]
		if i := slices.IndexFunc(folders, func(f string) bool { return !readByOneWithIt(f) }); i >= 0 {
			folder = folders[i]
		}
		adding[folder] = true
		add = append(add, folder)
	}
	declined := len(lacking) > 0 && !s.yes && !s.agrees("Add the Hitokoma skill for "+list(lacking)+"?")
	if declined {
		add = nil
	}
	if len(add)+len(setups)+len(owners) > 0 {
		s.say("\n")
	}
	line := func(format string, a ...any) { s.say("  %-12s "+format+"\n", append([]any{"Skill"}, a...)...) }
	for _, folder := range add {
		if err := putSkill(folder); err != nil {
			line("not added in %s: %v", shown(folder, home), err)
		} else {
			line("added in %s", shown(folder, home))
		}
	}
	for _, folder := range setups {
		if current(notes[folder]) {
			line("up to date in %s", shown(folder, home))
		} else if err := putSkill(folder); err != nil {
			line("not brought up to date in %s: %v", shown(folder, home), err)
		} else {
			line("brought up to date in %s", shown(folder, home))
		}
	}
	for _, folder := range owners {
		line("left as it is in %s: setup didn't put it there", shown(folder, home))
	}
	if declined {
		s.say("\nTo add the skill later: %s\n", skillLater)
	}
}

// list joins names as a sentence does: one, one and two, or one, two and three.
func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// signIn gets the owner in, unless they already are. It opens the sign-in in a browser
// and never prints the link, which signs in whoever has it: an agent may be running setup,
// even at a terminal. Anyone else is told to run hitokoma login.
func (s setupRun) signIn(st *store.Store, public string) error {
	in, err := st.SignedIn(context.Background())
	if err != nil || in {
		return err
	}
	login := command(s.dir, "login")
	if !s.terminal || s.noOpen {
		s.say("\nTo sign in, the hub's owner runs: %s\n", login)
		return nil
	}
	opened, err := openSignIn(st, public)
	if err != nil {
		return err
	}
	if !opened {
		s.say("\nTo sign in, run: %s\n", login)
		return nil
	}
	s.say("\nIn the browser window that opened, click Sign in. If none did, run: %s\n", login)
	return nil
}
