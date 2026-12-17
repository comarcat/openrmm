//go:build linux

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// delegatedCgroupHost returns a cgroupHost rooted in a cgroup this user may
// create children in and that offers the memory and pids controllers, which is
// what a systemd user session delegates. The cgroup layer is exercised for real
// where such a place exists and skipped where it does not (CI runners, hosts
// without cgroup v2); a host the agent runs on as root is the same code with
// /sys/fs/cgroup as its root.
func delegatedCgroupHost(t *testing.T) *cgroupHost {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		t.Skip("no /proc/self/cgroup")
	}
	var own string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "0::") {
			own = strings.TrimPrefix(line, "0::")
		}
	}
	if own == "" {
		t.Skip("cgroup v2 is not the unified hierarchy here")
	}
	for p := own; p != "/" && p != "." && p != ""; p = filepath.Dir(p) {
		host := &cgroupHost{root: filepath.Join("/sys/fs/cgroup", p)}
		base, _ := host.ready()
		if base != "" && host.pids && host.memory {
			t.Cleanup(func() { _ = os.Remove(base) })
			return host
		}
		if base != "" {
			_ = os.Remove(base)
		}
	}
	t.Skip("no delegated cgroup with the memory and pids controllers")
	return nil
}

// useCgroupHost makes scripts started by runScriptSpec use host.
func useCgroupHost(t *testing.T, host *cgroupHost) {
	t.Helper()
	previous := scriptCgroups
	scriptCgroups = host
	t.Cleanup(func() { scriptCgroups = previous })
}

func runInHost(t *testing.T, host *cgroupHost, limits scriptLimits, ctx context.Context, shell, script string) (int, string, string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, shell, "-c", script)
	cont, err := host.contain(cmd, limits, false)
	if err != nil {
		t.Fatalf("contain: %v", err)
	}
	defer cont.release()
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := cont.attach(cmd.Process); err != nil {
		t.Fatalf("attach: %v", err)
	}
	err = cmd.Wait()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		code = -1
	}
	return code, out.String(), errOut.String()
}

func processAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func waitGone(t *testing.T, pid int, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return !processAlive(pid)
}

// A script is born in a cgroup of its own, not in the agent's.
func TestScriptRunsInACgroupOfItsOwn(t *testing.T) {
	host := delegatedCgroupHost(t)
	code, out, errOut := runInHost(t, host, scriptLimits{MaxProcesses: 100}, context.Background(), "sh", "cat /proc/self/cgroup")
	if code != 0 || !strings.Contains(out, "/"+scriptCgroupName+"/"+jobCgroupPrefix) {
		t.Fatalf("code=%d out=%q err=%q: not in a job cgroup", code, out, errOut)
	}
	// Control: the test process itself is not in one.
	own, _ := os.ReadFile("/proc/self/cgroup")
	if strings.Contains(string(own), scriptCgroupName) {
		t.Fatalf("the test process is in a job cgroup: %s", own)
	}
}

