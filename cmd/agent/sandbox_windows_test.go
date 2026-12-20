//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/p1ngu/rmm/internal/protocol"
)

func TestSandboxedWindowsLowIntegrityTempAndOrphanKill(t *testing.T) {
	t.Setenv("RMM_ENROLL_TOKEN", "canary-win-enroll-999")
	t.Setenv("RMM_AGENT_TOKEN", "canary-win-agent-999")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Verify Low Integrity token (S-1-16-4096), sanitized RMM_* env, writable
	// isolated TEMP directory, and that TEMP is wiped after exit.
	ps := `
$ErrorActionPreference = 'Stop'
$groups = (& whoami /groups) -join "` + "`n" + `"
$low = $groups -match 'S-1-16-4096'
Write-Output ("LOW=" + $low)
Write-Output ("TEMP=" + $env:TEMP)
Write-Output ("ENROLL=" + $(if ($env:RMM_ENROLL_TOKEN) { $env:RMM_ENROLL_TOKEN } else { 'unset' }))
Write-Output ("PARAM=" + $(if ($env:OPENRMM_PARAM_TAG) { $env:OPENRMM_PARAM_TAG } else { 'unset' }))
Set-Content -Path (Join-Path $env:TEMP 'work.txt') -Value 'ok'
Write-Output ("WRITE_OK=" + (Test-Path (Join-Path $env:TEMP 'work.txt')))
`
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell:  "powershell",
		Script: ps,
		Mode:   protocol.ExecSandboxed,
		Env:    []string{"OPENRMM_PARAM_TAG=alpha"},
	})
	if code != 0 {
		t.Fatalf("sandboxed powershell failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	vals := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(line, "="); ok {
			vals[k] = v
		}
	}
	if vals["LOW"] != "True" {
		t.Errorf("expected Low Integrity S-1-16-4096, got stdout=%q", stdout)
	}
	if vals["ENROLL"] != "unset" {
		t.Errorf("RMM_ENROLL_TOKEN leaked into sandboxed env: %+v", vals)
	}
	if vals["PARAM"] != "alpha" {
		t.Errorf("allowed param did not reach sandboxed worker: %+v", vals)
	}
	if vals["WRITE_OK"] != "True" {
		t.Errorf("sandboxed worker could not write to its own isolated TEMP: %+v", vals)
	}
	if tmpDir := vals["TEMP"]; tmpDir != "" {
		if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
			t.Errorf("isolated Windows job temp dir %q still exists after exit", tmpDir)
		}
	}
}

