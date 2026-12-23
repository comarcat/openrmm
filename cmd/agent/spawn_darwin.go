//go:build darwin

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/p1ngu/rmm/internal/e2e"
)

// remoteAgentLabel is the per-user LaunchAgent that owns desktop sessions, and
// the bundle identifier macOS keys the sidecar's privacy grants to. Reverse-DNS
// of a domain the project controls: the earlier com.openrmm.remote named a
// domain it does not own.
const remoteAgentLabel = "io.openrmm.remote"

// legacyRemoteAgentLabel is what endpoints installed before that rename carry.
const legacyRemoteAgentLabel = "com.openrmm.remote"

// launchctl runs /bin/launchctl; a variable so the tests can stand in for it.
var launchctl = func(args ...string) ([]byte, error) {
	return exec.Command("/bin/launchctl", args...).CombinedOutput()
}

func remoteAgentPlistPath(label string) string {
	return filepath.Join("/Library/LaunchAgents", label+".plist")
}

func remoteAgentPlist() string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>-session</string>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key><false/>
  <key>KeepAlive</key><false/>
  <key>ProcessType</key><string>Interactive</string>
</dict>
</plist>
`, remoteAgentLabel, sidecarExePath(""), sessionFilePath())
}

// ensureRemoteAgent keeps the LaunchAgent in step with the running agent. The
// installer writes it too, but agents update themselves and installers do not
// re-run: a label or a path that changes between versions would otherwise leave
// the endpoint with a job the daemon can no longer start.
func ensureRemoteAgent(uid string) error {
	retireLegacyRemoteAgent(uid)
	path := remoteAgentPlistPath(remoteAgentLabel)
	want := remoteAgentPlist()
	if current, err := os.ReadFile(path); err != nil || string(current) != want {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
		_ = os.Chown(path, 0, 0)
	}
	// Reload even when the plist did not change. launchd caches the executable's
	// Lightweight Code Requirement when the job is bootstrapped. Replacing an
	// ad-hoc signed bundle leaves that cache pointing at the previous CDHash and
	// kickstart then fails with OS_REASON_CODESIGNING ("needs LWCR update").
	_, _ = launchctl("bootout", "gui/"+uid+"/"+remoteAgentLabel)
	if out, err := launchctl("bootstrap", "gui/"+uid, path); err != nil {
		return fmt.Errorf("launchctl bootstrap %s: %w: %s", remoteAgentLabel, err, strings.TrimSpace(string(out)))
	}
	log.Printf("remote: refreshed the %s LaunchAgent", remoteAgentLabel)
	return nil
}

// retireLegacyRemoteAgent removes the LaunchAgent the previous bundle
// identifier left on the endpoint.
//
// Its privacy rows are not touched, because nothing here can: tccutil resolves
// an identifier through LaunchServices and refuses one whose app is gone ("No
// such bundle identifier", OSStatus -10814), which by now it always is. The
// reset this used to attempt never succeeded on any Mac. Only test machines
// ever ran that identifier; docs/08 has the job that does clear the rows.
func retireLegacyRemoteAgent(uid string) {
	path := remoteAgentPlistPath(legacyRemoteAgentLabel)
	if _, err := os.Stat(path); err != nil {
		return
	}
	_, _ = launchctl("bootout", "gui/"+uid+"/"+legacyRemoteAgentLabel)
	if err := os.Remove(path); err != nil {
		log.Printf("remote: remove %s: %v", path, err)
		return
	}
	log.Printf("remote: retired the %s LaunchAgent", legacyRemoteAgentLabel)
}

// launchSidecar starts the media sidecar. A file-transfer session has no UI and
// runs straight from the daemon, as root; a desktop session cannot.
//
// Two constraints rule out every way of spawning it from the daemon directly,
// and they pull in opposite directions. TCC grants are per user, so the process
// must run AS the console user for the operator's "Allow" to apply. And TCC
// judges a request by its RESPONSIBLE process, so nothing Apple-signed may sit
// in between: with sudo in the chain, tccd refuses to prompt at all ("Platform
// binary prompting is 'Deny'") and the sidecar is denied — on macOS 15 that
// surfaces first as local networking, where the relay dial fails with
// "no route to host". `launchctl asuser` alone avoids the platform binary but
// leaves the process as root, whose TCC database is not the one the operator
// granted in — capture then returns a black frame containing only the sidecar's
// own window.
//
// A LaunchAgent satisfies both: launchd starts it inside the user's session, as
// that user, with an identity of its own.
func launchSidecar(bin, relay, ticket string, extra ...string) error {
	_, err := launchSidecarForUID(bin, "", relay, ticket, extra...)
	return err
}

func launchSidecarForUID(bin, targetUID, relay, ticket string, extra ...string) (<-chan struct{}, error) {
	if len(extra) >= 2 && extra[0] == "-session" {
		srcPath := extra[1]
		raw, err := os.ReadFile(srcPath)
		if err != nil {
			return nil, err
		}
		var sp e2e.SessionParams
		if err := json.Unmarshal(raw, &sp); err != nil {
			_ = os.Remove(srcPath)
			return nil, err
		}
		if os.Geteuid() != 0 || sp.FilesOnly {
			return startDirectMonitored(bin, []string{"-session", srcPath})
		}
		_ = os.Remove(srcPath)
		uid := targetUID
		if uid == "" {
			uid, err = consoleUID()
			if err != nil {
				return nil, err
			}
		}
		if err := ensureRemoteAgent(uid); err != nil {
			return nil, err
		}
		return startSessionJobParamsMonitored(uid, sessionJobDir(), sp)
	}

	filesOnly := false
	noFiles := false
	noChat := false
	for _, arg := range extra {
		switch arg {
		case "-files":
			filesOnly = true
		case "-no-files":
			noFiles = true
		case "-no-chat":
			noChat = true
		}
	}
	if os.Geteuid() != 0 || filesOnly {
		return startDirectMonitored(bin, sidecarArgs(relay, ticket, extra))
	}

	uid := targetUID
	if uid == "" {
		var err error
		uid, err = consoleUID()
		if err != nil {
			return nil, err
		}
	}
	if err := ensureRemoteAgent(uid); err != nil {
		return nil, err
	}
	return startSessionJobParamsMonitored(uid, sessionJobDir(), e2e.SessionParams{
		Relay:     relay,
		Ticket:    ticket,
		FilesOnly: filesOnly,
		NoFiles:   noFiles,
		NoChat:    noChat,
	})
}

// sessionJobPrefix names the LaunchAgent job of one desktop session.
//
// Every session gets a job of its own. They used to share the one job above,
// restarted for each new session (kickstart -k), which killed the session
// already running: a guest's session ended the technician's it depends on,
// that ended the guest's, and the two kept replacing each other; two
// technicians on one Mac did the same. Privacy grants are not affected: macOS
// keys them to the app's code identity, not to the launchd label.
const sessionJobPrefix = remoteAgentLabel + ".session."

// sessionJobDir holds the session jobs' plists and parameter files: root's, so
// only root writes them; each parameter file is chowned to the session user.
func sessionJobDir() string {
	return filepath.Join(agentStateDir(), "remote-sessions")
}

// startSessionJob starts one session's sidecar as a new LaunchAgent job in the
// console user's session, leaving any other session running. Jobs of sessions
// that have ended are removed first.
func startSessionJob(uid, dir, relay, ticket string, filesOnly, noFiles, noChat bool) error {
	return startSessionJobParams(uid, dir, e2e.SessionParams{
		Relay:     relay,
		Ticket:    ticket,
		FilesOnly: filesOnly,
		NoFiles:   noFiles,
		NoChat:    noChat,
	})
}

func startSessionJobParams(uid, dir string, sp e2e.SessionParams) error {
	_, err := startSessionJobParamsMonitored(uid, dir, sp)
	return err
}

func startSessionJobParamsMonitored(uid, dir string, sp e2e.SessionParams) (<-chan struct{}, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	_ = os.Chown(dir, 0, 0)
	if err := os.Chmod(dir, 0o755); err != nil {
		return nil, err
	}
	reapSessionJobs(uid, dir)

	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	label := sessionJobPrefix + hex.EncodeToString(id[:])
	params := filepath.Join(dir, label+".json")
	plist := filepath.Join(dir, label+".plist")
	if err := writeSessionParamsFile(params, uid, sp); err != nil {
		return nil, err
	}
	if err := os.WriteFile(plist, []byte(sessionJobPlist(label, params)), 0o644); err != nil {
		_ = os.Remove(params)
		return nil, err
	}
	_ = os.Chown(plist, 0, 0)
	if out, err := launchctl("bootstrap", "gui/"+uid, plist); err != nil {
		_ = os.Remove(params)
		_ = os.Remove(plist)
		return nil, fmt.Errorf("launchctl bootstrap %s: %w: %s", label, err, strings.TrimSpace(string(out)))
	}
	// The LaunchAgent runs as the console user and cannot unlink files inside
	// root-owned 0755 sessionJobDir; unlink the one-time params file as root
	// once startup has finished so ek_priv never lingers until a future session.
	time.AfterFunc(2*time.Minute, func() { _ = os.Remove(params) })
	exited := make(chan struct{})
	go func(target string) {
		defer close(exited)
		if waitJobExit(func() bool {
			out, err := launchctl("print", target)
			return err == nil && strings.Contains(string(out), "state = running")
		}, 30*time.Second, 65*time.Minute, time.Second) {
			_ = os.Remove(params)
		}
	}("gui/" + uid + "/" + label)
	return exited, nil
}

// sessionJobPlist starts the sidecar as soon as the job is bootstrapped, once:
// it reads its parameters from params and deletes them.
func sessionJobPlist(label, params string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>-session</string>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><false/>
  <key>ProcessType</key><string>Interactive</string>
</dict>
</plist>
`, label, sidecarExePath(""), params)
}

