package main

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/p1ngu/rmm/internal/protocol"
)

func TestJobExecutionTimeout(t *testing.T) {
	cases := []struct {
		in   int
		want time.Duration
	}{
		{0, 10 * time.Minute},           // legacy server omitted field
		{-1, 10 * time.Minute},          // malformed negative
		{4, 10 * time.Minute},           // below min bound
		{5, 5 * time.Second},            // min bound
		{600, 10 * time.Minute},         // default
		{7200, 2 * time.Hour},           // long backup
		{86400, 24 * time.Hour},         // max bound
		{86401, 10 * time.Minute},       // above max bound
		{math.MaxInt, 10 * time.Minute}, // overflow guard
	}
	for _, tc := range cases {
		if got := jobExecutionTimeout(tc.in); got != tc.want {
			t.Errorf("jobExecutionTimeout(%d) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestRunJobEnforcesConfiguredTimeout(t *testing.T) {
	var seenSec int
	prevTimeout := jobTimeout
	jobTimeout = func(timeoutSec int) time.Duration {
		seenSec = timeoutSec
		return 40 * time.Millisecond
	}
	t.Cleanup(func() { jobTimeout = prevTimeout })

	prevScript := runJobScript
	runJobScript = func(ctx context.Context, _ scriptSpec) (int, string, string) {
		<-ctx.Done()
		return 0, "partial", "working"
	}
	t.Cleanup(func() { runJobScript = prevScript })

	a := newDedupeAgent(t, filepath.Join(t.TempDir(), "state"))
	a.runJob(protocol.JobMsg{JobID: "timeout-job", Type: "run_script", Shell: "bash", Script: "sleep 60", TimeoutSec: 7200})

	if seenSec != 7200 {
		t.Fatalf("jobTimeout received %d, want 7200", seenSec)
	}
	res := queuedResult(t, a)
	if res.Success {
		t.Fatalf("timed out job reported Success=true: %+v", res)
	}
	if res.ExitCode == 0 {
		t.Fatalf("timed out job reported ExitCode=0: %+v", res)
	}
	if !strings.Contains(res.Stderr, "[timed out after 40ms]") {
		t.Fatalf("stderr = %q, want [timed out after 40ms]", res.Stderr)
	}
	if res.Stdout != "partial" {
		t.Fatalf("stdout = %q, want partial", res.Stdout)
	}
}

func TestRunJobSucceedsBeforeDeadline(t *testing.T) {
	prevTimeout := jobTimeout
	jobTimeout = func(timeoutSec int) time.Duration {
		return 2 * time.Second
	}
	t.Cleanup(func() { jobTimeout = prevTimeout })

	prevScript := runJobScript
	runJobScript = func(ctx context.Context, _ scriptSpec) (int, string, string) {
		if _, ok := ctx.Deadline(); !ok {
			return 1, "", "missing deadline"
		}
		return 0, "ok", ""
	}
	t.Cleanup(func() { runJobScript = prevScript })

	a := newDedupeAgent(t, filepath.Join(t.TempDir(), "state"))
	a.runJob(protocol.JobMsg{JobID: "fast-job", Type: "run_script", Shell: "bash", Script: "echo ok", TimeoutSec: 3600})

	res := queuedResult(t, a)
	if !res.Success || res.ExitCode != 0 || res.Stderr != "" || res.Stdout != "ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

// A long job's output is held in memory while it runs. The buffer keeps only
// the first limit bytes and still accepts every write, so the script never
// blocks on a full pipe.
func TestLimitedBufferCapsCapture(t *testing.T) {
	b := &limitedBuffer{limit: 10}
	for _, chunk := range []string{"abcd", "efgh", "ijkl", "mnop"} {
		if n, err := b.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = (%d, %v), want (%d, nil)", chunk, n, err, len(chunk))
		}
	}
	if got := b.buf.String(); got != "abcdefghij" || !b.truncated {
		t.Fatalf("kept %q truncated=%v, want the first 10 bytes and truncated", got, b.truncated)
	}
	exact := &limitedBuffer{limit: 4}
	exact.Write([]byte("abcd"))
	if exact.truncated {
		t.Fatal("output exactly at the limit is not truncated")
	}
}

// Capture that stops partway through a secret leaves a piece Redact cannot
// match. The kept output must not carry it.
func TestCapturedOutputDropsSecretCutByCaptureLimit(t *testing.T) {
	const secret = "SYNTHETIC-SECRET-VALUE-0123456789"
	printed := secret + "\n" + strings.Repeat("ok\n", 20) + secret
	b := &limitedBuffer{limit: len(printed) - 12} // stops 12 bytes before the last copy ends
	b.Write([]byte(printed))
	out := capturedOutput("bash", b, []string{secret})
	if strings.Contains(out, secret[:8]) {
		t.Fatalf("output keeps part of the secret: %q", out)
	}
	if !strings.HasSuffix(out, truncatedMark) {
		t.Fatalf("output %q does not say it was cut", out)
	}
	// What precedes the cut-off piece is kept, less at most the longest
	// secret's length.
	if !strings.HasPrefix(out, "********\n"+strings.Repeat("ok\n", 15)) {
		t.Fatalf("output %q lost more than the tail", out)
	}

	// Output that was not cut is only redacted.
	whole := &limitedBuffer{limit: 1 << 10}
	whole.Write([]byte("token=" + secret + " done"))
	if got := capturedOutput("bash", whole, []string{secret}); got != "token=******** done" {
		t.Fatalf("uncut output = %q", got)
	}
}

// Capture cut through a multi-byte character must not turn the rest of the
// output into code-page text.
func TestCapturedOutputKeepsUTF8WhenCutMidCharacter(t *testing.T) {
	printed := []byte(strings.Repeat("ação ", 4))
	b := &limitedBuffer{limit: len(printed) - 3} // cuts through the last ã (2 bytes, then "o ")
	b.Write(printed)
	out := capturedOutput("bash", b, nil)
	want := "ação ação ação aç" + truncatedMark
	if out != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
	if got := dropPartialRune([]byte{'a', 0xff, 0xfe}); len(got) != 3 {
		t.Fatalf("dropPartialRune changed bytes that are not UTF-8: %v", got)
	}
}

func TestDropTailKeepsRuneBoundary(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"abcdef", 0, "abcdef"},
		{"abcdef", 2, "abcd"},
		{"abcdef", 6, ""},
		{"abcdef", 60, ""},
		{"abçdé", 1, "abçd"}, // é is two bytes: back off to its start
		{"abçdé", 3, "abç"},
	} {
		if got := dropTail(tc.in, tc.n); got != tc.want {
			t.Errorf("dropTail(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

// A script printing far more than the kept size ends with its output capped
// and marked, not with the agent holding all of it.
func TestRunScriptCapsVerboseOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses bash")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	n := maxJobCaptureBytes + maxJobOutput
	code, stdout, stderr := runScriptCtxEnvSecrets(context.Background(), "bash", fmt.Sprintf("head -c %d /dev/zero | tr '\\0' a; echo err >&2", n), nil, nil)
	if code != 0 || stderr != "err\n" {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
	if len(stdout) > maxJobOutput+len(truncatedMark) || !strings.HasSuffix(stdout, truncatedMark) {
		t.Fatalf("stdout is %d bytes (suffix %q), want at most %d and marked", len(stdout), stdout[max(0, len(stdout)-20):], maxJobOutput+len(truncatedMark))
	}
}

// Running jobs hold back a self-update, but only up to the longest a job may
// run: a device whose tasks keep it busy around the clock still updates.
func TestRunningJobsHoldUpdateForAtMostADay(t *testing.T) {
	a := &agent{running: map[string]context.CancelFunc{}}
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	if a.updateHeldByJobs(t0) {
		t.Fatal("an idle agent holds back its update")
	}
	a.running["long-job"] = func() {}
	if !a.updateHeldByJobs(t0) {
		t.Fatal("a running job does not hold back the update")
	}
	if !a.updateHeldByJobs(t0.Add(23 * time.Hour)) {
		t.Fatal("the update stopped waiting before a day")
	}
	if a.updateHeldByJobs(t0.Add(maxUpdateHold)) {
		t.Fatal("the update still waits after a day of running jobs")
	}
	// Once idle the clock starts again for the next time jobs hold it.
	delete(a.running, "long-job")
	if a.updateHeldByJobs(t0.Add(25 * time.Hour)) {
		t.Fatal("an idle agent holds back its update")
	}
	a.running["next-job"] = func() {}
	if !a.updateHeldByJobs(t0.Add(26 * time.Hour)) {
		t.Fatal("a new running job does not hold back the update")
	}
}
