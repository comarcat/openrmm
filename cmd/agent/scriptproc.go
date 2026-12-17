package main

import (
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/shirou/gopsutil/v3/mem"
)

// Every script the agent starts, in either execution mode, runs inside a
// container the operating system enforces (RFC #349, docs/05-agent-protocol.md):
//
//   - a cap on how many processes the script and its descendants may have at
//     once, so a fork bomb stops at the cap instead of at the machine;
//   - a cap on the memory they may use together, so a leak or a runaway
//     allocation cannot take the host down with it;
//   - the whole tree dies when the run ends by timeout or by an operator's
//     cancel, however the script arranged its children (a new session, a new
//     process group, a double fork), and when the agent itself goes away on
//     Windows.
//
// What a script leaves running after it exits on its own is not touched: an
// installer that starts a detached helper and returns has always worked, and
// the limits keep applying to whatever remains.
//
// The mechanism differs by system: a Job Object on Windows; a cgroup v2 and a
// process group on Linux; a process group on other Unix systems, which have
// no per-tree limits to offer. Where a mechanism is missing the script still
// runs, and the agent logs once that the limits are not in force, because
// refusing every script on a host that cannot bound them would stop the
// management the agent exists to provide.

// scriptLimits are the ceilings one script run is held to. Zero means no limit.
type scriptLimits struct {
	// MaxProcesses is the most processes (on Linux, tasks, which include
	// threads) the script and everything it starts may have at the same time.
	MaxProcesses int
	// MaxMemoryBytes is the most memory they may use together.
	MaxMemoryBytes uint64
}

const (
	mib = 1 << 20

	// scriptMemoryPercent is the share of the machine's memory a script run may
	// use, and minScriptMemory the least ceiling for a small machine. The aim
	// is to keep the operating system and the agent alive, not to budget
	// legitimate work: an installer or a database job may need a great deal.
	scriptMemoryPercent  = 75
	minScriptMemoryBytes = 512 * mib

	// Defaults for the process cap. Windows counts processes, Linux counts
	// tasks (a thread is one), so its ceiling is higher.
	defaultMaxScriptProcessesWindows = 1024
	defaultMaxScriptTasksLinux       = 4096

	envScriptMaxProcesses = "RMM_SCRIPT_MAX_PROCESSES"
	envScriptMaxMemoryMB  = "RMM_SCRIPT_MAX_MEMORY_MB"
)

// totalMemoryBytes reads the machine's physical memory; replaceable in tests.
var totalMemoryBytes = func() uint64 {
	if v, err := mem.VirtualMemory(); err == nil {
		return v.Total
	}
	return 0
}

// defaultScriptLimits are the limits of a machine that sets none itself.
func defaultScriptLimits(processCap int) scriptLimits {
	limits := scriptLimits{MaxProcesses: processCap}
	if total := totalMemoryBytes(); total > 0 {
		limits.MaxMemoryBytes = max(total/100*scriptMemoryPercent, minScriptMemoryBytes)
		// A machine smaller than the floor gets no memory ceiling: a cap above
		// the whole of its memory bounds nothing.
		if limits.MaxMemoryBytes >= total {
			limits.MaxMemoryBytes = 0
		}
	}
	return limits
}

// scriptLimitsWith applies an operator's overrides, read from the agent's
// environment, to limits. An unset variable keeps the default, 0 removes the
// limit, and a value that is not a whole non-negative number is ignored (and
// logged), so a typo never silently removes a protection.
func scriptLimitsWith(limits scriptLimits, getenv func(string) string) scriptLimits {
	if raw := strings.TrimSpace(getenv(envScriptMaxProcesses)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			limits.MaxProcesses = n
		} else {
			log.Printf("ignoring %s=%q: not a whole number of processes", envScriptMaxProcesses, raw)
		}
	}
	if raw := strings.TrimSpace(getenv(envScriptMaxMemoryMB)); raw != "" {
		if n, err := strconv.ParseUint(raw, 10, 32); err == nil {
			limits.MaxMemoryBytes = n * mib
		} else {
			log.Printf("ignoring %s=%q: not a whole number of megabytes", envScriptMaxMemoryMB, raw)
		}
	}
	return limits
}

// containment bounds one script run and everything the script starts.
type containment interface {
	// attach places the started process, and from then on what it starts,
	// under the limits. It is called once, right after the process exists, and
	// before the script can have run anything on Windows (the process is
	// created suspended and resumed here). An error means the process could not
	// be contained or released to run, and the caller stops it.
	attach(p *os.Process) error
	// release frees what the run held. Processes the script left running after
	// it exited are not killed.
	release()
	// resourceBounded reports whether kernel-level per-tree process and memory
	// limits (cgroup v2 or Windows Job Object) are active for this run.
	resourceBounded() bool
}

// noContainment is a run with nothing to hold it: a system without a
// mechanism, or one that failed to set it up.
type noContainment struct{}

func (noContainment) attach(*os.Process) error { return nil }
func (noContainment) release()                 {}
func (noContainment) resourceBounded() bool    { return false }

// containScript prepares cmd, before it starts, to run inside the limits of
// this machine. When strict is true (sandboxed scripts), failing to attach
// available containment fails closed instead of running unbounded.
func containScript(cmd *exec.Cmd, strict bool) (containment, error) {
	return containScriptWith(cmd, currentScriptLimits(), strict)
}

// limitsUnavailable logs, once per agent run, that a script ran without the
// limits this machine could not provide.
var limitsUnavailable sync.Once

func logLimitsUnavailable(reason string) {
	limitsUnavailable.Do(func() {
		log.Printf("script resource limits are not in force on this machine: %s (scripts still run, and a timeout still ends the whole process group)", reason)
	})
}
