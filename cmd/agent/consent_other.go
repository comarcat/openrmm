//go:build !darwin

package main

import (
	"errors"
	"os"
	"path/filepath"
)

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
