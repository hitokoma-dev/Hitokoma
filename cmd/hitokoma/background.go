package main

// The hub in the background: started by `hitokoma setup` and, when it isn't running, by
// the `hitokoma mcp` an assistant runs. It's this same program, cut loose from whatever
// started it, so closing a terminal or an assistant doesn't take the pages down.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// answers reports whether the hub of this data folder is running: a hub is at its address,
// and takes its key. Another hub there doesn't take it, and another program, such as a
// development server that says yes to every address, isn't shown it.
func answers(dataDir string) bool {
	hub, err := local.Read(dataDir)
	if err != nil || runningVersion(hub.URL) == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hub.URL+"/api/v1/guide", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+hub.Key)
	// Straight to the hub, as hubLink goes: no proxy, and no redirect, sees the key.
	res, err := direct.RoundTrip(req)
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// runningVersion is the version of the hub at an address, or "" when none is there.
func runningVersion(hubURL string) string {
	version, _ := hubVersion(hubURL, 3*time.Second)
	return version
}

// hubVersion asks what answers at hubURL for its health, as runningVersion does. answered
// is false when nothing answered within the time given; version is empty when what
// answered isn't a hub.
func hubVersion(hubURL string, within time.Duration) (version string, answered bool) {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hubURL+"/healthz", nil)
	if err != nil {
		return "", false
	}
	res, err := direct.RoundTrip(req)
	if err != nil {
		return "", false
	}
	defer func() { _ = res.Body.Close() }()
	var said struct{ Status, Version string }
	if json.NewDecoder(io.LimitReader(res.Body, 1<<12)).Decode(&said) != nil || said.Status != "ok" {
		return "", true
	}
	return said.Version, true
}

// listening reports whether anything takes connections at an address such as
// 127.0.0.1:8080.
func listening(addr string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// hostPort is the part of an address a hub listens on: 127.0.0.1:8080 of
// http://127.0.0.1:8080.
func hostPort(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return u.Host
}

// publicElsewhere is the address this hub last started with, when that's one other
// machines reach. Such a hub is started by its owner and never by itself: without its
// -public-url its links would be wrong, and with it a hub nobody asked for would be on
// the internet.
func publicElsewhere(dataDir string) (address string, known bool) {
	last, err := store.LastPublicURL(context.Background(), dataDir)
	if err != nil {
		return "", false
	}
	if u, err := url.Parse(last); err == nil && config.IsLoopback(u.Hostname()) {
		return "", true
	}
	return last, last != ""
}

// defaultAddr is where the hub listens unless it's told otherwise, as config has it.
const defaultAddr = "127.0.0.1:8080"

// startLine is the command that starts this hub by hand, as it was last started. One that
// others reach starts in the background, by setup, which keeps its address.
func startLine(dataDir string) string {
	if public, known := publicElsewhere(dataDir); known && public != "" {
		return command(dataDir, "setup") + " -public-url " + public
	}
	line := command(dataDir, "")
	if hub, err := local.Read(dataDir); err == nil && hostPort(hub.URL) != defaultAddr {
		line += " -addr " + hostPort(hub.URL)
	}
	return line
}

// startHub runs the hub on addr in the background, at the public address if one is given,
// and returns once it answers. Two at once are safe: the hub takes its port before it
// touches anything, so one of them stops, and both callers find the one that runs.
func startHub(dataDir, addr, public string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	logPath := filepath.Join(dataDir, local.LogFile)
	// Emptied at each start and then only warnings, so it stays small. Appending, so two
	// hubs started at once don't write over each other.
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the hub's own folder
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()
	args := []string{"serve", "-no-open", "-addr", addr, "-data-dir", dataDir}
	if public != "" {
		args = append(args, "-public-url", public)
	}
	if os.Getenv("HITOKOMA_LOG_LEVEL") == "" {
		args = append(args, "-log-level", "warn")
	}
	cmd, err := detach(func() *exec.Cmd {
		cmd := exec.CommandContext(context.Background(), self, args...) //nolint:gosec // this program itself
		cmd.Stdout, cmd.Stderr = logFile, logFile
		// Not the folder it was started in, which Windows couldn't delete while the hub runs.
		cmd.Dir = dataDir
		return cmd
	})
	if err != nil {
		return fmt.Errorf("start the hub: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	tick := time.NewTicker(30 * time.Millisecond)
	defer tick.Stop()
	giveUp := time.After(startWithin)
	for {
		select {
		case <-tick.C:
			if answers(dataDir) {
				return nil
			}
		case <-exited:
			// It may have lost the port to a hub started at the same moment, which is
			// still getting ready.
			exited = nil
			giveUp = time.After(3 * time.Second)
			if !listening(addr) {
				return fmt.Errorf("the hub stopped as it started: %s", lastError(logPath))
			}
		case <-giveUp:
			if exited == nil {
				return errPortTaken
			}
			return fmt.Errorf("the hub didn't answer in %s; its log is %s", startWithin, logPath)
		}
	}
}

var errPortTaken = errors.New("another program is using that address")

// lastError is the last error in a background hub's log: one JSON object on each line.
func lastError(logPath string) string {
	last := "see " + logPath
	f, err := os.Open(logPath) //nolint:gosec // the hub's own log
	if err != nil {
		return last
	}
	defer func() { _ = f.Close() }()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var line struct{ Err string }
		if json.Unmarshal(lines.Bytes(), &line) == nil && line.Err != "" {
			last = line.Err
		}
	}
	return last
}

// stopHub ends the running hub of this data folder and returns once it's gone.
func stopHub(dataDir string) error {
	pid, err := local.ReadPID(dataDir)
	if err != nil {
		return errors.New("it was started by an older hitokoma: stop it where it runs, with Ctrl+C")
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := terminate(p); err != nil {
		return err
	}
	for until := time.Now().Add(startWithin); time.Now().Before(until); time.Sleep(30 * time.Millisecond) {
		if !answers(dataDir) {
			local.RemovePID(dataDir, pid) // ended outright, as on Windows, it left the file
			return nil
		}
	}
	return fmt.Errorf("process %d is still running", pid)
}

func stop(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, "Usage: hitokoma stop [flags]\n\nStops the hub. Its pages and share links are down until it runs again.\n\nFlags:\n")
		fs.PrintDefaults()
	}
	dataDir := config.DataDirFlag(fs, os.Getenv)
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
	if !answers(dir) {
		_, _ = fmt.Fprintln(stdout, "The hub isn't running.")
		return 0
	}
	if err := stopHub(dir); err != nil {
		_, _ = fmt.Fprintf(stderr, "The hub is still running: %v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Stopped. To start it again, run: %s\n", startLine(dir))
	if public, known := publicElsewhere(dir); known && public == "" {
		_, _ = fmt.Fprintln(stdout, "An assistant connected to it also starts it, the next time you open one.")
	}
	return 0
}
