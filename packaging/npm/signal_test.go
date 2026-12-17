//go:build !windows

package main

import (
	"context"
	"net/http"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/local"
)

// answers says whether the hub of a data folder serves requests.
func answers(t *testing.T, dir string) bool {
	t.Helper()
	hub, err := local.Read(dir)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hub.URL+"/healthz", nil)
	if err != nil {
		return false
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// A client that ends the launcher with SIGTERM ends the program with it.
func TestEndingTheLauncherEndsTheProgram(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the program")
	}
	out, host := madeHere(t)
	install(t, out, host)
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "node", filepath.Join(out, "hitokoma", "bin", "hitokoma.js"), //nolint:gosec // the launcher just made
		"serve", "-no-open", "-addr", "127.0.0.1:0", "-data-dir", dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	t.Cleanup(func() {
		if pid != 0 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	// Until it answers, so that it's told to stop as a running hub, not in the middle of starting.
	up := false
	for until := time.Now().Add(20 * time.Second); !up && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		pid, _ = local.ReadPID(dir)
		up = pid != 0 && answers(t, dir)
	}
	if !up || pid == cmd.Process.Pid {
		t.Fatalf("the program didn't start: process %d, answers %t", pid, up)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("a hub asked to stop ends well: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the launcher is still running")
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("the launcher ended, and the program, process %d, is still running", pid)
	}
}
