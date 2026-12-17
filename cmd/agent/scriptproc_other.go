//go:build !windows && !linux

package main

import (
	"os"
	"os/exec"
)

// currentScriptLimits returns defaults usable by setrlimit fallback on
// non-Linux Unix systems (macOS, BSD).
func currentScriptLimits() scriptLimits {
	return scriptLimitsWith(defaultScriptLimits(defaultMaxScriptProcessesWindows), os.Getenv)
}

// groupContainment ends the script's whole process group when its context ends,
// and on release for strict (sandboxed) runs so no orphan survives.
type groupContainment struct {
	strict bool
	pid    int
}

func (g *groupContainment) attach(p *os.Process) error {
	if p != nil {
		g.pid = p.Pid
	}
	return nil
}

func (g *groupContainment) release() {
	if g.strict && g.pid > 0 {
		_ = killProcessGroup(g.pid)
	}
}

func (*groupContainment) resourceBounded() bool { return false }

// containScriptWith puts the script in its own process group and kills the
// group when the run's context ends (a timeout or an operator's cancel).
func containScriptWith(cmd *exec.Cmd, _ scriptLimits, strict bool) (containment, error) {
	logLimitsUnavailable("this operating system has no per-process-tree cgroup limits; using process group and rlimits")
	setProcessGroup(cmd)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return killProcessGroup(cmd.Process.Pid)
	}
	return &groupContainment{strict: strict}, nil
}
