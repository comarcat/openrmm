// Command rmm-remote is the native remote-desktop media sidecar.
//
// The RMM agent launches it on a remote_start: it dials the server relay
// (/ws/remote?role=agent), streams the screen as tile-delta video frames
// (binary WS messages; see encoder.go), and injects the input events it
// receives from the viewer (text WS messages, JSON). It is a SEPARATE process
// from the agent on purpose — capture/encode is per-OS while everything else
// (agent / relay / viewer) stays unchanged. Keeping it separate also lets it
// run in the interactive user session (the agent runs as a session-0 service,
// which cannot capture the user's desktop) and keeps the agent CGO-free.
//
// The video codec (encoder.go) is CGO-free and OS-agnostic: it diffs the
// captured RGBA frame in tiles and sends only what changed, so each platform
// only needs a native capturer (Windows GDI today, X11 next) — no fork.
//
// Relay wire format (both directions ride the existing relay, which just
// pipes frames between the two peers):
//
//	agent  -> viewer : binary message = a tile-delta video frame (encoder.go)
//	viewer -> agent  : text message   = a JSON input event, one of
//	    {"t":"m","x":0.5,"y":0.5}                 mouse move (normalized 0..1)
//	    {"t":"b","x":..,"y":..,"button":0,"down":true}  mouse button
//	    {"t":"w","dy":120}                        wheel (browser deltaY)
//	    {"t":"k","code":65,"down":true}           key (browser keyCode ~= VK)
//	    {"t":"cad"}                                   secure-attention equivalent (⌘⌥Esc on macOS)
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/models"
)

func main() {
	relay := flag.String("relay", os.Getenv("RMM_RELAY_URL"), "relay WebSocket URL (role=agent)")
	ticket := flag.String("ticket", os.Getenv("RMM_RELAY_TICKET"), "single-use relay ticket")
	printVer := flag.Bool("print-version", false, "print the sidecar version and exit")
	filesOnly := flag.Bool("files", false, "file-transfer-only mode: no screen capture/streaming")
	noFiles := flag.Bool("no-files", false, "disable in-band file transfer in desktop mode")
	noChat := flag.Bool("no-chat", false, "open no chat window for the person at the machine (a guest's session)")
	session := flag.String("session", "", "read the session parameters from this file and delete it (macOS LaunchAgent)")
	flag.Parse()
	if *printVer {
		fmt.Println(remoteVersion)
		return
	}
	// The sidecar is launched with CREATE_NO_WINDOW, so log to a file next to the
	// binary for diagnostics (why a session ends, capture errors, ...).
	// Microsecond timestamps make the startup breakdown (dial → X11 attach →
	// first frame) legible when chasing "time to first frame".
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	openLog()
	// Before the check below, not after: this is what supplies the relay URL.
	// A LaunchAgent's plist is static while a relay URL and a single-use ticket
	// are not, so the agent leaves them in a file owned by the session user and
	// kickstarts the job. Reading them here also keeps the ticket out of the
	// process arguments, where `ps` shows it to every user on the machine.
	var sp sessionParams
	if *session != "" {
		p, err := readSessionFile(*session)
		if err != nil {
			log.Fatalf("rmm-remote: session file: %v", err)
		}
		sp = p
		*relay, *ticket, *filesOnly, *noFiles, *noChat = p.Relay, p.Ticket, p.FilesOnly, p.NoFiles, p.NoChat
	}
	if err := runMain(*relay, *ticket, *filesOnly, *noFiles, *noChat, sp); err != nil {
		log.Fatalf("rmm-remote: %v", err)
	}
}

