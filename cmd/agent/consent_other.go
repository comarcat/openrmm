//go:build !darwin

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func approvalLockDir(baseDir string) string {
	dir := filepath.Join(baseDir, "approval-locks")
	_ = os.MkdirAll(dir, 0o700)
	_ = protectE2ESessionDir(dir)
	return dir
}

func createApprovalPendingMarker(lockDir string) (func(), error) {
	if lockDir == "" {
		return nil, errors.New("no approval lock directory")
	}
	_ = os.MkdirAll(lockDir, 0o700)
	_ = protectE2ESessionDir(lockDir)
	reapStaleApprovalMarkers(lockDir)
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	path := filepath.Join(lockDir, "approval-pending-"+hex.EncodeToString(id[:]))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	return func() { _ = os.Remove(path) }, nil
}

func reapStaleApprovalMarkers(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-15 * time.Minute)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "approval-pending-") {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

func resolveApprovalIdentity() (userName, uid string) {
	return currentLoggedInUser(), ""
}

func createConsentResultFileForUID(baseDir, _ string) (string, func(), error) {
	return createConsentResultFile(baseDir)
}

func createConsentResultFile(baseDir string) (string, func(), error) {
	dir, err := os.MkdirTemp(baseDir, "remote-consent-")
	if err != nil {
		return "", func() {}, err
	}
	path := filepath.Join(dir, "consent.json")
	cleanup := func() {
		_ = os.Remove(path)
		_ = os.Remove(dir)
	}
	if err := protectE2ESessionDir(dir); err != nil {
		cleanup()
		return "", func() {}, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		cleanup()
		return "", func() {}, err
	}
	if err := errors.Join(f.Close()); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return path, cleanup, nil
}
