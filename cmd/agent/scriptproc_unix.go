//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts the script in a process group of its own, so that a
// signal to the group reaches everything the shell started in the background
// that did not leave the group. Killing only the shell would leave those
// running, holding the output open, so a run would last until they exited.
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killProcessGroup kills the group the script was started in.
func killProcessGroup(pid int) error {
	return syscall.Kill(-pid, syscall.SIGKILL)
}
