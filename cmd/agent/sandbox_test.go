package main

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == sandboxExecArg {
		runSandboxExec()
		return
	}
	os.Exit(m.Run())
}
