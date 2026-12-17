// Command hitokoma runs the Hitokoma hub, and the few commands its owner runs beside it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/compile"
	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/kit"
	"github.com/hitokoma-dev/hitokoma/internal/licenses"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/look"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/server"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

const usage = `Usage: hitokoma [command] [flags]

With no command, hitokoma runs the hub (hitokoma -h for its flags).

Commands:
  setup     start the hub in the background, connect the assistants here, add the skill
  stop      stop the hub
  mcp       speak MCP for an assistant, which starts it
  login     print a link that signs you in to the hub, once
  key       make a new key for your agents and print it (the old one stops working)
  logout    sign out everywhere, for a lost laptop
  preview   let your agents see the pages they make (on, off or status)
  licenses  print the licences of the software and fonts hitokoma carries
  health    check that the hub on this machine answers (for container health checks)
  version   print the version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	// No command, or flags alone, runs the hub.
	if len(args) == 0 || strings.HasPrefix(args[0], "-") && !isHelp(args[0]) {
		return serve(args, stdout, stderr)
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], stdout, stderr)
	case "setup":
		return setup(args[1:], stdout, stderr)
	case "stop":
		return stop(args[1:], stdout, stderr)
	case "mcp":
		return mcpCommand(args[1:], os.Stdin, os.Stdout, stderr)
	case "login":
		return login(args[1:], stdout, stderr)
	case "key":
		return key(args[1:], stdout, stderr)
	case "logout":
		return logout(args[1:], stdout, stderr)
	case "preview":
		return previewCommand(args[1:], stdout, stderr)
	case "health":
		return health(args[1:])
	case "licenses", "licences":
		if err := licenses.Write(stdout); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	case "version":
		_, _ = fmt.Fprintf(stdout, "hitokoma %s (%s)\n", version.Version, version.Commit)
		return 0
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		_, _ = fmt.Fprintln(stdout, "\nThe hub's flags:")
		config.PrintFlags(stdout, os.Getenv)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

// isHelp says whether a word asks for usage.
func isHelp(arg string) bool { return arg == "help" || arg == "-h" || arg == "--help" }

func serve(args []string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(args, os.Getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	// On a terminal the log is lines to read; anywhere else it's JSON to collect.
	var handler slog.Handler = slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel})
	if isTerminal(stderr) {
		handler = slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel})
	}
	log := slog.New(handler)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// One hub to a data folder, whatever port the second would take: one started in the
	// background is easy to forget.
	if answers(cfg.DataDir) {
		_, _ = fmt.Fprintf(stderr, "The hub is already running, in the background or in another terminal.\n"+
			"To start it here instead, stop that one first: %s\n", command(cfg.DataDir, "stop"))
		return 1
	}
	// The port first: a second hub started by mistake on a running hub's data stops here,
	// before it can record its own address over the running one's.
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.Addr)
	if err != nil {
		log.Error("listen", "addr", cfg.Addr, "err", err)
		return 1
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		_ = ln.Close()
		log.Error("open the database", "dir", cfg.DataDir, "err", err)
		return 1
	}
	defer func() { _ = st.Close() }()
	// Remembered for the commands run beside the hub, so their links name this address.
	if err := st.SetSetting(ctx, store.SettingPublicURL, cfg.PublicURL); err != nil {
		log.Error("record the public address", "err", err)
		return 1
	}
	// The key, then where the hub listens on this machine, for the programs here that talk
	// to it: both in place before the first request is served, and the address last, so a
	// program that finds the address finds the key too.
	isNew, err := makeKey(ctx, st, cfg.DataDir)
	if err != nil {
		log.Error("make the hub's key", "err", err)
		return 1
	}
	if err := local.WriteURL(cfg.DataDir, localURL(ln.Addr())); err != nil {
		log.Error("record the local address", "err", err)
		return 1
	}
	// For `hitokoma stop`. A hub that can't write it runs as well without.
	if err := local.WritePID(cfg.DataDir, os.Getpid()); err != nil {
		log.Warn("record the process number", "err", err)
	}
	defer local.RemovePID(cfg.DataDir, os.Getpid())

	svc := &pages.Service{Store: st, PublicURL: cfg.PublicURL, Log: log,
		KeyFile:     filepath.Join(cfg.DataDir, local.KeyFile),
		PreviewFile: filepath.Join(cfg.DataDir, local.PreviewFile)}
	// The preview's browsers are stopped, and waited for, before the hub ends.
	renderer := look.New()
	defer renderer.Close()
	k, err := kit.Load()
	if err != nil {
		log.Warn("pages are disabled", "err", err)
		k = nil
	} else {
		svc.Compiler = compile.New(k.Exports())
		svc.Preview = server.NewPreview(k, renderer)
		svc.KitHash = pages.Marker(k.Hash())
		// Before serving: a page compiled for another kit is compiled again, so an
		// upgrade can't leave pages running code this hub's kit no longer fits.
		start := time.Now()
		again, failed, err := svc.Recompile(ctx)
		if err != nil {
			log.Error("compile pages again for this kit", "err", err)
			return 1
		}
		if again > 0 {
			log.Info("pages compiled again for this hub's kit", "pages", again, "no_longer_compile", failed,
				"duration_ms", time.Since(start).Milliseconds())
		}
	}

	srv := &http.Server{
		Addr: cfg.Addr,
		Handler: server.New(server.Options{
			Log: log, Pages: svc, Kit: k, PublicURL: cfg.PublicURL,
			MCPCommand: mcpLine(cfg.DataDir), SetupCommand: setupLine(cfg.DataDir), LoginCommand: loginLine(),
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	// Requests waiting for a page to change end at once, so shutdown doesn't wait for them.
	srv.RegisterOnShutdown(svc.CloseWaits)
	srv.RegisterOnShutdown(renderer.Close)

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr, "public_url", cfg.PublicURL, "data_dir", cfg.DataDir,
			"version", version.Version)
		errc <- srv.Serve(ln)
	}()

	if err := welcome(ctx, st, cfg, log, stdout, isTerminal(stdout), isNew); err != nil {
		log.Error("start", "err", err)
		return 1
	}

	select {
	case err := <-errc:
		log.Error("server stopped", "err", err)
		return 1
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("shutdown", "err", err)
		return 1
	}
	log.Info("stopped")
	return 0
}

// localURL is where a program on this machine reaches the hub: the address it's bound
// to, or this machine's own when it listens on every address.
func localURL(addr net.Addr) string {
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return "http://" + addr.String()
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
		if ip.To4() == nil {
			host = "::1"
		}
	}
	return "http://" + net.JoinHostPort(host, port)
}

// makeKey makes the hub's key on its first run and keeps it in the data folder, where
// `hitokoma mcp` and the Python package find it. It reports whether the hub is new. The key
// is never shown.
func makeKey(ctx context.Context, st *store.Store, dataDir string) (isNew bool, err error) {
	key, err := st.EnsureKey(ctx)
	if err != nil || key == "" {
		return false, err
	}
	return true, local.WriteKey(dataDir, key)
}

// welcome tells the owner how to get in. A sign-in link is shown once, on a terminal, when
// the hub is new, and never through the log; later, or with no terminal (a container), the
// hub says which command prints one, so a log never holds a link that signs someone in.
func welcome(ctx context.Context, st *store.Store, cfg config.Config, log *slog.Logger, stdout io.Writer, terminal, isNew bool) error {
	if !terminal {
		if isNew {
			log.Info("this hub is new", "sign_in", "run: "+loginLine(), "connect", connectLine(cfg.DataDir))
		} else {
			log.Info("to sign in, run: " + loginLine())
		}
		return nil
	}
	if !isNew {
		_, _ = fmt.Fprintf(stdout, "\nHitokoma is running at %s\nTo sign in, run: %s\n\n", cfg.PublicURL, loginLine())
		return nil
	}
	link, err := st.NewSignInLink(ctx, config.SignInLinkTTL)
	if err != nil {
		return fmt.Errorf("make a sign-in link: %w", err)
	}
	who, connect := "the assistants on this machine", setupLine(cfg.DataDir)
	if connect == "" {
		who, connect = "Claude Code", connectLine(cfg.DataDir)
	}
	_, _ = fmt.Fprintf(stdout, `
