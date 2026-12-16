package main

import (
	"os"
	"os/exec"
	"syscall"
)

// terminalPath is the console a person is at, whatever stdin is.
const terminalPath = "CONIN$"

// How Windows starts a program apart from this one (CreateProcess's flags).
const (
	detachedProcess        = 0x00000008 // no console of ours to close with
	createNewProcessGroup  = 0x00000200 // Ctrl+C here isn't Ctrl+C there
	createBreakawayFromJob = 0x01000000 // not ended with the assistant's other programs
)

// detach starts a command so that it outlives this program, its console and the job an
// assistant runs its programs in. A job may forbid leaving it: then the hub runs inside
// the job, and the assistant starts it again next time.
func detach(command func() *exec.Cmd) (*exec.Cmd, error) {
	const apart = detachedProcess | createNewProcessGroup
	cmd := command()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: apart | createBreakawayFromJob}
	if err := cmd.Start(); err == nil {
		return cmd, nil
	}
	cmd = command()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: apart}
	return cmd, cmd.Start()
}

// terminate ends a hub. Windows has no signal to ask with; the database is written so
// that a hub ended at any moment loses nothing it had answered for.
func terminate(p *os.Process) error { return p.Kill() }

// isConsole reports whether f is a console. Windows is asked: os.SameFile can't tell a
// console from the null device there.
func isConsole(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}
