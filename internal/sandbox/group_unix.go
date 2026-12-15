//go:build !windows

package sandbox

import (
	"os/exec"
	"syscall"
)

// ownGroup also leaves the caller's session, so the command has no terminal to
// type into, and so cannot queue a line for the user's shell to run.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

// killGroup stops what the command left running in its group. See Box.Close for
// what left the group.
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func canSignal(pid int) bool { return syscall.Kill(pid, 0) == nil }