// reapSessionJobs boots out the jobs of sessions whose sidecar is no longer
// running and deletes their files. A running one is left alone.
func reapSessionJobs(uid, dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-15 * time.Minute)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "consent-") && strings.HasSuffix(name, ".json") {
			if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		if strings.HasPrefix(name, "approval-pending-") {
			if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		if !strings.HasPrefix(name, sessionJobPrefix) || !strings.HasSuffix(name, ".plist") {
			continue
		}
		label := strings.TrimSuffix(name, ".plist")
		target := "gui/" + uid + "/" + label
		out, err := launchctl("print", target)
		if err == nil && strings.Contains(string(out), "state = running") {
			continue
		}
		if err == nil {
			_, _ = launchctl("bootout", target)
		}
		_ = os.Remove(filepath.Join(dir, name))
		_ = os.Remove(filepath.Join(dir, label+".json"))
	}
}

// startDirect is the non-GUI path: no session, no user switch.
func startDirect(bin string, args []string) error {
	_, err := startDirectMonitored(bin, args)
	return err
}

func startDirectMonitored(bin string, args []string) (<-chan struct{}, error) {
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Start() only reports that the exec succeeded. Waiting briefly turns an
	// immediate death into a launch failure the viewer can be told about,
	// instead of a session reported as started that never streams anything.
	exitedErr := make(chan error, 1)
	exited := make(chan struct{})
	go func() {
		exitedErr <- cmd.Wait()
		close(exited)
	}()
	select {
	case err := <-exitedErr:
		return nil, fmt.Errorf("sidecar exited immediately: %w", err)
	case <-time.After(1500 * time.Millisecond):
		return exited, nil
	}
}