Hitokoma is running at %[1]s

Sign in. This link works once, for 10 minutes; "%[5]s" prints another:

%[2]s

Connect %[6]s, from another terminal:

%[3]s

Then ask one for a page. Scripts find the hub's key in %[4]s

`, cfg.PublicURL, signInURL(cfg.PublicURL, link), connect, filepath.Join(cfg.DataDir, local.KeyFile), loginLine(), who)
	// A new hub on this machine, started by someone at a terminal: the link opens in their
	// browser, where one press signs them in. Never for a hub that others reach.
	if u, err := url.Parse(cfg.PublicURL); !cfg.NoOpen && err == nil && config.IsLoopback(u.Hostname()) {
		_ = openBrowser(signInURL(cfg.PublicURL, link)) // no browser to open is no failure
	}
	return nil
}

// openBrowser opens an address in the owner's browser. A variable, so tests open nothing.
//
// The address goes to the system's opener as an argument, so for the moment the browser
// starts, other accounts on this machine can see it. It's a link that works once: on a
// machine shared with people you don't trust, start the hub with -no-open. (Handing the
// browser a private file that leads to the link would hide it, but a browser installed
// as a snap or a flatpak, Ubuntu's own Firefox among them, can't read the hub's folder.)
var openBrowser = func(address string) error {
	program, args := opener(address)
	// With no desktop the opener may start a text browser in this very terminal.
	if program == "xdg-open" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no desktop")
	}
	cmd := exec.CommandContext(context.Background(), program, args...) //nolint:gosec // a fixed program, given the hub's own link
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// opener is the system's own program for opening an address. macOS and Windows keep it in one
// place, and it's started from there, so that nothing else on PATH gets the link.
func opener(address string) (program string, args []string) {
	switch runtime.GOOS {
	case "darwin":
		return "/usr/bin/open", []string{address}
	case "windows":
		root := os.Getenv("SystemRoot")
		if !filepath.IsAbs(root) {
			root = `C:\Windows`
		}
		return filepath.Join(root, "System32", "rundll32.exe"), []string{"url.dll,FileProtocolHandler", address}
	}
	return "xdg-open", []string{address}
}

// signInURL is a sign-in link. Its token comes after the #, the one part of an address a
// browser never sends: no proxy, access log or link preview on the way sees it. The page
// at /signin hands it to its button.
func signInURL(public, token string) string { return public + "/signin#t=" + token }

// connectLine is the command that connects Claude Code to the hub, in every folder: no
// address and no key, since `hitokoma mcp` reads both from the data folder. A folder that
// isn't the usual one is named, so the command finds this hub and not another.
func connectLine(dataDir string) string {
	return "claude mcp add -s user hitokoma -- " + mcpLine(dataDir)
}

// mcpLine is the command an assistant runs to reach this hub. In a container the hub
// can't know how it's reached from outside, so the image says (HITOKOMA_MCP_COMMAND).
func mcpLine(dataDir string) string {
	if given := os.Getenv("HITOKOMA_MCP_COMMAND"); given != "" {
		return given
	}
	line := command(dataDir, "mcp")
	if strings.HasPrefix(line, "npx ") && runtime.GOOS == "windows" {
		line = "cmd /c " + line // npx is a batch file there, which an assistant can't start itself
	}
	return line
}

// setupLine is the command that connects the assistants on the hub's machine, or "" where
// setup can't: in a container, which can't see them, and for a program npm put there for now.
func setupLine(dataDir string) string {
	if os.Getenv("HITOKOMA_MCP_COMMAND") != "" || passingSelf() {
		return ""
	}
	return command(dataDir, "setup")
}

// loginLine is how the sign-in screens tell the owner to sign in. Anyone who reaches the
// hub sees them, so it names no folder of this machine.
func loginLine() string {
	if passingSelf() {
		return npxLine() + " login"
	}
	return "hitokoma login"
}

// command is a hitokoma command for the hub whose data is in dataDir, as the owner would
// type it: a folder that isn't the usual one is named, so the command acts on this hub
// and not on another. The path is given as it is (Go's own quoting would double a Windows
// path's backslashes).
func command(dataDir, name string) string { return commandOf(program(), dataDir, name) }

// commandOf is command for a program named line.
func commandOf(line, dataDir, name string) string {
	if name != "" {
		line += " " + name
	}
	if usual, err := config.ResolveDataDir(""); err != nil || usual != dataDir {
		line += ` -data-dir "` + dataDir + `"`
	}
	return line
}

// program is how a command names this program. A variable, so tests name it as installed.
var program = ownName

// ownName is "hitokoma" when that's the program PATH finds, and otherwise this program's
// own path: a command copied from a hub started out of a checkout (bin/hitokoma), or from
// one PATH doesn't lead to, then runs this program and not another or none. An assistant
// starts `hitokoma mcp` itself and fails outright when PATH doesn't find it. One that npm
// put there for now is named as npx runs it: it may be gone from its path tomorrow.
func ownName() string {
	path, err := self()
	if err != nil {
		return "hitokoma"
	}
	if passing(path) {
		return npxLine()
	}
	if found, err := exec.LookPath("hitokoma"); err == nil && (samePath(found, path) || npmLauncher(found, path)) {
		return "hitokoma"
	}
	return quoted(path)
}

// quoted is a path as a shell takes it.
func quoted(path string) string {
	if strings.ContainsAny(path, " \t'\"&;|()<>*?!#~") {
		return `"` + path + `"`
	}
	return path
}

// samePath reports whether two paths lead to the same file, through links.
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ra, rb)
	}
	return ra == rb
}

// isTerminal reports whether w is a terminal a person is reading.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && isConsole(f)
}
