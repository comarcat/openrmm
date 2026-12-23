//go:build !windows

package main

import (
	"os"
	"syscall"
)

// openSessionFileForConsume opens the one-time session parameters file without
// following symlinks, requesting O_RDWR so readSessionFile can truncate the
// already-open descriptor to zero bytes if os.Remove fails (e.g., macOS
// LaunchAgent inside root-owned 0755 sessionJobDir). Falls back to O_RDONLY
// when the caller lacks write permission (such as read-only test fixtures).
func openSessionFileForConsume(path string) (*os.File, bool, error) {
	if f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0); err == nil {
		return f, true, nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	return f, false, err
}
