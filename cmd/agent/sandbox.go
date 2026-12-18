package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
)

const (
	// sandboxExecArg is the internal self-exec entrypoint used on Unix to apply
	// child-only kernel restrictions (PR_SET_NO_NEW_PRIVS, setrlimit) right
	// before replacing itself with the target shell via execve.
	sandboxExecArg = "-sandbox-exec"

	// envSandboxUser makes every sandboxed run on a Unix device use one named
	// unprivileged account. Unset, each run gets an identity of its own, so
	// concurrent runs cannot read or signal one another; naming an account gives
	// that isolation up.
	envSandboxUser = "RMM_SANDBOX_USER"
)

// preparedScript is a configured script process ready to Start, attach, Wait
// and clean up.
type preparedScript struct {
	cmd        *exec.Cmd
	cont       containment
	afterStart func() error
	cleanup    func()
}

// writeTempScriptInDir stages a script file with mode 0600 inside dir (or the
// OS default temp directory when dir is empty) and returns its path and cleanup.
func writeTempScriptInDir(dir, script, extension string) (string, func(), error) {
	f, err := os.CreateTemp(dir, "openrmm-script-*"+extension)
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.Remove(f.Name()) }
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		f.Close()
		cleanup()
		return "", func() {}, err
	}
	if _, err := f.WriteString(script); err != nil {
		f.Close()
		cleanup()
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return f.Name(), cleanup, nil
}

// resolveShellCommand resolves the executable path and argv for a script shell,
// staging Python scripts inside tempDir.
func resolveShellCommand(shell, script, tempDir string, extraEnvLen int) (binPath string, argv []string, stagedPath string, cleanup func(), exitCode int, err error) {
	cleanup = func() {}
	switch shell {
	case "powershell":
		p, err := exec.LookPath("powershell")
		if err != nil {
			return "", nil, "", cleanup, exitNoInterpreter, err
		}
		return p, []string{"powershell", "-NoProfile", "-NonInteractive", "-Command", script}, "", cleanup, 0, nil
	case "cmd":
		if extraEnvLen > 0 {
			return "", nil, "", cleanup, 2, fmt.Errorf("cmd scripts cannot receive variables; use powershell")
		}
		p, err := exec.LookPath("cmd")
		if err != nil {
			return "", nil, "", cleanup, exitNoInterpreter, err
		}
		return p, []string{"cmd", "/C", script}, "", cleanup, 0, nil
	case "sh":
		p, err := exec.LookPath("sh")
		if err != nil {
			return "", nil, "", cleanup, exitNoInterpreter, err
		}
		return p, []string{"sh", "-c", script}, "", cleanup, 0, nil
	case "bash":
		p, err := exec.LookPath("bash")
		if err != nil {
			return "", nil, "", cleanup, exitNoInterpreter, err
		}
		return p, []string{"bash", "-c", script}, "", cleanup, 0, nil
	case "python":
		interpreter, args, err := pythonInterpreter()
		if err != nil {
			return "", nil, "", cleanup, exitNoInterpreter, err
		}
		path, rm, err := writeTempScriptInDir(tempDir, script, ".py")
		if err != nil {
			return "", nil, "", cleanup, 2, fmt.Errorf("cannot stage the script: %w", err)
		}
		fullArgs := make([]string, 0, 1+len(args)+1)
		fullArgs = append(fullArgs, interpreter)
		fullArgs = append(fullArgs, args...)
		fullArgs = append(fullArgs, path)
		return interpreter, fullArgs, path, rm, 0, nil
	default:
		return "", nil, "", cleanup, 2, fmt.Errorf("unsupported shell: %s", shell)
	}
}

// envLookup finds a key in an environment slice (case-insensitively on Windows).
func envLookup(env []string, key string, fold bool) (string, bool) {
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if (fold && strings.EqualFold(k, key)) || (!fold && k == key) {
			return v, true
		}
	}
	return "", false
}

// sandboxStartHint explains the one start failure an administrator can fix. A
// sandboxed run changes to a UID of its own, and a kernel that maps only a low
// range of ids (an unprivileged container, a user namespace) refuses that change
// with EINVAL or EPERM. The run is not started and does not fall back to a
// shared or to a more privileged identity.
func sandboxStartHint(err error) string {
	if err == nil || (!errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.EPERM)) {
		return ""
	}
	return "the sandboxed worker could not change to its own user id; if this device maps only a low range of ids " +
		"(an unprivileged container), set " + envSandboxUser + " to an account inside that range"
}
