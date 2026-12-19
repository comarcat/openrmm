//go:build !windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/p1ngu/rmm/internal/protocol"
)

// sandboxExecConfig is written by the agent to an inherited pipe (fd 3) and
// consumed by the short-lived -sandbox-exec child before it replaces itself
// with the target shell. Passing the script and environment over a pipe keeps
// them off the child's command line and process environment.
type sandboxExecConfig struct {
	Path       string   `json:"path"`
	Argv       []string `json:"argv"`
	Env        []string `json:"env"`
	NoNewPrivs bool     `json:"no_new_privs"`
	RLimitProc uint64   `json:"rlimit_proc,omitempty"`
	RLimitMem  uint64   `json:"rlimit_mem,omitempty"`
}

const maxSandboxConfigBytes = 16 << 20

// sandboxAccount is the unprivileged Unix identity a sandboxed script runs as.
type sandboxAccount struct {
	name string
	uid  uint32
	gid  uint32
}

// Every sandboxed run gets an identity of its own. Two runs that shared a UID
// could read each other's environment through /proc (which is where the values
// of a job's secret script variables live), open each other's temporary
// directory, and signal each other, so a script that never declared a secret
// could take it from a run that did. The agent is root when it drops
// privileges, so a UID needs no account behind it: one is drawn from a range
// the system leaves unassigned, used by this run alone, and never root.
const (
	sandboxIDMin uint32 = 0x70000000
	sandboxIDMax uint32 = 0x7FFEFFFF // inclusive; above it systemd reserves ids
	// sandboxWorkerName is what USER and LOGNAME read in a run that has no
	// account of its own.
	sandboxWorkerName = "openrmm-sandbox"
	// sandboxIDAttempts bounds the search for a free id. The range holds some
	// 268 million, so one attempt nearly always succeeds.
	sandboxIDAttempts = 32
)

var sandboxIDsInUse = struct {
	sync.Mutex
	ids map[uint32]struct{}
}{ids: map[uint32]struct{}{}}

// sandboxIDTaken reports whether a local account or group already holds id. An
// answer that cannot be read counts as taken: the next draw is tried instead.
// Replaceable in tests.
var sandboxIDTaken = func(id uint32) bool {
	text := strconv.FormatUint(uint64(id), 10)
	if _, err := user.LookupId(text); err == nil {
		return true
	} else if _, unknown := err.(user.UnknownUserIdError); !unknown {
		return true
	}
	if _, err := user.LookupGroupId(text); err == nil {
		return true
	} else if _, unknown := err.(user.UnknownGroupIdError); !unknown {
		return true
	}
	return false
}

// allocateSandboxIdentity draws an unused UID/GID for one run and returns what
// frees it again. The caller frees it once the run's processes are gone.
func allocateSandboxIdentity() (*sandboxAccount, func(), error) {
	span := uint64(sandboxIDMax-sandboxIDMin) + 1
	for attempt := 0; attempt < sandboxIDAttempts; attempt++ {
		var raw [8]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, nil, fmt.Errorf("cannot draw a sandbox identity: %w", err)
		}
		id := sandboxIDMin + uint32(binary.LittleEndian.Uint64(raw[:])%span)
		sandboxIDsInUse.Lock()
		_, busy := sandboxIDsInUse.ids[id]
		if !busy {
			sandboxIDsInUse.ids[id] = struct{}{}
		}
		sandboxIDsInUse.Unlock()
		if busy {
			continue
		}
		release := func() {
			sandboxIDsInUse.Lock()
			delete(sandboxIDsInUse.ids, id)
			sandboxIDsInUse.Unlock()
		}
		if sandboxIDTaken(id) {
			release()
			continue
		}
		return &sandboxAccount{name: sandboxWorkerName, uid: id, gid: id}, release, nil
	}
	return nil, nil, fmt.Errorf("no free sandbox identity after %d attempts", sandboxIDAttempts)
}

