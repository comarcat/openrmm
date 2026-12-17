//go:build linux

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// On Linux a script runs in a cgroup v2 of its own, created for the run and
// entered at birth (clone3 with CLONE_INTO_CGROUP, so not even the script's
// first instruction runs outside it). The cgroup carries the process and
// memory caps, and ending the run empties it with a single write (cgroup.kill)
// however the script moved its children around: a process group or a session
// of their own do not take them out of the cgroup.
//
// The job cgroups live under a directory of the agent's own, next to the ones
// systemd manages, which holds no process itself. That is what lets the
// controllers be enabled for the jobs under it: a cgroup with processes of its
// own cannot hand controllers to its children, and the agent's service cgroup
// has the agent in it. The agent enables only controllers its parent already
// offers and never changes anything above that directory.
//
// A host that cannot do this (cgroup v1, a kernel before 5.7 where clone3 has
// no CLONE_INTO_CGROUP, a read-only /sys/fs/cgroup in a container) still gets
// the process group, and logs once that the limits are not in force.

const (
	cgroup2SuperMagic = 0x63677270
	scriptCgroupName  = "openrmm-scripts"
	jobCgroupPrefix   = "job-"
)

// cgroupHost is the cgroup v2 hierarchy the job cgroups are created in.
type cgroupHost struct {
	root string

	once   sync.Once
	base   string // where the jobs live; "" when this host cannot offer it
	why    string // when base is empty, the reason
	pids   bool   // the pids controller is usable for jobs
	memory bool   // the memory controller is usable for jobs
	mu     sync.Mutex
	active map[string]bool // job directories of runs in progress
}

var scriptCgroups = &cgroupHost{root: "/sys/fs/cgroup"}

func currentScriptLimits() scriptLimits {
	return scriptLimitsWith(defaultScriptLimits(defaultMaxScriptTasksLinux), os.Getenv)
}

func containScriptWith(cmd *exec.Cmd, limits scriptLimits, strict bool) (containment, error) {
	return scriptCgroups.contain(cmd, limits, strict)
}

// ready sets the host up once and reports where jobs go, or why nowhere.
func (h *cgroupHost) ready() (string, string) {
	h.once.Do(func() { h.base, h.why = h.setup() })
	return h.base, h.why
}

func (h *cgroupHost) setup() (string, string) {
	var st unix.Statfs_t
	if err := unix.Statfs(h.root, &st); err != nil {
		return "", fmt.Sprintf("cannot read %s: %v", h.root, err)
	}
	if int64(st.Type) != cgroup2SuperMagic {
		return "", "cgroup v2 is not mounted"
	}
	if !kernelAtLeast(5, 7) {
		return "", "the kernel is older than 5.7"
	}
	base := filepath.Join(h.root, scriptCgroupName)
	if err := os.Mkdir(base, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Sprintf("cannot create %s: %v", base, err)
	}
	offered, err := os.ReadFile(filepath.Join(base, "cgroup.controllers"))
	if err != nil {
		return "", fmt.Sprintf("cannot read the controllers of %s: %v", base, err)
	}
	var enable []string
	for _, name := range strings.Fields(string(offered)) {
		switch name {
		case "pids":
			h.pids = true
			enable = append(enable, "+pids")
		case "memory":
			h.memory = true
			enable = append(enable, "+memory")
		}
	}
	if len(enable) > 0 {
		if err := os.WriteFile(filepath.Join(base, "cgroup.subtree_control"), []byte(strings.Join(enable, " ")), 0o644); err != nil {
			h.pids, h.memory = false, false
			return "", fmt.Sprintf("cannot enable controllers in %s: %v", base, err)
		}
	}
	h.active = map[string]bool{}
	return base, ""
}

// contain prepares cmd to start inside a cgroup of its own. When the host
// cannot offer cgroup v2 it falls back to the process group (and, for
// sandboxed runs, setrlimit in the worker helper). If the host DOES offer
// cgroup v2 and creating the job cgroup fails for a strict (sandboxed) run,
// this fails closed rather than silently running unbounded.
func (h *cgroupHost) contain(cmd *exec.Cmd, limits scriptLimits, strict bool) (containment, error) {
	setProcessGroup(cmd)
	killGroup := func() error {
		if cmd.Process == nil {
			return nil
		}
		return killProcessGroup(cmd.Process.Pid)
	}
	cmd.Cancel = killGroup
	base, why := h.ready()
	if base == "" {
		logLimitsUnavailable(why)
		return &linuxGroupContainment{strict: strict}, nil
	}
	dir, dirFile, err := h.newJob(base, limits)
	if err != nil {
		if strict {
			return nil, fmt.Errorf("cgroup containment unavailable: %w", err)
		}
		logLimitsUnavailable(err.Error())
		return &linuxGroupContainment{strict: false}, nil
	}
	cmd.SysProcAttr.UseCgroupFD = true
	cmd.SysProcAttr.CgroupFD = int(dirFile.Fd())
	cmd.Cancel = func() error {
		killCgroup(dir)
		return killGroup()
	}
	return &cgroupContainment{host: h, dir: dir, dirFile: dirFile, strict: strict}, nil
}