func runMain(relay, ticket string, filesOnly, noFiles, noChat bool, sp sessionParams) error {
	isGuest := sp.GuestMode != ""
	requireApproval := !filesOnly && !isGuest && sp.RequireApproval
	// Ensure any early failure (dial error, E2E handshake abort, consent_pending
	// write failure) still notifies rmm-agent so approval-pending-* is removed
	// immediately instead of locking out input for 11 minutes.
	if requireApproval && sp.ConsentResultPath != "" {
		defer func() {
			if !consentOutcomeWritten.Load() {
				_ = writeConsentResultFile(sp.ConsentResultPath, "canceled")
			}
		}()
	}
	if relay == "" {
		return errors.New("-relay (or RMM_RELAY_URL) is required")
	}
	exe, _ := os.Executable()
	log.Printf("rmm-remote %s starting (pid %d, %s, %s)", remoteVersion, os.Getpid(), platformDetail(), bundleIdentity(exe))

	var headers http.Header
	if ticket != "" {
		headers = http.Header{"Authorization": []string{"Remote-Agent " + ticket}}
	} else {
		// Agents released before the ticket handshake pass their one-time agent
		// ticket in the legacy relay URL. Keep this path only for rolling upgrades;
		// current agents always send the ticket in Authorization.
		log.Printf("rmm-remote: using legacy relay handshake during agent upgrade")
	}
	// Five attempts over under four seconds: enough for macOS to finish
	// refreshing its Local Network cache after an update, short enough that a
	// relay that is really unreachable still fails promptly.
	rawConn, err := retryDial(func() (*websocket.Conn, error) {
		c, _, err := websocket.DefaultDialer.Dial(relay, headers)
		return c, err
	}, func(err error) bool { return dialRetryable(runtime.GOOS, err) }, 5, 250*time.Millisecond, time.Sleep, log.Printf)
	if err != nil {
		return fmt.Errorf("dial relay: %w%s", err, dialHint(runtime.GOOS, err))
	}
	defer rawConn.Close()

	var conn e2e.WSConn = rawConn
	if sp.E2E {
		e2eConn, err := e2e.HandshakeAgent(rawConn, e2e.AgentHandshakeOpts{
			SessionID: sp.SessionID,
			AgentID:   sp.AgentID,
			Kind:      sp.Kind,
			GuestMode: sp.GuestMode,
			EKPriv:    sp.EKPriv,
			ViewerKey: sp.ViewerKey,
			IKPub:     sp.IKPub,
			Exp:       sp.Exp,
			SigDel:    sp.SigDel,
		})
		if err != nil {
			return fmt.Errorf("e2e handshake: %w", err)
		}
		conn = e2eConn
	}

	run := runMedia
	if filesOnly {
		run = runFilesOnly // file transfer without screen capture
	}
	logoPNG, logoImg := decodeCustomLogo(sp.ChatLogoPNG)
	opts := sessionOptions{
		allowFiles:         !noFiles && !isGuest,
		chat:               !noChat && !isGuest,
		clipboard:          !isGuest,
		banner:             !filesOnly && !isGuest,
		requireApproval:    requireApproval,
		approvalTimeoutSec: sp.ApprovalTimeoutSec,
		requesterName:      sp.RequesterName,
		chatTechName:       sp.ChatTechName,
		chatCompanyName:    models.CleanRemoteDisplayName(sp.ChatCompanyName),
		chatLogoPNG:        logoPNG,
		chatLogoImg:        logoImg,
		consentResultPath:  sp.ConsentResultPath,
		approvalLockDir:    sp.ApprovalLockDir,
	}
	if filesOnly {
		opts.allowFiles = !isGuest
	}
	if err := runPlatformUI(!filesOnly, func() error {
		sessionConn := conn
		if opts.requireApproval {
			nextConn, approved, err := awaitEndUserApproval(conn, opts)
			if err != nil {
				return err
			}
			if !approved {
				return nil
			}
			sessionConn = nextConn
		}
		err := run(sessionConn, opts)
		switch {
		case errors.Is(err, errEndedByUser):
			closeEndedByUser(rawConn, sessionConn)
		case errors.Is(err, errApproverLeft):
			tellApproverLeft(rawConn, sessionConn)
		}
		return err
	}); err != nil {
		log.Printf("rmm-remote: session ended: %v", err)
	}
	return nil
}

