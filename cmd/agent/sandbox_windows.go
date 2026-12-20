//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/p1ngu/rmm/internal/protocol"
)

var (
	sandboxAdvapi32           = windows.NewLazySystemDLL("advapi32.dll")
	procCreateRestrictedToken = sandboxAdvapi32.NewProc("CreateRestrictedToken")
)

const (
	// DISABLE_MAX_PRIVILEGE strips every token privilege except
	// SeChangeNotifyPrivilege (bypass traverse checking). WRITE_RESTRICTED is
	// intentionally NOT set so restricting SIDs bound BOTH reads and writes
	// (preventing a sandboxed worker from reading the SYSTEM/Admin-only
	// agent statedir).
	disableMaxPrivilege = 0x1
	lowIntegritySIDText = "S-1-16-4096"
)

// constrainedLanguagePrefix is the first statement of a sandboxed PowerShell
// script that asked for ConstrainedLanguageMode. Lowering the language mode is
// allowed from FullLanguage and cannot be undone inside the session. The
// __PSLockdownPolicy environment variable does not do this: Windows PowerShell
// ignores it unless it is set for the whole machine.
const constrainedLanguagePrefix = "$ExecutionContext.SessionState.LanguageMode = 'ConstrainedLanguage'\n"

// runSandboxExec is unused on Windows: token restriction, Low Integrity, and
// Job Object containment are applied directly by the parent before resuming
// the suspended child process.
func runSandboxExec() {}

// newJobSandboxSID generates a fresh, per-job synthetic SID so each sandboxed
// run's temporary directory is accessible to that job alone and inaccessible
// to concurrent sandboxed jobs and standard local users.
func newJobSandboxSID() (*windows.SID, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	text := fmt.Sprintf("S-1-5-21-%d-%d-%d-%d",
		binary.LittleEndian.Uint32(raw[0:4]),
		binary.LittleEndian.Uint32(raw[4:8]),
		binary.LittleEndian.Uint32(raw[8:12]),
		binary.LittleEndian.Uint32(raw[12:16]))
	return windows.StringToSid(text)
}

