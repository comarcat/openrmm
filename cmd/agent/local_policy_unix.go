//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// verifyPolicyFileSafety ensures policy.json cannot be tampered with by an
// unprivileged local user or sandboxed script worker. When running as root,
// both the file and its parent directory must be owned by root and not
// writable by group or others (sticky shared parents such as /tmp are still
// refused for a root policy file so nobody can swap it).
func verifyPolicyFileSafety(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("policy file %s must be a regular file, not a symlink or special file", path)
	}
	if os.Geteuid() != 0 {
		return nil
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot verify ownership of %s", path)
	}
	if st.Uid != 0 {
		return fmt.Errorf("policy file %s is owned by uid %d, must be owned by root", path, st.Uid)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("policy file %s is writable by group or others (mode %04o)", path, info.Mode().Perm())
	}
	dir := filepath.Dir(path)
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !dirInfo.IsDir() {
		return fmt.Errorf("policy parent %s is not a directory", dir)
	}
	dirSt, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok || dirSt.Uid != 0 {
		return fmt.Errorf("policy directory %s must be owned by root", dir)
	}
	if dirInfo.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("policy directory %s is writable by group or others (mode %04o)", dir, dirInfo.Mode().Perm())
	}
	return nil
}
