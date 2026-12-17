//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func defaultSandboxUsers() []string {
	return []string{"openrmm-worker", "nobody", "daemon"}
}

// applyNoNewPrivs sets PR_SET_NO_NEW_PRIVS on the calling process so neither
// it nor any descendant can regain privileges through setuid/setgid binaries
// (such as sudo/su) or file capabilities.
func applyNoNewPrivs() error {
	return unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
}

// applyRLimits enforces fallback per-process memory (RLIMIT_AS) and per-UID
// process (RLIMIT_NPROC) limits when cgroup v2 is not active on this host.
// Soft and hard limits are clamped to the existing hard limit so a non-root
// process never fails with EPERM while lowering limits.
func applyRLimits(maxProc, maxMem uint64) error {
	if maxProc > 0 {
		if err := lowerRLimit(unix.RLIMIT_NPROC, maxProc); err != nil {
			return fmt.Errorf("RLIMIT_NPROC: %w", err)
		}
	}
	if maxMem > 0 {
		if err := lowerRLimit(unix.RLIMIT_AS, maxMem); err != nil {
			return fmt.Errorf("RLIMIT_AS: %w", err)
		}
	}
	return nil
}

func lowerRLimit(resource int, want uint64) error {
	var cur unix.Rlimit
	if err := unix.Getrlimit(resource, &cur); err != nil {
		return err
	}
	lim := want
	if cur.Max != unix.RLIM_INFINITY && lim > cur.Max {
		lim = cur.Max
	}
	return unix.Setrlimit(resource, &unix.Rlimit{Cur: lim, Max: lim})
}

// applyNetNamespace places a Linux sandboxed script inside a fresh empty
// network namespace (CLONE_NEWNET) when the script declared network: none.
// Fails closed if the agent is not running as root.
func applyNetNamespace(cmd *exec.Cmd) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("network: none isolation requires the Linux agent to run as root with network namespaces")
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Cloneflags |= syscall.CLONE_NEWNET
	return nil
}