// windowsSandboxBase returns the directory the per-job directories are created
// in, preparing it first.
//
// It is not the user's temporary directory. A restricted token passes an access
// check only if one of its restricting SIDs is granted too, and the folders
// above a profile or system temp directory (C:\Users\<name>, C:\Windows\Temp)
// grant nothing to them, so the worker could not list them. .NET lists every
// folder on the way to the current directory when it expands a short name such
// as RUNNER~1, so PowerShell failed at its first command with "access denied"
// on its own working directory. This directory grants BUILTIN\Users only
// read and list on itself, which is what the walk needs; each job directory
// below it carries its own protected ACL, so nothing here exposes a job.
//
// A directory somebody else created first is refused rather than trusted.
func windowsSandboxBase(currentUserSID string) (string, error) {
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil || root == "" {
		root = os.Getenv("ProgramData")
	}
	if root == "" {
		return "", fmt.Errorf("cannot locate the ProgramData folder")
	}
	base := filepath.Join(root, "OpenRMM", "sandbox")
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", fmt.Errorf("cannot create %s: %w", base, err)
	}

	owner, err := windows.GetNamedSecurityInfo(base, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return "", fmt.Errorf("cannot read the owner of %s: %w", base, err)
	}
	ownerSID, _, err := owner.Owner()
	if err != nil || ownerSID == nil {
		return "", fmt.Errorf("cannot read the owner of %s: %v", base, err)
	}
	trusted := false
	for _, wk := range []windows.WELL_KNOWN_SID_TYPE{windows.WinLocalSystemSid, windows.WinBuiltinAdministratorsSid} {
		if sid, err := windows.CreateWellKnownSid(wk); err == nil && ownerSID.Equals(sid) {
			trusted = true
		}
	}
	if sid, err := windows.StringToSid(currentUserSID); err == nil && ownerSID.Equals(sid) {
		trusted = true
	}
	if !trusted {
		return "", fmt.Errorf("%s is owned by %s, not by this agent, SYSTEM or Administrators; refusing to use it", base, ownerSID)
	}

	var sddl strings.Builder
	sddl.WriteString("D:P(A;;FA;;;SY)(A;;FA;;;BA)")
	if !strings.EqualFold(currentUserSID, "S-1-5-18") && !strings.EqualFold(currentUserSID, "S-1-5-32-544") {
		sddl.WriteString("(A;;FA;;;")
		sddl.WriteString(currentUserSID)
		sddl.WriteString(")")
	}
	// 0x1200a9 is FILE_GENERIC_READ|FILE_GENERIC_EXECUTE: list, traverse, read
	// attributes. No inheritance flag, so it applies to this directory alone.
	sddl.WriteString("(A;;0x1200a9;;;BU)")
	sd, err := windows.SecurityDescriptorFromString(sddl.String())
	if err != nil {
		return "", fmt.Errorf("build sandbox base descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return "", fmt.Errorf("read sandbox base DACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(base, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		return "", fmt.Errorf("apply sandbox base ACL: %w", err)
	}
	return base, nil
}

// lockWindowsSandboxDir sets a protected DACL granting full control only to
// SYSTEM, Administrators, the current process user, and this job's unique SID,
// together with a Low Integrity mandatory label so the Low Integrity worker
// can write inside its isolated temp directory while remaining blocked from
// modifying Medium/High/System objects anywhere else.
func lockWindowsSandboxDir(dir, currentUserSID, jobSID string) error {
	var aces strings.Builder
	aces.WriteString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if !strings.EqualFold(currentUserSID, "S-1-5-18") && !strings.EqualFold(currentUserSID, "S-1-5-32-544") {
		aces.WriteString("(A;OICI;FA;;;")
		aces.WriteString(currentUserSID)
		aces.WriteString(")")
	}
	aces.WriteString("(A;OICI;FA;;;")
	aces.WriteString(jobSID)
	aces.WriteString(")S:(ML;OICI;NW;;;LW)")

	sd, err := windows.SecurityDescriptorFromString(aces.String())
	if err != nil {
		return fmt.Errorf("build sandbox dir descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read sandbox dir DACL: %w", err)
	}
	sacl, _, err := sd.SACL()
	if err != nil {
		return fmt.Errorf("read sandbox dir SACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION,
		nil, nil, dacl, sacl); err != nil {
		return fmt.Errorf("apply sandbox dir ACL: %w", err)
	}
	return nil
}

// createWindowsSandboxToken derives a restricted Low Integrity primary token
// from the current process token (RFC #349 Phase 2):
//   - strips all privileges (DISABLE_MAX_PRIVILEGE);
//   - disables well-known administrative group SIDs;
//   - attaches restricting SIDs (Everyone, BUILTIN\Users, Authenticated Users,
//     RESTRICTED, optional LogonSessionId, and the per-job SID) WITHOUT SYSTEM
//     or Administrators so dual AccessCheck denies statedir reads/writes and
//     system-directory writes even when the agent runs as LocalSystem;
//   - lowers TokenIntegrityLevel to Low Integrity (S-1-16-4096) for OS-wide
//     No-Write-Up enforcement;
//   - sets TokenDefaultDacl so the child can create its own synchronization
//     objects cleanly.
func createWindowsSandboxToken(jobSID *windows.SID) (windows.Token, string, error) {
	var cur windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_ADJUST_DEFAULT,
		&cur); err != nil {
		return 0, "", fmt.Errorf("OpenProcessToken: %w", err)
	}
	defer cur.Close()

	tu, err := cur.GetTokenUser()
	if err != nil {
		return 0, "", fmt.Errorf("GetTokenUser: %w", err)
	}
	currentUserSID := tu.User.Sid.String()

	var disable []windows.SIDAndAttributes
	for _, wk := range []windows.WELL_KNOWN_SID_TYPE{
		windows.WinBuiltinAdministratorsSid,
		windows.WinBuiltinPowerUsersSid,
		windows.WinBuiltinBackupOperatorsSid,
		windows.WinBuiltinAccountOperatorsSid,
		windows.WinBuiltinSystemOperatorsSid,
		windows.WinAccountEnterpriseAdminsSid,
	} {
		if sid, err := windows.CreateWellKnownSid(wk); err == nil {
			disable = append(disable, windows.SIDAndAttributes{Sid: sid})
		}
	}

	var restrict []windows.SIDAndAttributes
	for _, wk := range []windows.WELL_KNOWN_SID_TYPE{
		windows.WinWorldSid,             // Everyone (S-1-1-0)
		windows.WinBuiltinUsersSid,      // BUILTIN\Users (S-1-5-32-545)
		windows.WinAuthenticatedUserSid, // Authenticated Users (S-1-5-11)
		windows.WinRestrictedCodeSid,    // RESTRICTED (S-1-5-12)
	} {
		sid, err := windows.CreateWellKnownSid(wk)
		if err != nil {
			return 0, "", fmt.Errorf("CreateWellKnownSid(%d): %w", wk, err)
		}
		restrict = append(restrict, windows.SIDAndAttributes{Sid: sid})
	}
	if groups, err := cur.GetTokenGroups(); err == nil {
		for _, g := range groups.AllGroups() {
			if g.Attributes&windows.SE_GROUP_LOGON_ID != 0 && g.Sid != nil {
				restrict = append(restrict, windows.SIDAndAttributes{Sid: g.Sid})
			}
		}
	}
	restrict = append(restrict, windows.SIDAndAttributes{Sid: jobSID})

	var disablePtr uintptr
	if len(disable) > 0 {
		disablePtr = uintptr(unsafe.Pointer(&disable[0]))
	}
	var restricted windows.Token
	r1, _, callErr := procCreateRestrictedToken.Call(
		uintptr(cur),
		uintptr(disableMaxPrivilege),
		uintptr(len(disable)),
		disablePtr,
		0,
		0,
		uintptr(len(restrict)),
		uintptr(unsafe.Pointer(&restrict[0])),
		uintptr(unsafe.Pointer(&restricted)),
	)
	runtime.KeepAlive(disable)
	runtime.KeepAlive(restrict)
	if r1 == 0 {
		return 0, "", fmt.Errorf("CreateRestrictedToken: %w", callErr)
	}

	lowSID, err := windows.StringToSid(lowIntegritySIDText)
	if err != nil {
		restricted.Close()
		return 0, "", fmt.Errorf("StringToSid(Low): %w", err)
	}
	tml := windows.Tokenmandatorylabel{
		Label: windows.SIDAndAttributes{
			Sid:        lowSID,
			Attributes: windows.SE_GROUP_INTEGRITY,
		},
	}
	// The documented length of a TOKEN_MANDATORY_LABEL argument is the structure
	// plus the SID it points at (Chromium's sandbox passes the same), so the
	// structure is placed at the start of a buffer of that size.
	tmlBuf := make([]byte, uint32(unsafe.Sizeof(tml))+uint32(lowSID.Len()))
	*(*windows.Tokenmandatorylabel)(unsafe.Pointer(&tmlBuf[0])) = tml
	if err := windows.SetTokenInformation(restricted, windows.TokenIntegrityLevel,
		&tmlBuf[0], uint32(len(tmlBuf))); err != nil {
		restricted.Close()
		return 0, "", fmt.Errorf("SetTokenInformation(TokenIntegrityLevel): %w", err)
	}
	runtime.KeepAlive(lowSID)

	var daclText strings.Builder
	daclText.WriteString("D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;RC)")
	if !strings.EqualFold(currentUserSID, "S-1-5-18") && !strings.EqualFold(currentUserSID, "S-1-5-32-544") {
		daclText.WriteString("(A;;GA;;;")
		daclText.WriteString(currentUserSID)
		daclText.WriteString(")")
	}
	daclText.WriteString("(A;;GA;;;")
	daclText.WriteString(jobSID.String())
	daclText.WriteString(")")
	sd, err := windows.SecurityDescriptorFromString(daclText.String())
	if err != nil {
		restricted.Close()
		return 0, "", fmt.Errorf("build token default DACL: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		restricted.Close()
		return 0, "", fmt.Errorf("read token default DACL: %w", err)
	}
	tdd := struct {
		DefaultDacl *windows.ACL
	}{DefaultDacl: dacl}
	if err := windows.SetTokenInformation(restricted, windows.TokenDefaultDacl,
		(*byte)(unsafe.Pointer(&tdd)), uint32(unsafe.Sizeof(tdd))); err != nil {
		restricted.Close()
		return 0, "", fmt.Errorf("SetTokenInformation(TokenDefaultDacl): %w", err)
	}
	runtime.KeepAlive(sd)

	return restricted, currentUserSID, nil
}

// sandboxWindowsEnv builds a sanitized environment for a Windows sandboxed
// script: keeps essential OS variables, redirects TEMP/TMP/profile to jobDir,
// and strips agent RMM_* settings.
func sandboxWindowsEnv(jobDir string, spec scriptSpec) []string {
	parent := os.Environ()
	allow := []string{
		"SystemRoot", "WINDIR", "SystemDrive", "ComSpec", "PATHEXT", "PATH",
		"OS", "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS",
		"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432",
		"CommonProgramFiles", "CommonProgramFiles(x86)", "CommonProgramW6432",
		"ProgramData", "PUBLIC", "PSModulePath", "ALLUSERSPROFILE", "COMPUTERNAME",
	}
	env := make([]string, 0, len(allow)+len(spec.Env)+8)
	for _, key := range allow {
		if v, ok := envLookup(parent, key, true); ok && v != "" {
			env = append(env, key+"="+v)
		}
	}
	env = append(env,
		"TEMP="+jobDir,
		"TMP="+jobDir,
		"USERPROFILE="+jobDir,
		"LOCALAPPDATA="+jobDir,
		"APPDATA="+jobDir,
	)
	if vol := filepath.VolumeName(jobDir); vol != "" {
		env = append(env, "HOMEDRIVE="+vol, "HOMEPATH="+strings.TrimPrefix(jobDir, vol))
	}
	if spec.Shell == "python" {
		env = append(env, "PYTHONIOENCODING=utf-8")
	}
	env = append(env, spec.Env...)
	return env
}

// prepareSandboxedRun builds a restricted, Low Integrity, Job-Object-contained
// worker process on Windows (RFC #349 Phase 2). Fails closed on any error.
func prepareSandboxedRun(ctx context.Context, spec scriptSpec) (*preparedScript, int, error) {
	if spec.Network == protocol.SandboxNetworkNone {
		return nil, -1, fmt.Errorf("network: none isolation is only supported on Linux agents (this device runs windows)")
	}
	if spec.Network != "" {
		return nil, 2, fmt.Errorf("unsupported sandbox network mode %q", spec.Network)
	}
	jobSID, err := newJobSandboxSID()
	if err != nil {
		return nil, -1, fmt.Errorf("cannot generate sandbox identity: %w", err)
	}
	token, currentUserSID, err := createWindowsSandboxToken(jobSID)
	if err != nil {
		return nil, -1, fmt.Errorf("sandboxed execution unavailable: %w", err)
	}
	base, err := windowsSandboxBase(currentUserSID)
	if err != nil {
		token.Close()
		return nil, -1, fmt.Errorf("sandboxed execution unavailable: %w", err)
	}
	jobDir, err := os.MkdirTemp(base, "openrmm-sandbox-*")
	if err != nil {
		token.Close()
		return nil, -1, fmt.Errorf("cannot create sandbox temp directory: %w", err)
	}
	cleanupAll := func() {
		token.Close()
		_ = os.RemoveAll(jobDir)
	}
	if err := lockWindowsSandboxDir(jobDir, currentUserSID, jobSID.String()); err != nil {
		cleanupAll()
		return nil, -1, fmt.Errorf("sandboxed execution unavailable: %w", err)
	}
	script := spec.Script
	if spec.Shell == "powershell" && spec.ConstrainedLanguage {
		script = constrainedLanguagePrefix + script
	}
	binPath, argv, _, rmStage, code, err := resolveShellCommand(spec.Shell, script, jobDir, len(spec.Env))
	if err != nil {
		cleanupAll()
		return nil, code, err
	}
	cmd := exec.CommandContext(ctx, binPath, argv[1:]...)
	cmd.Dir = jobDir
	cmd.Env = sandboxWindowsEnv(jobDir, spec)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Token:         syscall.Token(token),
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	cont, err := containScript(cmd, true)
	if err != nil {
		rmStage()
		cleanupAll()
		return nil, -1, fmt.Errorf("sandboxed execution unavailable: %w", err)
	}
	cleanup := func() {
		cont.release()
		rmStage()
		cleanupAll()
	}
	return &preparedScript{cmd: cmd, cont: cont, cleanup: cleanup}, 0, nil
}