// linuxGroupContainment is the process-group fallback used when cgroup v2 is
// unavailable (for example, on an unprivileged test host). For strict
// (sandboxed) runs it still kills the whole process group on exit so no orphan
// survives.
type linuxGroupContainment struct {
	strict bool
	pid    int
}

func (g *linuxGroupContainment) attach(p *os.Process) error {
	if p != nil {
		g.pid = p.Pid
	}
	return nil
}

func (g *linuxGroupContainment) release() {
	if g.strict && g.pid > 0 {
		_ = killProcessGroup(g.pid)
	}
}

func (*linuxGroupContainment) resourceBounded() bool { return false }

// newJob creates the cgroup of one run with its limits and opens it.
func (h *cgroupHost) newJob(base string, limits scriptLimits) (string, *os.File, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sweepLocked(base)
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", nil, err
	}
	dir := filepath.Join(base, jobCgroupPrefix+hex.EncodeToString(suffix[:]))
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", nil, fmt.Errorf("cannot create a cgroup for the script: %w", err)
	}
	write := func(name, value string) error {
		return os.WriteFile(filepath.Join(dir, name), []byte(value), 0o644)
	}
	var err error
	if limits.MaxProcesses > 0 && h.pids {
		err = write("pids.max", strconv.Itoa(limits.MaxProcesses))
	}
	if err == nil && limits.MaxMemoryBytes > 0 && h.memory {
		err = write("memory.max", strconv.FormatUint(limits.MaxMemoryBytes, 10))
		// Past the ceiling the kernel stops the whole group, not one process of
		// it: a script left with half its processes is worse than one stopped.
		// Kernels without the file just kill the biggest process.
		_ = write("memory.oom.group", "1")
		// The ceiling counts swap too. Without this a script past it is not
		// stopped: its pages are pushed to swap and the host thrashes instead,
		// which is the harm the ceiling exists to prevent.
		_ = write("memory.swap.max", "0")
	}
	if err != nil {
		_ = os.Remove(dir)
		return "", nil, fmt.Errorf("cannot set the script's limits: %w", err)
	}
	f, err := os.Open(dir)
	if err != nil {
		_ = os.Remove(dir)
		return "", nil, err
	}
	h.active[dir] = true
	return dir, f, nil
}

// sweepLocked removes the job cgroups of earlier runs that are empty now: a
// script that left a process behind kept its cgroup, and it can go once that
// process has. Removing a cgroup that still has processes fails, harmlessly.
func (h *cgroupHost) sweepLocked(base string) {
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range entries {
		dir := filepath.Join(base, e.Name())
		if e.IsDir() && strings.HasPrefix(e.Name(), jobCgroupPrefix) && !h.active[dir] {
			_ = os.Remove(dir)
		}
	}
}

// cgroupContainment is one run's cgroup.
type cgroupContainment struct {
	host    *cgroupHost
	dir     string
	dirFile *os.File
	strict  bool
	pid     int
}

// attach records the process pid for fallback group cleanup; the process was
// born directly in the cgroup via CgroupFD.
func (c *cgroupContainment) attach(p *os.Process) error {
	if p != nil {
		c.pid = p.Pid
	}
	return nil
}

func (c *cgroupContainment) resourceBounded() bool { return c.host.pids && c.host.memory }

// release closes the cgroup and removes it when nothing is left in it.
// Elevated scripts may leave intentional helpers behind on normal exit; for
// strict (sandboxed) runs, every remaining process in the cgroup is killed on
// exit so a sandboxed script can never leave orphan background processes.
func (c *cgroupContainment) release() {
	if c.strict {
		killCgroup(c.dir)
		if c.pid > 0 {
			_ = killProcessGroup(c.pid)
		}
	}
	_ = c.dirFile.Close()
	c.host.mu.Lock()
	delete(c.host.active, c.dir)
	c.host.mu.Unlock()
	_ = os.Remove(c.dir)
}

// killCgroup kills every process in the cgroup.
func killCgroup(dir string) {
	if err := os.WriteFile(filepath.Join(dir, "cgroup.kill"), []byte("1"), 0o644); err == nil {
		return
	}
	// A kernel before 5.14 has no cgroup.kill: signal the members until none
	// is left. A process that forks while we read is caught by the next pass.
	for range 50 {
		raw, err := os.ReadFile(filepath.Join(dir, "cgroup.procs"))
		pids := strings.Fields(string(raw))
		if err != nil || len(pids) == 0 {
			return
		}
		for _, field := range pids {
			if pid, err := strconv.Atoi(field); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// kernelAtLeast reports whether the running kernel is at least major.minor.
func kernelAtLeast(major, minor int) bool {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return false
	}
	return releaseAtLeast(unix.ByteSliceToString(u.Release[:]), major, minor)
}

func releaseAtLeast(release string, major, minor int) bool {
	parts := strings.SplitN(release, ".", 3)
	if len(parts) < 2 {
		return false
	}
	gotMajor, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	end := 0
	for end < len(parts[1]) && parts[1][end] >= '0' && parts[1][end] <= '9' {
		end++
	}
	gotMinor, err := strconv.Atoi(parts[1][:end])
	if err != nil {
		return false
	}
	return gotMajor > major || (gotMajor == major && gotMinor >= minor)
}
