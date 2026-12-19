//go:build !windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/protocol"
)

// Concurrent sandboxed runs must not share a UID: they would read one another's
// environment (where a job's secret script variables are) and temporary
// directory. Each run draws an identity of its own from a range nothing else
// uses, never root, never one an account holds, and gives it back afterwards.

func TestSandboxIdentitiesAreUniqueInRangeAndNeverRoot(t *testing.T) {
	const n = 400
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[uint32]bool{}
	releases := make([]func(), 0, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			acc, release, err := allocateSandboxIdentity()
			if err != nil {
				t.Errorf("allocate: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if acc.uid < sandboxIDMin || acc.uid > sandboxIDMax || acc.uid == 0 || acc.gid != acc.uid {
				t.Errorf("identity %d:%d outside the sandbox range or not matching", acc.uid, acc.gid)
			}
			if seen[acc.uid] {
				t.Errorf("identity %d handed to two concurrent runs", acc.uid)
			}
			seen[acc.uid] = true
			releases = append(releases, release)
		}()
	}
	wg.Wait()
	for _, release := range releases {
		release()
	}
	sandboxIDsInUse.Lock()
	left := len(sandboxIDsInUse.ids)
	sandboxIDsInUse.Unlock()
	if left != 0 {
		t.Fatalf("%d identities still held after every run released its own", left)
	}
}

func TestSandboxIdentitySkipsIdsAnAccountHolds(t *testing.T) {
	previous := sandboxIDTaken
	t.Cleanup(func() { sandboxIDTaken = previous })

	// Control: the first draws are taken, a later one is free and is used.
	refusals := 0
	sandboxIDTaken = func(uint32) bool { refusals++; return refusals <= 3 }
	acc, release, err := allocateSandboxIdentity()
	if err != nil {
		t.Fatalf("a free id after three taken ones was not found: %v", err)
	}
	release()
	if refusals != 4 || acc.uid == 0 {
		t.Fatalf("refusals=%d uid=%d, want the fourth draw used", refusals, acc.uid)
	}

	// When every draw is taken, the run is refused: it never falls back to a
	// shared account or to root.
	sandboxIDTaken = func(uint32) bool { return true }
	if _, _, err := allocateSandboxIdentity(); err == nil {
		t.Fatal("an identity was returned although every candidate is taken")
	}
	sandboxIDsInUse.Lock()
	left := len(sandboxIDsInUse.ids)
	sandboxIDsInUse.Unlock()
	if left != 0 {
		t.Fatalf("%d identities leaked by refused draws", left)
	}
}

func TestSandboxAccountOverrideIsExplicitAndNeverRoot(t *testing.T) {
	t.Setenv(envSandboxUser, "")
	if acc, err := lookupSandboxAccount(); acc != nil || err != nil {
		t.Fatalf("with no override a per-run identity is used, got %v, %v", acc, err)
	}
	t.Setenv(envSandboxUser, "root")
	if acc, err := lookupSandboxAccount(); err == nil || acc != nil {
		t.Fatalf("an override naming root was accepted: %v, %v", acc, err)
	}
	t.Setenv(envSandboxUser, "no-such-account-"+strings.Repeat("x", 8))
	if _, err := lookupSandboxAccount(); err == nil {
		t.Fatal("an override naming no account was accepted")
	}
}

// Root only (the agent as installed): a sandboxed run cannot read the
// environment of another sandboxed run that is going on at the same time, which
// is where a job's secret variables are. The control is the run's own
// environment, which it reads.
func TestConcurrentSandboxedRunsCannotReadEachOthersEnvironment(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs the agent running as root, as installed, so each run changes to its own UID")
	}
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	canary := "canary-" + hex.EncodeToString(raw[:])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	holder := make(chan struct{})
	go func() {
		defer close(holder)
		runScriptSpec(ctx, scriptSpec{
			Shell: "sh", Mode: protocol.ExecSandboxed, Env: []string{"OPENRMM_CANARY=" + canary},
			Script: `sleep 4`,
		})
	}()
	time.Sleep(700 * time.Millisecond)

	// The attacker looks for the canary in every environment it may open, and in
	// the temporary directories of other runs.
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell: "sh", Mode: protocol.ExecSandboxed,
		Script: `for f in /proc/[0-9]*/environ; do grep -a -q '` + canary + `' "$f" 2>/dev/null && echo "STOLEN $f"; done
for d in /tmp/openrmm-sandbox-*; do [ "$d" = "$TMPDIR" ] && continue; ls "$d" >/dev/null 2>&1 && echo "LISTED $d"; done
echo SCAN-DONE`,
	})
	<-holder
	if code != 0 || !strings.Contains(stdout, "SCAN-DONE") {
		t.Fatalf("the scan did not run: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if strings.Contains(stdout, "STOLEN") || strings.Contains(stdout, "LISTED") {
		t.Fatalf("one sandboxed run reached another's environment or directory: %q", stdout)
	}

	// Control: a run reads its own environment.
	code, stdout, _ = runScriptSpec(ctx, scriptSpec{
		Shell: "sh", Mode: protocol.ExecSandboxed, Env: []string{"OPENRMM_CANARY=" + canary},
		Script: `grep -a -c '` + canary + `' /proc/self/environ`,
	})
	if code != 0 || strings.TrimSpace(stdout) != "1" {
		t.Fatalf("a run could not read its own environment: code=%d stdout=%q", code, stdout)
	}
}

func TestSandboxStartHintOnlyForAnIdentityRefusal(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EINVAL, syscall.EPERM} {
		wrapped := &os.PathError{Op: "fork/exec", Path: "/usr/local/bin/rmm-agent", Err: errno}
		hint := sandboxStartHint(wrapped)
		if !strings.Contains(hint, envSandboxUser) {
			t.Errorf("%v: hint %q does not name %s", errno, hint, envSandboxUser)
		}
	}
	// Control: other failures get no hint, so it is not attached to everything.
	for _, err := range []error{nil, &os.PathError{Op: "fork/exec", Path: "x", Err: syscall.ENOENT}, errors.New("boom")} {
		if hint := sandboxStartHint(err); hint != "" {
			t.Errorf("%v got an unrelated hint %q", err, hint)
		}
	}
}

func TestUnixIDToIntRefusesWhatChownCouldReadAsNoChange(t *testing.T) {
	for _, id := range []uint32{1, 1000, sandboxIDMin, sandboxIDMax, math.MaxInt32} {
		got, err := unixIDToInt(id)
		if err != nil || got != int(id) || got < 0 {
			t.Errorf("id %d: got %d, %v; want it unchanged", id, got, err)
		}
	}
	// 4294967294 is macOS "nobody" (-2) and 4294967295 is (uid_t)-1, which chown
	// reads as "leave the owner alone": neither may reach os.Chown.
	for _, id := range []uint32{math.MaxInt32 + 1, 4294967294, 4294967295} {
		if _, err := unixIDToInt(id); err == nil {
			t.Errorf("id %d was accepted", id)
		}
	}
}
