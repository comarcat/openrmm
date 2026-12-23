//go:build windows

package main

import "os"

func openSessionFileForConsume(path string) (*os.File, bool, error) {
	if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
		return f, true, nil
	}
	f, err := os.Open(path)
	return f, false, err
}
