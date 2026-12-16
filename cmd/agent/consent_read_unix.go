//go:build !windows

package main

import (
	"os"
	"syscall"
)

// openNoFollowReadOnly opens path read-only without following symlinks so a
// root daemon reading a user-owned IPC file cannot be redirected to an
// arbitrary file via symlink replacement.
func openNoFollowReadOnly(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}
