//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/p1ngu/rmm/internal/protocol"
)

// TEMPORARY diagnostic: reports what the restricted Low Integrity token can do
// to the per-job directory, and where PowerShell's access error comes from.
// Output goes through t.Errorf so it shows in a failing run. Removed once the
// Windows sandbox tests pass.
func TestDiagWindowsSandboxDirAccess(t *testing.T) {
	var out strings.Builder
	say := func(format string, a ...any) { fmt.Fprintf(&out, format+"\n", a...) }

	jobSID, err := newJobSandboxSID()
	if err != nil {
		t.Fatal(err)
	}
	token, userSID, err := createWindowsSandboxToken(jobSID)
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	dir, err := os.MkdirTemp("", "openrmm-diag-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := lockWindowsSandboxDir(dir, userSID, jobSID.String()); err != nil {
		t.Fatal(err)
	}
	say("dir=%s user=%s job=%s", dir, userSID, jobSID)
	if b, err := exec.Command("icacls", dir).CombinedOutput(); err == nil {
		say("icacls:\n%s", strings.TrimSpace(string(b)))
	} else {
		say("icacls error: %v %s", err, b)
	}

	var imp windows.Token
	if err := windows.DuplicateTokenEx(token, windows.TOKEN_ALL_ACCESS, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &imp); err != nil {
		say("DuplicateTokenEx: %v", err)
	} else {
		defer imp.Close()
		done := make(chan struct{})
		go func() {
			defer close(done)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			if err := windows.SetThreadToken(nil, imp); err != nil {
				say("SetThreadToken: %v", err)
				return
			}
			defer windows.SetThreadToken(nil, 0)
			_, err := os.Stat(dir)
			say("impersonated stat: %v", err)
			_, err = os.ReadDir(dir)
			say("impersonated list: %v", err)
			f, err := os.Create(filepath.Join(dir, "f.txt"))
			say("impersonated create file: %v", err)
			if f != nil {
				f.Close()
			}
			say("impersonated mkdir sub: %v", os.Mkdir(filepath.Join(dir, "sub"), 0o700))
			say("impersonated mkdirall nested: %v", os.MkdirAll(filepath.Join(dir, "Microsoft", "Windows", "PowerShell"), 0o700))
			say("impersonated mkdir existing dir: %v", os.Mkdir(dir, 0o700))
		}()
		<-done
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ps := `
try { Write-Output "hello-from-write-output" } catch { "CAUGHT-1: " + $_.Exception.ToString() }
try { $x = (& whoami /groups); "native-ok" } catch { "CAUGHT-2: " + $_.Exception.ToString() }
"PWD=" + [System.Environment]::CurrentDirectory
"TEMP=" + $env:TEMP
try { [System.IO.File]::WriteAllText((Join-Path $env:TEMP 'a.txt'), 'x'); "file-write-ok" } catch { "CAUGHT-3: " + $_.Exception.Message }
try { [System.IO.Directory]::CreateDirectory((Join-Path $env:TEMP 'q\r')) | Out-Null; "mkdir-ok" } catch { "CAUGHT-4: " + $_.Exception.Message }
`
	code, stdout, stderr := runScriptSpec(ctx, scriptSpec{Shell: "powershell", Script: ps, Mode: protocol.ExecSandboxed})
	say("sandboxed powershell code=%d\nSTDOUT:\n%s\nSTDERR:\n%s", code, stdout, stderr)
	t.Errorf("DIAGNOSTIC (temporary)\n%s", out.String())
}
