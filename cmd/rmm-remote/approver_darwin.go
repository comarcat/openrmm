package main

import (
	"os"
	"strconv"
	"syscall"
)

// screenIsLocked is populated by chat_darwin.go (CGO) using
// CGSessionCopyCurrentDictionary so locking the Mac screen ends approval-gated
// sessions and denies new prompts.
var screenIsLocked = func() bool { return false }

// screenUser is the console user's uid, or empty when that is not the user the
// sidecar runs as (after fast user switching or at the login window) or while
// the Mac screen is locked.
func screenUser() string {
	return consoleOwnerState("/dev/console", os.Getuid(), screenIsLocked())
}

func consoleOwner(console string, uid int) string {
	return consoleOwnerState(console, uid, false)
}

func consoleOwnerState(console string, uid int, locked bool) string {
	if locked {
		return ""
	}
	info, err := os.Stat(console)
	if err != nil {
		return ""
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != uid {
		return ""
	}
	return strconv.Itoa(uid)
}
