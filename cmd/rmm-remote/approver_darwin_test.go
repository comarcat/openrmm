package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestConsoleOwner(t *testing.T) {
	mine := filepath.Join(t.TempDir(), "console")
	if err := os.WriteFile(mine, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	uid := os.Getuid()
	if got := consoleOwner(mine, uid); got != strconv.Itoa(uid) {
		t.Errorf("own console = %q, want %d", got, uid)
	}
	if got := consoleOwner(mine, uid+1); got != "" {
		t.Errorf("another user's console = %q, want none", got)
	}
	if got := consoleOwner(mine+"-missing", uid); got != "" {
		t.Errorf("unreadable console = %q, want none", got)
	}
	if got := consoleOwnerState(mine, uid, true); got != "" {
		t.Errorf("locked screen = %q, want none", got)
	}
	if got := consoleOwnerState(mine, uid, false); got != strconv.Itoa(uid) {
		t.Errorf("unlocked screen = %q, want %d", got, uid)
	}
}
