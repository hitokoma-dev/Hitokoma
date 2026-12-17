//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/local"
)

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
	for until := time.Now().Add(20 * time.Second); pid == 0 && time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		pid, _ = local.ReadPID(dir)
	}
	if pid == 0 || pid == cmd.Process.Pid {
		t.Fatalf("the program didn't start: process %d", pid)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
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
