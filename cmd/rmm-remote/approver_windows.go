package main

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wtsSessionInfoEx    = 25 // WTS_INFO_CLASS WTSSessionInfoEx
	wtsSessionStateLock = 0  // WTS_SESSIONSTATE_LOCK (Windows 8+/10/11/Server 2012+)
	desktopReadControl  = 0x00020000
)

// wtsInfoExHeader matches the leading fields of Win32 WTSINFOEXW +
// WTSINFOEX_LEVEL1_W. The 4-byte pad after Level aligns the union (which
// contains 8-byte LARGE_INTEGER timestamps) to offset 8 in MSVC layouts.
type wtsInfoExHeader struct {
	Level        uint32
	_            uint32
	SessionID    uint32
	SessionState uint32
	SessionFlags int32
}

// screenUser identifies the session the sidecar runs in and the person signed
// in to it, or is empty when that session is not active and unlocked on the
// interactive desktop (after "Switch user", Remote Desktop takeover, or screen
// lock / Winlogon transition).
func screenUser() string {
	var own uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &own); err != nil {
		return ""
	}
	return consoleSessionUserState(own, windows.WTSGetActiveConsoleSessionId(), consoleAccount(), wtsSessionLocked(own), inputDesktopIsDefault())
}

// approverOnScreen is what a running session keeps checking. Unlike screenUser
// it accepts the secure desktop while the session is unlocked: a UAC prompt is
// still the approver's screen. Capture and input stay off it (desktopWorker).
func approverOnScreen() string {
	var own uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &own); err != nil {
		return ""
	}
	return consoleSessionUserState(own, windows.WTSGetActiveConsoleSessionId(), consoleAccount(), wtsSessionLocked(own), true)
}

func consoleSessionUser(own, console uint32, account string) string {
	if own != console || account == "" {
		return ""
	}
	return fmt.Sprintf("%d:%s", own, account)
}

func consoleSessionUserState(own, console uint32, account string, locked, defaultDesktop bool) string {
	if locked || !defaultDesktop {
		return ""
	}
	return consoleSessionUser(own, console, account)
}

func wtsSessionLocked(sessionID uint32) bool {
	var buf *wtsInfoExHeader
	var size uint32
	r, _, _ := procWTSQuerySessionInformationW.Call(0, uintptr(sessionID), wtsSessionInfoEx,
		uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&size)))
	if r == 0 || buf == nil {
		return false
	}
	defer procWTSFreeMemory.Call(uintptr(unsafe.Pointer(buf)))
	if uintptr(size) < unsafe.Sizeof(*buf) {
		return false
	}
	return buf.Level == 1 && buf.SessionID == sessionID && buf.SessionFlags == wtsSessionStateLock
}

func inputDesktopIsDefault() bool {
	h, _, _ := procOpenInputDesktop.Call(0, 0, desktopReadControl)
	if h == 0 {
		return false
	}
	defer procCloseDesktop.Call(h)
	return strings.EqualFold(desktopName(h), "Default")
}