func consoleUID() (string, error) {
	info, err := os.Stat("/dev/console")
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid == 0 {
		return "", fmt.Errorf("macOS remote desktop requires a logged-in console user")
	}
	return strconv.FormatUint(uint64(stat.Uid), 10), nil
}

// sessionFilePath is where the shared job (remoteAgentPlist) reads its
// parameters. The installer still writes that job, and earlier agents started
// every session through it; sessions now each get their own job and file
// (startSessionJob). Ownership, not the path, keeps a parameter file private:
// it is chowned to the session user and never readable by anyone else.
func sessionFilePath() string {
	return filepath.Join(agentStateDir(), "remote-session.json")
}

func agentStateDir() string {
	if exe, err := os.Executable(); err == nil && filepath.Dir(exe) != "" {
		if _, err := os.Stat("/etc/rmm-agent"); err == nil {
			return "/etc/rmm-agent"
		}
		return filepath.Dir(exe)
	}
	return "/etc/rmm-agent"
}

// writeSessionFile hands the LaunchAgent what its static plist cannot carry.
// The ticket is a credential, so it goes to a file owned by the session user
// with no group or world access — never an argument, which `ps` shows to
// everyone, and never an environment variable, which launchctl scopes globally.
func writeSessionFile(path, uid, relay, ticket string, filesOnly, noFiles, noChat bool) error {
	return writeSessionParamsFile(path, uid, e2e.SessionParams{
		Relay:     relay,
		Ticket:    ticket,
		FilesOnly: filesOnly,
		NoFiles:   noFiles,
		NoChat:    noChat,
	})
}