// lookupSandboxAccount returns the account an administrator named with
// RMM_SANDBOX_USER, if any. That is a deliberate choice of one shared account
// for every sandboxed run on the device, and it gives up the isolation between
// concurrent runs; without it each run has its own identity
// (allocateSandboxIdentity). Refuses any account with uid 0 or gid 0 so a
// misconfiguration can never silently execute a sandboxed script as root.
func lookupSandboxAccount() (*sandboxAccount, error) {
	override := strings.TrimSpace(os.Getenv(envSandboxUser))
	if override == "" {
		return nil, nil
	}
	return resolveUnixAccount(override)
}

func resolveUnixAccount(name string) (*sandboxAccount, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	uid, err := parseUnixID(u.Uid)
	if err != nil {
		return nil, fmt.Errorf("invalid uid %q for %s: %w", u.Uid, name, err)
	}
	gid, err := parseUnixID(u.Gid)
	if err != nil {
		return nil, fmt.Errorf("invalid gid %q for %s: %w", u.Gid, name, err)
	}
	if uid == 0 || gid == 0 {
		return nil, fmt.Errorf("sandbox account %q has root uid/gid (%d:%d); refusing to run sandboxed script as root", name, uid, gid)
	}
	if _, err := unixIDToInt(uid); err != nil {
		return nil, fmt.Errorf("sandbox account %q: %w", name, err)
	}
	if _, err := unixIDToInt(gid); err != nil {
		return nil, fmt.Errorf("sandbox account %q: %w", name, err)
	}
	return &sandboxAccount{name: u.Username, uid: uid, gid: gid}, nil
}

// unixIDToInt converts an id to the int os.Chown takes. An id above MaxInt32
// would turn negative where int is 32 bits, and chown reads -1 as "leave the
// owner as it is", so such an id is refused instead of converted. The per-run
// identities (allocateSandboxIdentity) are well below the limit; the one
// account that records an id above it is macOS "nobody" (-2), which an
// administrator would have to name with RMM_SANDBOX_USER.
func unixIDToInt(id uint32) (int, error) {
	if id > math.MaxInt32 {
		return 0, fmt.Errorf("account id %d is above %d, which a sandboxed run does not support", id, math.MaxInt32)
	}
	return int(id), nil
}

// chownToAccount hands path to the sandbox account.
func chownToAccount(path string, acc *sandboxAccount) error {
	uid, err := unixIDToInt(acc.uid)
	if err != nil {
		return err
	}
	gid, err := unixIDToInt(acc.gid)
	if err != nil {
		return err
	}
	return os.Chown(path, uid, gid)
}

// parseUnixID parses a passwd uid/gid string into uint32. macOS records
// "nobody" as "-2" (4294967294 in unsigned 32-bit); strconv.ParseUint rejects
// negative numbers, so signed 32-bit values are converted explicitly.
func parseUnixID(raw string) (uint32, error) {
	if n, err := strconv.ParseUint(raw, 10, 32); err == nil {
		return uint32(n), nil
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return 0, err
	}
	return uint32(int32(n)), nil
}

// sandboxTempBase picks a world-traversable parent for per-job sandbox temp
// directories when dropping privileges from root, so a root-private TMPDIR
// (such as /root/tmp) never blocks the unprivileged worker from reaching its
// own 0700 directory.
func sandboxTempBase(dropping bool) string {
	if !dropping {
		return ""
	}
	if td := os.TempDir(); td != "" {
		if info, err := os.Stat(td); err == nil && info.IsDir() && info.Mode().Perm()&0o111 == 0o111 {
			return td
		}
	}
	return "/tmp"
}

