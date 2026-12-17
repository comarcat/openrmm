//go:build !windows && !linux

package main

import (
	"fmt"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

func defaultSandboxUsers() []string {
	if runtime.GOOS == "darwin" {
		return []string{"_openrmm-worker", "nobody"}
	}
	return []string{"openrmm-worker", "nobody"}
}

// applyNoNewPrivs is Linux-specific; on macOS and BSDs privilege separation
// relies on the unprivileged worker UID, cleared supplementary groups,
// filesystem permissions, and macOS TCC boundaries.
func applyNoNewPrivs() error { return nil }

// applyRLimits applies RLIMIT_NPROC on macOS/BSD when requested. RLIMIT_AS is
// not set on macOS because Apple's dyld shared cache reserves multi-gigabyte
// virtual address space even for trivial shells.
func applyRLimits(maxProc, _ uint64) error {
	if maxProc == 0 {
		return nil
	}
	var cur unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NPROC, &cur); err != nil {
		return fmt.Errorf("RLIMIT_NPROC: %w", err)
	}
	lim := clampRlimit(cur.Max, maxProc)
	if err := unix.Setrlimit(unix.RLIMIT_NPROC, &unix.Rlimit{Cur: lim, Max: lim}); err != nil {
		return fmt.Errorf("RLIMIT_NPROC: %w", err)
	}
	return nil
}

// clampRlimit converts want into the platform's Rlimit integer type (uint64 on
// macOS, int64 on FreeBSD), clamping to curMax so lowering a limit never asks
// to exceed the hard ceiling.
func clampRlimit[T ~int64 | ~uint64](curMax T, want uint64) T {
	// Guard against signed overflow on int64 platforms.
	if want > 1<<62 {
		want = 1 << 62
	}
	lim := T(want)
	if curMax > 0 && lim > curMax {
		return curMax
	}
	return lim
}

// applyNetNamespace fails closed on non-Linux Unix systems so a check or job
// requesting network: none never silently runs with full network access.
func applyNetNamespace(*exec.Cmd) error {
	return fmt.Errorf("network: none isolation is only supported on Linux agents (this device runs %s)", runtime.GOOS)
}