func writeSessionParamsFile(path, uid string, sp e2e.SessionParams) error {
	body, err := json.Marshal(sp)
	if err != nil {
		return err
	}
	_ = os.Remove(path)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return err
	}
	n, err := strconv.Atoi(uid)
	if err != nil {
		_ = os.Remove(path)
		return err
	}
	if err := os.Chown(path, n, -1); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("session file ownership: %w", err)
	}
	return nil
}

func approvalLockDir(baseDir string) string {
	if os.Geteuid() == 0 {
		dir := sessionJobDir()
		_ = os.MkdirAll(dir, 0o755)
		_ = os.Chown(dir, 0, 0)
		_ = os.Chmod(dir, 0o755)
		return dir
	}
	dir := filepath.Join(baseDir, "approval-locks")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

func createApprovalPendingMarker(lockDir string) (func(), error) {
	if lockDir == "" {
		return nil, errors.New("no approval lock directory")
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	path := filepath.Join(lockDir, "approval-pending-"+hex.EncodeToString(id[:]))
	mode := os.FileMode(0o600)
	if os.Geteuid() == 0 {
		mode = 0o644 // readable by console-user LaunchAgent sidecars, writable only by root
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	if os.Geteuid() == 0 {
		_ = os.Chown(path, 0, 0)
	}
	return func() { _ = os.Remove(path) }, nil
}

// resolveApprovalIdentity resolves the console user and UID once so
// createConsentResultFileForUID and launchSidecarForUID always target the exact
// same macOS user without a fast-user-switching TOCTOU race.
func resolveApprovalIdentity() (userName, uid string) {
	if os.Geteuid() != 0 {
		return currentLoggedInUser(), ""
	}
	id, err := consoleUID()
	if err != nil {
		return "", ""
	}
	u, err := user.LookupId(id)
	if err != nil || u == nil {
		return "", ""
	}
	return u.Username, id
}

// createConsentResultFile pre-creates an empty 0600 file owned by the console
// user inside the root-owned 0755 sessionJobDir so the macOS LaunchAgent
// sidecar can write its one-shot consent outcome and the root daemon can read
// and remove it without ever writing inside the signed .app bundle.
func createConsentResultFile(baseDir string) (string, func(), error) {
	return createConsentResultFileForUID(baseDir, "")
}

func createConsentResultFileForUID(baseDir, targetUID string) (string, func(), error) {
	dir := baseDir
	uid := targetUID
	if os.Geteuid() == 0 {
		if uid == "" {
			var err error
			uid, err = consoleUID()
			if err != nil {
				return "", func() {}, err
			}
		}
		dir = sessionJobDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", func() {}, err
		}
		_ = os.Chown(dir, 0, 0)
		_ = os.Chmod(dir, 0o755)
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", func() {}, err
	}
	path := filepath.Join(dir, "consent-"+hex.EncodeToString(id[:])+".json")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", func() {}, err
	}
	if uid != "" {
		n, err := strconv.Atoi(uid)
		if err != nil {
			_ = os.Remove(path)
			return "", func() {}, err
		}
		if err := os.Chown(path, n, -1); err != nil {
			_ = os.Remove(path)
			return "", func() {}, err
		}
	}
	return path, func() { _ = os.Remove(path) }, nil
}