// sandboxUnixEnv builds a sanitized environment for a sandboxed script. Agent
// configuration and bootstrap variables (RMM_*) are never inherited; HOME and
// temporary directories point to the per-job isolated directory.
func sandboxUnixEnv(jobDir, workerName string, spec scriptSpec) []string {
	parent := os.Environ()
	pathVal, ok := envLookup(parent, "PATH", false)
	if !ok || strings.TrimSpace(pathVal) == "" {
		pathVal = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	env := []string{
		"PATH=" + pathVal,
		"HOME=" + jobDir,
		"TMPDIR=" + jobDir,
		"TEMP=" + jobDir,
		"TMP=" + jobDir,
	}
	if workerName != "" {
		env = append(env, "USER="+workerName, "LOGNAME="+workerName)
	}
	for _, key := range []string{"LANG", "LC_ALL", "TZ", "TERM"} {
		if v, found := envLookup(parent, key, false); found && v != "" {
			env = append(env, key+"="+v)
		}
	}
	if spec.Shell == "python" {
		env = append(env, "PYTHONIOENCODING=utf-8")
	}
	env = append(env, spec.Env...)
	return env
}

// prepareSandboxedRun builds an isolated worker process for a sandboxed script
// on Unix (RFC #349 Phase 2). Every security boundary fails closed: if the
// isolated directory, unprivileged credentials, network namespace, containment,
// or helper executable cannot be prepared, the script is not started.
func prepareSandboxedRun(ctx context.Context, spec scriptSpec) (*preparedScript, int, error) {
	if spec.Network != "" && spec.Network != protocol.SandboxNetworkNone {
		return nil, 2, fmt.Errorf("unsupported sandbox network mode %q", spec.Network)
	}
	dropping := os.Geteuid() == 0
	var acc *sandboxAccount
	releaseID := func() {}
	if dropping {
		var err error
		acc, err = lookupSandboxAccount()
		if err == nil && acc == nil {
			acc, releaseID, err = allocateSandboxIdentity()
		}
		if err != nil {
			return nil, -1, fmt.Errorf("sandboxed execution unavailable: %w", err)
		}
	}
	jobDir, err := os.MkdirTemp(sandboxTempBase(dropping), "openrmm-sandbox-*")
	if err != nil {
		releaseID()
		return nil, -1, fmt.Errorf("cannot create sandbox temp directory: %w", err)
	}
	cleanupDir := func() { _ = os.RemoveAll(jobDir); releaseID() }
	if err := os.Chmod(jobDir, 0o700); err != nil {
		cleanupDir()
		return nil, -1, fmt.Errorf("cannot lock sandbox temp directory: %w", err)
	}
	if acc != nil {
		if err := chownToAccount(jobDir, acc); err != nil {
			cleanupDir()
			return nil, -1, fmt.Errorf("cannot assign sandbox temp directory ownership: %w", err)
		}
	}

	binPath, argv, stagedPath, rmStage, code, err := resolveShellCommand(spec.Shell, spec.Script, jobDir, len(spec.Env))
	if err != nil {
		cleanupDir()
		return nil, code, err
	}
	if acc != nil && stagedPath != "" {
		if err := chownToAccount(stagedPath, acc); err != nil {
			rmStage()
			cleanupDir()
			return nil, -1, fmt.Errorf("cannot assign staged script ownership: %w", err)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		rmStage()
		cleanupDir()
		return nil, -1, fmt.Errorf("cannot locate sandbox helper: %w", err)
	}
	cfgRead, cfgWrite, err := os.Pipe()
	if err != nil {
		rmStage()
		cleanupDir()
		return nil, -1, fmt.Errorf("cannot open sandbox config pipe: %w", err)
	}

	cmd := exec.CommandContext(ctx, exe, sandboxExecArg)
	cmd.Dir = jobDir
	cmd.Env = []string{}
	cmd.ExtraFiles = []*os.File{cfgRead}
	cmd.SysProcAttr = &syscall.SysProcAttr{}
	if acc != nil {
		cmd.SysProcAttr.Credential = &syscall.Credential{
			Uid:         acc.uid,
			Gid:         acc.gid,
			Groups:      []uint32{},
			NoSetGroups: false,
		}
	}
	if spec.Network == protocol.SandboxNetworkNone {
		if err := applyNetNamespace(cmd); err != nil {
			_ = cfgRead.Close()
			_ = cfgWrite.Close()
			rmStage()
			cleanupDir()
			return nil, -1, err
		}
	}

	cont, err := containScript(cmd, true)
	if err != nil {
		_ = cfgRead.Close()
		_ = cfgWrite.Close()
		rmStage()
		cleanupDir()
		return nil, -1, fmt.Errorf("sandboxed execution unavailable: %w", err)
	}

	workerName := ""
	if acc != nil {
		workerName = acc.name
	}
	execCfg := sandboxExecConfig{
		Path:       binPath,
		Argv:       argv,
		Env:        sandboxUnixEnv(jobDir, workerName, spec),
		NoNewPrivs: true,
	}
	if !cont.resourceBounded() {
		limits := currentScriptLimits()
		execCfg.RLimitMem = limits.MaxMemoryBytes
		// RLIMIT_NPROC is per-UID across the whole machine: enforce it when
		// running as the dedicated unprivileged worker account (root daemon) or
		// when explicitly configured via RMM_SCRIPT_MAX_PROCESSES.
		if limits.MaxProcesses > 0 && (dropping || strings.TrimSpace(os.Getenv(envScriptMaxProcesses)) != "") {
			execCfg.RLimitProc = uint64(limits.MaxProcesses)
		}
	}
	rawCfg, err := json.Marshal(execCfg)
	if err != nil {
		cont.release()
		_ = cfgRead.Close()
		_ = cfgWrite.Close()
		rmStage()
		cleanupDir()
		return nil, -1, err
	}

	writeDone := make(chan struct{})
	started := false
	afterStart := func() error {
		started = true
		_ = cfgRead.Close()
		go func() {
			defer close(writeDone)
			_, _ = cfgWrite.Write(rawCfg)
			_ = cfgWrite.Close()
		}()
		return nil
	}
	cleanup := func() {
		_ = cfgRead.Close()
		if started {
			<-writeDone
		} else {
			_ = cfgWrite.Close()
		}
		cont.release()
		rmStage()
		cleanupDir()
	}
	return &preparedScript{cmd: cmd, cont: cont, afterStart: afterStart, cleanup: cleanup}, 0, nil
}

// runSandboxExec is the child side of prepareSandboxedRun. The kernel has
// already placed this process in its cgroup, process group, optional network
// namespace, and unprivileged UID/GID with empty supplementary groups. Here we
// apply PR_SET_NO_NEW_PRIVS (Linux) and fallback setrlimits, close the config
// pipe, and exec the target shell in-place.
func runSandboxExec() {
	die := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "sandboxed execution failed: "+format+"\n", args...)
		os.Exit(126)
	}
	pipe := os.NewFile(3, "sandbox-config")
	if pipe == nil {
		die("missing configuration descriptor")
	}
	raw, err := io.ReadAll(io.LimitReader(pipe, maxSandboxConfigBytes+1))
	_ = pipe.Close()
	if err != nil {
		die("read configuration: %v", err)
	}
	if len(raw) > maxSandboxConfigBytes {
		die("configuration exceeds budget")
	}
	var cfg sandboxExecConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		die("parse configuration: %v", err)
	}
	if cfg.Path == "" || len(cfg.Argv) == 0 {
		die("incomplete target command")
	}
	if cfg.NoNewPrivs {
		if err := applyNoNewPrivs(); err != nil {
			die("cannot set NO_NEW_PRIVS: %v", err)
		}
	}
	if err := applyRLimits(cfg.RLimitProc, cfg.RLimitMem); err != nil {
		die("cannot apply resource limits: %v", err)
	}
	if err := syscall.Exec(cfg.Path, cfg.Argv, cfg.Env); err != nil {
		if errors.Is(err, syscall.ENOENT) {
			fmt.Fprintf(os.Stderr, "sandboxed execution failed: %v\n", err)
			os.Exit(exitNoInterpreter)
		}
		die("exec %s: %v", cfg.Path, err)
	}
}
