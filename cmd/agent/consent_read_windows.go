//go:build windows

package main

import "os"

func openNoFollowReadOnly(path string) (*os.File, error) {
	return os.Open(path)
}
