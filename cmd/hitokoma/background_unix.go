//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// terminalPath is the terminal a person is at, whatever stdin is: in `curl … | sh`, stdin
// is the script.
const terminalPath = "/dev/tty"

// detach starts a command in a session of its own, so closing the terminal, or Ctrl+C in
// it, doesn't reach it.
func detach(command func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := command()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}

// terminate asks a hub to stop, as Ctrl+C does.
func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

// isConsole reports whether f is a terminal. The null device is a character device too,
// and nobody reads that.
func isConsole(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err != nil || !os.SameFile(info, null)
}
