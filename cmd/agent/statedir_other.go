//go:build !windows

package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// hardenStateDir protects the agent's state directory and files from
// unprivileged local accounts and sandboxed script workers (RFC #349).
//
// It acts only when the agent runs as root and only on a dedicated state
// directory (never on shared system directories like /etc or /tmp). On Linux
// the directory is 0700 root:root; on macOS it is 0711 so the console user's
// remote-desktop LaunchAgent can traverse into remote-sessions/<id>.json while
// directory listing remains denied, and every state/outbox file stays 0600.
func hardenStateDir(statePath string) {
	if os.Geteuid() != 0 || statePath == "" {
		return
	}
	dir := filepath.Clean(filepath.Dir(statePath))
	if isDedicatedStateDir(dir) {
		if info, err := os.Lstat(dir); err == nil && info.IsDir() {
			if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == 0 {
				want := os.FileMode(0o700)
				if runtime.GOOS == "darwin" {
					want = 0o711
				}
				if info.Mode().Perm() != want {
					if err := os.Chmod(dir, want); err != nil {
						log.Printf("state dir: chmod %s: %v", dir, err)
					}
				}
			}
		}
	}
	for _, p := range []string{statePath, statePath + ".outbox", statePath + ".check-outbox", statePath + ".started"} {
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() && info.Mode().Perm() != 0o600 {
			if err := os.Chmod(p, 0o600); err != nil {
				log.Printf("state dir: chmod %s: %v", p, err)
			}
		}
	}
}

func isDedicatedStateDir(dir string) bool {
	switch dir {
	case "", ".", "/", "/etc", "/tmp", "/var", "/var/tmp", "/usr", "/usr/local", "/usr/local/bin", "/root", "/home", "/Users":
		return false
	default:
		return true
	}
}

func protectE2ESessionDir(string) error { return nil }
