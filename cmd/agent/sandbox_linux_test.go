//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/protocol"
)

func TestSandboxedLinuxNoNewPrivsIsolatedTempAndSanitizedEnv(t *testing.T) {
	t.Setenv("RMM_ENROLL_TOKEN", "canary-enroll-secret-999")
	t.Setenv("RMM_AGENT_TOKEN", "canary-agent-secret-999")
	t.Setenv("RMM_UPDATE_PUBLIC_KEY", "canary-update-pub-999")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	script := `set -eu
nnp=$(awk '/^NoNewPrivs:/ {print $2}' /proc/self/status)
echo "NNP=$nnp"
echo "TMPDIR=$TMPDIR"
echo "HOME=$HOME"
echo "ENROLL=${RMM_ENROLL_TOKEN:-unset}"
echo "AGENT=${RMM_AGENT_TOKEN:-unset}"
echo "PARAM=${OPENRMM_PARAM_GREETING:-unset}"
echo "VAR=${CUSTOM_VAR:-unset}"
touch "$TMPDIR/work.txt"
test -f "$TMPDIR/work.txt"
echo "WRITE_OK=1"
`
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell:  "sh",
		Script: script,
		Mode:   protocol.ExecSandboxed,
		Env:    []string{"OPENRMM_PARAM_GREETING=hello", "CUSTOM_VAR=world"},
	})
	if code != 0 {
		t.Fatalf("sandboxed script failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	vals := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			vals[k] = v
		}
	}
	if vals["NNP"] != "1" {
		t.Errorf("NoNewPrivs=%q, want 1 (stdout=%q)", vals["NNP"], stdout)
	}
	if vals["ENROLL"] != "unset" || vals["AGENT"] != "unset" {
		t.Errorf("agent RMM_* secrets leaked into sandboxed worker env: %+v", vals)
	}
	if vals["PARAM"] != "hello" || vals["VAR"] != "world" {
		t.Errorf("allowed script param/var did not reach sandboxed worker: %+v", vals)
	}
	if vals["WRITE_OK"] != "1" {
		t.Errorf("sandboxed worker could not write to its own isolated TMPDIR: %+v", vals)
	}
	jobTmp := vals["TMPDIR"]
	if jobTmp == "" || jobTmp == "/tmp" || jobTmp != vals["HOME"] {
		t.Errorf("expected isolated per-job TMPDIR==HOME, got TMPDIR=%q HOME=%q", jobTmp, vals["HOME"])
	}
	// Per-job temporary directory must be cleaned up after exit.
	if _, err := os.Stat(jobTmp); !os.IsNotExist(err) {
		t.Errorf("isolated job temp dir %q still exists after script exit (err=%v)", jobTmp, err)
	}
}

func TestSandboxedLinuxOrphanKilledVsElevatedControl(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Security regression: a sandboxed script that leaves an orphan background
	// process behind must have it killed on exit.
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell:  "sh",
		Script: `sleep 60 </dev/null >/dev/null 2>&1 & echo $!; exit 0`,
		Mode:   protocol.ExecSandboxed,
	})
	if code != 0 {
		t.Fatalf("sandboxed orphan script failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(stdout))
	if err != nil || pid <= 0 {
		t.Fatalf("unexpected child pid %q: %v", stdout, err)
	}
	// Give kernel a brief moment to reap the SIGKILLed orphan.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Fatalf("orphan pid %d survived sandboxed script exit", pid)
	}

	// Legitimate control: an elevated script's intentional background helper
	// survives normal exit (reaped only on timeout/cancel/agent death).
	code, stdout, stderr = runScriptSpec(ctx, scriptSpec{
		Shell:  "sh",
		Script: `sleep 60 </dev/null >/dev/null 2>&1 & echo $!; exit 0`,
		Mode:   protocol.ExecElevated,
	})
	if code != 0 {
		t.Fatalf("elevated control script failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	elevPID, err := strconv.Atoi(strings.TrimSpace(stdout))
	if err != nil || elevPID <= 0 {
		t.Fatalf("unexpected elevated pid %q: %v", stdout, err)
	}
	defer func() { _ = syscall.Kill(elevPID, syscall.SIGKILL) }()
	if err := syscall.Kill(elevPID, 0); err != nil {
		t.Fatalf("elevated control helper pid %d did not survive normal exit: %v", elevPID, err)
	}
}

func TestSandboxedLinuxNetworkNoneFailClosedAndRootIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if os.Geteuid() != 0 {
		// Non-root cannot unshare CLONE_NEWNET: must fail closed rather than
		// silently running with full host networking.
		code, _, stderr := runScriptSpec(ctx, scriptSpec{
			Shell:   "sh",
			Script:  "echo should-not-run",
			Mode:    protocol.ExecSandboxed,
			Network: protocol.SandboxNetworkNone,
		})
		if code == 0 {
			t.Fatalf("network=none succeeded without root (expected fail-closed)")
		}
		if !strings.Contains(strings.ToLower(stderr), "root") && !strings.Contains(strings.ToLower(stderr), "network") {
			t.Errorf("unexpected non-root network=none error: %q", stderr)
		}
		return
	}

	// Root-gated integration test: verifies UID drop, statedir 0700 denial, and
	// CLONE_NEWNET network isolation end-to-end.
	stateDir := filepath.Join(t.TempDir(), "rmm-agent")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(stateDir, "state.json")
	if err := os.WriteFile(secretFile, []byte(`{"token":"secret-agent-token"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	hardenStateDir(stateDir)

	script := `set -u
echo "UID=$(id -u)"
if cat "` + secretFile + `" >/dev/null 2>&1; then
  echo "STATEDIR=READABLE"
else
  echo "STATEDIR=DENIED"
fi
ifaces=$(ls /sys/class/net 2>/dev/null | tr '\n' ',' || true)
echo "IFACES=$ifaces"
`
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell:   "sh",
		Script:  script,
		Mode:    protocol.ExecSandboxed,
		Network: protocol.SandboxNetworkNone,
	})
	if code != 0 {
		t.Fatalf("root sandboxed run failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if strings.Contains(stdout, "UID=0\n") {
		t.Errorf("sandboxed worker ran as uid 0: %q", stdout)
	}
	if !strings.Contains(stdout, "STATEDIR=DENIED") {
		t.Errorf("sandboxed worker read protected statedir: %q", stdout)
	}
	if !strings.Contains(stdout, "IFACES=lo,") && !strings.Contains(stdout, "IFACES=lo\n") {
		t.Errorf("expected loopback-only netns, got: %q", stdout)
	}
}