const remoteVersion = "0.20.0"

// sessionOptions is what the agent asked of one session.
type sessionOptions struct {
	allowFiles bool // in-band file transfer
	// chat is the chat window for the person at the machine. A guest's session
	// has none: the server carries the guest's chat to the technician's
	// session, whose window is the one conversation.
	chat bool
	// clipboard mirrors the host clipboard and accepts remote paste events;
	// disabled in guest sessions.
	clipboard bool
	// banner shows the subtle top-center "Remote session active" pill on the
	// endpoint screen during active technician desktop sessions.
	banner bool
	// requireApproval blocks capture/input/clipboard/files/chat until the local
	// user explicitly clicks Allow on the native approval prompt.
	requireApproval    bool
	approvalTimeoutSec int
	requesterName      string
	chatTechName       string
	chatCompanyName    string // shown next to the logo in the chat and the approval
	chatLogoPNG        []byte
	chatLogoImg        *image.NRGBA
	consentResultPath  string
	approvalLockDir    string
}

// sessionParams is what the agent hands to a sidecar via -session.
type sessionParams = e2e.SessionParams

// readSessionFile reads the one-time parameters from a single handle. Never
// reopen the pathname for writing during cleanup: truncating the already-open
// descriptor before closing wipes ek_priv and relay tickets immediately even
// when os.Remove later fails (e.g., macOS LaunchAgent inside a root-owned 0755
// dir), and closing before os.Remove lets Windows unlink the file without a
// sharing violation.
func readSessionFile(path string) (sessionParams, error) {
	var p sessionParams
	f, writable, err := openSessionFileForConsume(path)
	if err != nil {
		return p, err
	}
	const maxSessionParams = 64 << 10
	b, err := io.ReadAll(io.LimitReader(f, maxSessionParams+1))
	if writable {
		_ = f.Truncate(0)
		_ = f.Sync()
	}
	_ = f.Close()
	_ = os.Remove(path)
	if err != nil {
		return p, err
	}
	if len(b) > maxSessionParams {
		return p, fmt.Errorf("session parameters exceed %d bytes", maxSessionParams)
	}

	if err := json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if p.Relay == "" {
		return p, fmt.Errorf("no relay URL")
	}
	return p, nil
}

// openLog points the logger at a file, because the sidecar is started with no
// console: on Windows with CREATE_NO_WINDOW, and by launchd or a service with
// stdout on /dev/null.
//
// The fallback is not decoration. The same binary runs as root for a
// file-transfer session and as the console user for a desktop one, so a log
// created by the first is unwritable by the second — which is how a macOS
// session came to leave no trace at all, not even its first line, while we were
// looking for a capture problem that did not exist.
func openLog() {
	paths := []string{}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		// Never inside an .app. A signed bundle seals its contents, so adding a
		// file invalidates the signature — and on macOS an invalid signature
		// costs every privacy grant the bundle holds. Writing one log line there
		// turned a working session back into a black screen.
		if !strings.Contains(filepath.ToSlash(dir), ".app/Contents/") {
			paths = append(paths, filepath.Join(dir, "rmm-remote.log"))
		}
	}
	// Exists on macOS only, which is the platform that needs somewhere better
	// than the temp directory; elsewhere the check simply fails and is skipped.
	if home, err := os.UserHomeDir(); err == nil {
		logs := filepath.Join(home, "Library", "Logs")
		if info, err := os.Stat(logs); err == nil && info.IsDir() {
			paths = append(paths, filepath.Join(logs, "rmm-remote.log"))
		}
	}
	paths = append(paths, filepath.Join(os.TempDir(), "rmm-remote.log"))
	for _, p := range paths {
		rotateLog(p, maxLogBytes)
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o666); err == nil {
			log.SetOutput(f)
			return
		}
	}
}
