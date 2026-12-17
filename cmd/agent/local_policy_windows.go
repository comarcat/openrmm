//go:build windows

package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowsPolicyWriteMask = windows.FILE_WRITE_DATA |
		windows.FILE_APPEND_DATA |
		windows.FILE_WRITE_EA |
		windows.FILE_WRITE_ATTRIBUTES |
		windows.DELETE |
		windows.WRITE_DAC |
		windows.WRITE_OWNER |
		windows.GENERIC_WRITE |
		windows.GENERIC_ALL

	trustedInstallerSIDText = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
)

var procGetAce = sandboxAdvapi32.NewProc("GetAce")

type winACLHeader struct {
	AclRevision byte
	Sbz1        byte
	AclSize     uint16
	AceCount    uint16
	Sbz2        uint16
}

type winAccessAllowedACE struct {
	AceType  byte
	AceFlags byte
	AceSize  uint16
	Mask     uint32
	SidStart uint32
}

// verifyPolicyFileSafety ensures policy.json on Windows is a regular file (not
// a reparse point/symlink) and, when the agent runs as LocalSystem, is owned
// by SYSTEM or Administrators with no non-privileged write ACEs.
func verifyPolicyFileSafety(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("policy file %s must be a regular file", path)
	}
	if attr, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		if attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("policy file %s must not be a reparse point", path)
		}
	}
	if !runningAsLocalSystem() {
		return nil
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read security descriptor of %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return fmt.Errorf("cannot verify owner of %s", path)
	}
	if !isPrivilegedWindowsSID(owner) {
		return fmt.Errorf("policy file %s is owned by %s; must be owned by SYSTEM or Administrators", path, owner.String())
	}
	dacl, defaulted, err := sd.DACL()
	if err != nil || dacl == nil {
		_ = defaulted
		return fmt.Errorf("policy file %s has no DACL", path)
	}
	hdr := (*winACLHeader)(unsafe.Pointer(dacl))
	for i := uint16(0); i < hdr.AceCount; i++ {
		var ace *winAccessAllowedACE
		r, _, callErr := procGetAce.Call(uintptr(unsafe.Pointer(dacl)), uintptr(i), uintptr(unsafe.Pointer(&ace)))
		if r == 0 || ace == nil {
			runtime.KeepAlive(sd)
			return fmt.Errorf("inspect DACL entry %d of %s: %w", i, path, callErr)
		}
		const accessAllowedAceType = 0
		if ace.AceType != accessAllowedAceType {
			continue
		}
		if ace.Mask&windowsPolicyWriteMask == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !isPrivilegedWindowsSID(sid) {
			runtime.KeepAlive(sd)
			return fmt.Errorf("policy file %s grants write access to non-privileged SID %s", path, sid.String())
		}
	}
	runtime.KeepAlive(sd)
	return nil
}

func isPrivilegedWindowsSID(sid *windows.SID) bool {
	if sid == nil {
		return false
	}
	if sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return true
	}
	return sid.String() == trustedInstallerSIDText
}
