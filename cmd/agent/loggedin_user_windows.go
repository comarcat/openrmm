//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procWTSQuerySessionInformationW = wtsapi32.NewProc("WTSQuerySessionInformationW")

// WTS_INFO_CLASS values used here.
const (
	wtsUserName         = 5
	wtsDomainName       = 7
	wtsSessionInfoEx    = 25
	wtsSessionStateLock = 0
)

type wtsInfoExHeader struct {
	Level        uint32
	_            uint32
	SessionID    uint32
	SessionState uint32
	SessionFlags int32
}

// loggedInUser reports the user of the active interactive session: the
// console if someone is logged in there, else an active remote desktop
// session. A disconnected session (a user switched away from, a closed remote
// desktop window) is not active. Someone who locked the screen is still signed
// in, so the lock is not looked at here, only for approvals.
func loggedInUser() string {
	var info *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &info, &count); err != nil || info == nil {
		return ""
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(info)))
	consoleID, _, _ := procWTSGetActiveSession.Call()
	var sessions []winSession
	for _, s := range unsafe.Slice(info, count) {
		if s.State != windows.WTSActive {
			continue
		}
		sessions = append(sessions, winSession{ID: s.SessionID, Domain: wtsSessionString(s.SessionID, wtsDomainName), User: wtsSessionString(s.SessionID, wtsUserName)})
	}
	return windowsSessionUser(sessions, uint32(consoleID))
}

// interactiveApprovalUser reports the active user on the physical console
// session that spawn_windows.go attaches rmm-remote to. RDP-only sessions
// return "" so approval-gated sessions fail closed immediately instead of
// hanging for 10 minutes on an unseen console prompt.
func interactiveApprovalUser() string {
	var info *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &info, &count); err != nil || info == nil {
		return ""
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(info)))
	consoleID, _, _ := procWTSGetActiveSession.Call()
	if sessionLocked(uint32(consoleID)) {
		return ""
	}
	var sessions []winSession
	for _, s := range unsafe.Slice(info, count) {
		if s.State != windows.WTSActive {
			continue
		}
		sessions = append(sessions, winSession{ID: s.SessionID, Domain: wtsSessionString(s.SessionID, wtsDomainName), User: wtsSessionString(s.SessionID, wtsUserName)})
	}
	return windowsConsoleUser(sessions, uint32(consoleID))
}

func wtsSessionString(sessionID uint32, class uintptr) string {
	var buf *uint16
	var size uint32
	ok, _, _ := procWTSQuerySessionInformationW.Call(0, uintptr(sessionID), class,
		uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || buf == nil {
		return ""
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(buf)))
	return windows.UTF16PtrToString(buf)
}

// sessionLocked is swapped in tests.
var sessionLocked = wtsSessionLocked

func wtsSessionLocked(sessionID uint32) bool {
	var buf *wtsInfoExHeader
	var size uint32
	ok, _, _ := procWTSQuerySessionInformationW.Call(0, uintptr(sessionID), wtsSessionInfoEx,
		uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || buf == nil {
		return false
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(buf)))
	if uintptr(size) < unsafe.Sizeof(*buf) {
		return false
	}
	return buf.Level == 1 && buf.SessionID == sessionID && buf.SessionFlags == wtsSessionStateLock
}