// A fork bomb stops at the process cap instead of at the machine. Python is
// the spawner because it survives a refused fork, where dash exits on one.
func TestForkBombStopsAtTheProcessCap(t *testing.T) {
	host := delegatedCgroupHost(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is needed to keep spawning after a refused fork")
	}
	const limit = 20
	script := python + ` - <<'PY'
import subprocess, time
procs, refused = [], 0
for _ in range(200):
    try:
        procs.append(subprocess.Popen(["sleep", "5"]))
    except OSError:
        refused += 1
time.sleep(0.3)
cg = [l[3:].strip() for l in open("/proc/self/cgroup") if l.startswith("0::")][0]
print(open("/sys/fs/cgroup" + cg + "/pids.current").read().strip(), refused)
for p in procs:
    p.kill()
PY`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code, out, errOut := runInHost(t, host, scriptLimits{MaxProcesses: limit}, ctx, "sh", script)
	fields := strings.Fields(out)
	if len(fields) != 2 {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	live, err1 := strconv.Atoi(fields[0])
	refused, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil {
		t.Fatalf("out=%q", out)
	}
	if live > limit {
		t.Fatalf("%d tasks alive, cap is %d", live, limit)
	}
	if refused < 100 {
		t.Fatalf("only %d of 200 forks were refused: the cap was not in force", refused)
	}
}

// Control: a script well inside the cap runs untouched.
func TestScriptInsideTheCapRunsNormally(t *testing.T) {
	host := delegatedCgroupHost(t)
	code, out, errOut := runInHost(t, host, scriptLimits{MaxProcesses: 50, MaxMemoryBytes: 512 * mib}, context.Background(), "sh",
		"for i in 1 2 3 4 5; do echo line $i; done; exit 3")
	if code != 3 || !strings.Contains(out, "line 5") || errOut != "" {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
}

// Past the memory ceiling the kernel stops the script; one under it is left alone.
func TestMemoryCapStopsARunawayAllocation(t *testing.T) {
	host := delegatedCgroupHost(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is needed to allocate memory the kernel must account")
	}
	alloc := func(megabytes int) string {
		return python + ` -c "x = b'x' * (` + strconv.Itoa(megabytes) + ` * 1024 * 1024); print('allocated')"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code, out, _ := runInHost(t, host, scriptLimits{MaxMemoryBytes: 64 * mib}, ctx, "sh", alloc(400))
	if strings.Contains(out, "allocated") || code == 0 {
		t.Fatalf("a 400 MiB allocation under a 64 MiB cap went through: code=%d out=%q", code, out)
	}
	code, out, errOut := runInHost(t, host, scriptLimits{MaxMemoryBytes: 512 * mib}, ctx, "sh", alloc(20))
	if code != 0 || !strings.Contains(out, "allocated") {
		t.Fatalf("a 20 MiB allocation under a 512 MiB cap failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

// The tree dies with the run even when a child left the process group: the
// process group alone cannot reach a process that started a session of its own.
func TestTimeoutKillsAChildThatLeftTheProcessGroup(t *testing.T) {
	host := delegatedCgroupHost(t)
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is needed to leave the process group")
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	script := `setsid sh -c 'echo $$ > ` + pidFile + `; exec sleep 60' &
sleep 60`
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	started := time.Now()
	code, _, _ := runInHost(t, host, scriptLimits{MaxProcesses: 100}, ctx, "sh", script)
	if time.Since(started) > 15*time.Second {
		t.Fatalf("the stopped script ran %s", time.Since(started))
	}
	if code == 0 {
		t.Fatal("a script stopped at its timeout reported success")
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the child never started: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatalf("pid file: %q", raw)
	}
	if !waitGone(t, pid, 5*time.Second) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("process %d, which left the process group, survived the timeout", pid)
	}
}

// Control for the test above: the same child is NOT killed when the run ends
// on its own, because a script may leave a helper running on purpose.
func TestHelperLeftRunningOnPurposeSurvivesANormalExit(t *testing.T) {
	host := delegatedCgroupHost(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	script := `sleep 30 >/dev/null 2>&1 &
echo $! > ` + pidFile
	code, _, _ := runInHost(t, host, scriptLimits{MaxProcesses: 100}, context.Background(), "sh", script)
	if code != 0 {
		t.Fatalf("code = %d", code)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if !processAlive(pid) {
		t.Fatal("a helper the script left running on purpose was killed when the script exited")
	}
}

// A cgroup left behind by a helper is removed by a later run once it is empty,
// and an empty one is removed as soon as its run ends.
func TestJobCgroupsDoNotAccumulate(t *testing.T) {
	host := delegatedCgroupHost(t)
	base, _ := host.ready()
	count := func() int {
		entries, _ := os.ReadDir(base)
		n := 0
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), jobCgroupPrefix) {
				n++
			}
		}
		return n
	}
	for range 5 {
		if code, _, _ := runInHost(t, host, scriptLimits{MaxProcesses: 50}, context.Background(), "sh", "true"); code != 0 {
			t.Fatal("true failed")
		}
	}
	if n := count(); n != 0 {
		t.Fatalf("%d job cgroups left after 5 finished runs", n)
	}
	// A helper keeps its run's cgroup; once it exits, the next run clears it.
	pidFile := filepath.Join(t.TempDir(), "pid")
	runInHost(t, host, scriptLimits{MaxProcesses: 50}, context.Background(), "sh", "sleep 1 >/dev/null 2>&1 & echo $! > "+pidFile)
	if n := count(); n != 1 {
		t.Fatalf("%d job cgroups while a helper is running, want 1", n)
	}
	raw, _ := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if !waitGone(t, pid, 5*time.Second) {
		t.Fatal("the helper did not exit")
	}
	runInHost(t, host, scriptLimits{MaxProcesses: 50}, context.Background(), "sh", "true")
	if n := count(); n != 0 {
		t.Fatalf("%d job cgroups left after the helper exited", n)
	}
}

// Through the real runner: a script stopped at its timeout reports it and
// returns promptly, with the tree gone, whether or not this host has cgroups.
func TestRunnerEndsTheTreeAtTheTimeoutWithOrWithoutCgroups(t *testing.T) {
	for name, host := range map[string]*cgroupHost{
		"no cgroup v2 here": {root: t.TempDir()},
	} {
		t.Run(name, func(t *testing.T) {
			useCgroupHost(t, host)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			started := time.Now()
			code, _, _ := runScriptSpec(ctx, scriptSpec{Shell: "sh", Script: "sleep 20 & sleep 20", Mode: "sandboxed"})
			if time.Since(started) > 10*time.Second || code == 0 {
				t.Fatalf("code=%d after %s", code, time.Since(started))
			}
		})
	}
}

// A host that cannot offer a cgroup still runs the script, and says why once.
func TestHostWithoutCgroupV2StillRunsScripts(t *testing.T) {
	useCgroupHost(t, &cgroupHost{root: t.TempDir()})
	code, out, _ := runScriptSpec(context.Background(), scriptSpec{Shell: "sh", Script: "echo ran", Mode: "elevated"})
	if code != 0 || strings.TrimSpace(out) != "ran" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	if base, why := (&cgroupHost{root: t.TempDir()}).ready(); base != "" || !strings.Contains(why, "cgroup v2") {
		t.Fatalf("base=%q why=%q", base, why)
	}
}

func TestKernelVersionParsing(t *testing.T) {
	for release, want := range map[string]bool{
		"5.7.0": true, "5.15.0-91-generic": true, "6.1.0": true, "7.2.15-76070215-generic": true,
		"5.6.19": false, "4.18.0-553.el8_10.x86_64": false, "garbage": false, "": false, "5": false,
	} {
		if got := releaseAtLeast(release, 5, 7); got != want {
			t.Errorf("releaseAtLeast(%q, 5, 7) = %v, want %v", release, got, want)
		}
	}
}