func TestSandboxedWindowsStateDirDenialAndSystemWriteDenial(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Create a state directory protected with the exact production stateDirSDDL
	// (SYSTEM + Administrators only) and verify the restricted Low Integrity
	// worker cannot read it even when spawned by an elevated / SYSTEM agent.
	stateDir := filepath.Join(t.TempDir(), "rmm-agent")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(stateDir, "state.json")
	if err := os.WriteFile(secretFile, []byte(`{"token":"win-secret-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hardenStateDir(stateDir)

	ps := `
$readDenied = $false
try {
  $null = Get-Content -LiteralPath '` + strings.ReplaceAll(secretFile, "'", "''") + `' -ErrorAction Stop
} catch {
  $readDenied = $true
}
$sysWriteDenied = $false
try {
  Set-Content -LiteralPath 'C:\Windows\System32\openrmm-sandbox-probe.tmp' -Value 'x' -ErrorAction Stop
} catch {
  $sysWriteDenied = $true
}
Write-Output ("READ_DENIED=" + $readDenied)
Write-Output ("SYS_WRITE_DENIED=" + $sysWriteDenied)
`
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell:  "powershell",
		Script: ps,
		Mode:   protocol.ExecSandboxed,
	})
	if code != 0 {
		t.Fatalf("sandboxed probe failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "READ_DENIED=True") {
		t.Errorf("sandboxed worker read protected state.json: %q", stdout)
	}
	if !strings.Contains(stdout, "SYS_WRITE_DENIED=True") {
		t.Errorf("sandboxed worker wrote to System32: %q", stdout)
	}
}

func TestSandboxedWindowsConstrainedLanguageAndOrphanKill(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Security regression: ConstrainedLanguageMode refuses to create objects of
	// arbitrary .NET types (reading a static property is still allowed, so the
	// probe creates an object instead). The probe prints its own marker so the
	// result does not depend on how the shell maps errors to an exit code.
	const typeProbe = `try { $null = New-Object System.Net.WebClient -ErrorAction Stop; Write-Output "TYPE_ALLOWED" } catch { Write-Output "TYPE_BLOCKED" }`
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell:               "powershell",
		Script:              `Write-Output ("MODE=" + $ExecutionContext.SessionState.LanguageMode); ` + typeProbe,
		Mode:                protocol.ExecSandboxed,
		ConstrainedLanguage: true,
	})
	if !strings.Contains(stdout, "MODE=ConstrainedLanguage") {
		t.Errorf("expected ConstrainedLanguage mode, got code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "TYPE_BLOCKED") || strings.Contains(stdout, "TYPE_ALLOWED") {
		t.Errorf("arbitrary .NET type creation was not refused under ConstrainedLanguageMode: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// Control: the same probe without the opt-in is allowed, so the refusal
	// above comes from the language mode and not from the sandbox itself.
	code, stdout, stderr = runScriptSpec(ctx, scriptSpec{
		Shell:  "powershell",
		Script: typeProbe,
		Mode:   protocol.ExecSandboxed,
	})
	if code != 0 || !strings.Contains(stdout, "TYPE_ALLOWED") {
		t.Errorf("type probe without ConstrainedLanguage should succeed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// Legitimate control: basic cmdlet succeeds under ConstrainedLanguageMode.
	code, stdout, stderr = runScriptSpec(ctx, scriptSpec{
		Shell:               "powershell",
		Script:              `Write-Output "CLM_OK"`,
		Mode:                protocol.ExecSandboxed,
		ConstrainedLanguage: true,
	})
	if code != 0 || !strings.Contains(stdout, "CLM_OK") {
		t.Fatalf("ConstrainedLanguage control failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// Security regression: orphan child process spawned by a sandboxed script
	// is terminated when the Job Object closes on exit.
	code, stdout, stderr = runScriptSpec(ctx, scriptSpec{
		Shell:  "powershell",
		Script: `$p = Start-Process -FilePath 'cmd.exe' -ArgumentList '/c ping -n 30 127.0.0.1 >nul' -WindowStyle Hidden -PassThru; Write-Output $p.Id`,
		Mode:   protocol.ExecSandboxed,
	})
	if code != 0 {
		t.Fatalf("sandboxed orphan spawn failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(stdout))
	if err != nil || pid <= 0 {
		t.Fatalf("unexpected child pid %q: %v", stdout, err)
	}
	time.Sleep(300 * time.Millisecond)
	if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)); err == nil {
		var exitCode uint32
		_ = windows.GetExitCodeProcess(h, &exitCode)
		_ = windows.CloseHandle(h)
		if exitCode == 259 { // STILL_ACTIVE
			t.Fatalf("orphan Windows pid %d survived sandboxed Job Object close", pid)
		}
	}
}

// A sandboxed PowerShell must run its first command. .NET lists every folder on
// the way to the current directory when it expands a short name, so the
// directories above the job directory have to be listable by the restricted
// token; they were not under a profile temp directory (RUNNER~1), and the
// worker failed with "access denied" on its own working directory.
func TestSandboxedWindowsCommandsResolveFromTheJobDirectory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{
		Shell: "powershell",
		Script: `Write-Output "first-command-ok"
$null = (& whoami)
Write-Output ("CWD=" + [System.Environment]::CurrentDirectory)`,
		Mode: protocol.ExecSandboxed,
	})
	if code != 0 || stderr != "" || !strings.Contains(stdout, "first-command-ok") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	tu, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	base, err := windowsSandboxBase(tu.User.Sid.String())
	if err != nil {
		t.Fatalf("sandbox base: %v", err)
	}
	var cwd string
	for _, line := range strings.Split(stdout, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "CWD="); ok {
			cwd = v
		}
	}
	if !strings.HasPrefix(strings.ToLower(cwd), strings.ToLower(base)) {
		t.Errorf("the job ran in %q, outside the sandbox base %q", cwd, base)
	}
}
