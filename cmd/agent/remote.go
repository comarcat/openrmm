package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
)

const (
	minSidecarVersionE2E            = "0.19.0"
	minSidecarVersionRemoteApproval = "0.20.0"
)

// currentLoggedInUser is swapped in tests to exercise fail-closed no-user gating.
var currentLoggedInUser = interactiveApprovalUser

// sidecarRefresh serializes sidecar refreshes so two near-simultaneous sessions
// don't race on the temp file.
var sidecarRefresh sync.Mutex

// startRemoteSession launches the media sidecar (cmd/rmm-remote) for a remote
// session. The sidecar — not the agent — captures the screen and injects input,
// so it runs as a separate process (and can live in the interactive user
// session; the agent runs as a session-0 service, which cannot capture the
// desktop). This is a swappable integration point: replace the sidecar binary
// and nothing here changes.
func (a *agent) startRemoteSession(rs protocol.RemoteStartMsg) {
	relay, ticket := a.relayForStart(rs)
	if relay == "" {
		log.Print("remote: invalid configured relay origin")
		return
	}
	allowFiles := rs.AllowFiles == nil || *rs.AllowFiles
	requireApproval := rs.RequireApproval && rs.Kind != protocol.RemoteKindFiles && rs.GuestMode == ""
	endpointUser := ""
	if requireApproval {
		endpointUser = currentLoggedInUser()
		if endpointUser == "" {
			log.Printf("remote: denying session %s (approval required, no interactive user signed in)", rs.SessionID)
			a.queue(protocol.MsgRemoteConsent, protocol.RemoteConsentMsg{
				SessionID: rs.SessionID,
				Decision:  models.RemoteConsentNoUser,
			})
			a.reportRemoteConsentOutcome(rs, models.RemoteConsentNoUser, "No user is signed in to approve remote access.")
			return
		}
	}
	bin, err := a.ensureSidecar()
	if err != nil {
		log.Printf("remote: sidecar unavailable: %v", err)
		a.reportRemoteFailure(rs, fmt.Sprintf("this endpoint could not prepare the remote module: %v", err))
		return
	}
	supportsApproval := sidecarSupportsRemoteApproval(bin)
	if requireApproval && !supportsApproval {
		msg := fmt.Sprintf("this device's remote module must be updated to %s or later before starting an approval-gated remote session", minSidecarVersionRemoteApproval)
		log.Printf("remote: %s", msg)
		a.queue(protocol.MsgRemoteConsent, protocol.RemoteConsentMsg{
			SessionID:    rs.SessionID,
			Decision:     models.RemoteConsentUnsupported,
			EndpointUser: endpointUser,
		})
		a.reportRemoteConsentOutcome(rs, models.RemoteConsentUnsupported, msg)
		return
	}
	if rs.E2E && !sidecarSupportsE2E(bin) {
		msg := fmt.Sprintf("this endpoint's remote module predates end-to-end encryption (%s+ required); publish the updated sidecar to /dl", minSidecarVersionE2E)
		log.Printf("remote: %s", msg)
		a.reportRemoteFailure(rs, msg)
		return
	}
	var chatLogoPNG, chatTechName, companyName, lockDir string
	baseDir := os.TempDir()
	if a.statePath != "" {
		baseDir = filepath.Dir(a.statePath)
	}
	if supportsApproval && rs.Kind != protocol.RemoteKindFiles {
		// Only pass branding and approval-lock fields to 0.20.0+ sidecars;
		// older 0.19 sidecars cap -session files at 16 KiB and do not support them.
		lockDir = approvalLockDir(baseDir)
		if rs.GuestMode == "" {
			chatLogoPNG = a.syncChatLogoCache(rs.ChatLogoSHA256, rs.ChatLogoPNG)
			chatTechName = rs.ChatTechName
			companyName = rs.ChatCompanyName
		}
	}
	needsSessionFile := rs.E2E || requireApproval || (supportsApproval && rs.Kind != protocol.RemoteKindFiles)
	if needsSessionFile && (rs.E2E || requireApproval || supportsApproval) {
		var consentPath, targetUID string
		consentCleanup := func() {}
		if requireApproval {
			// Re-resolve the console user right before staging IPC files and
			// launching the sidecar (ensureSidecar may have downloaded a new
			// binary) so ownership, launch UID, and audit attribution stay bound
			// to the same interactive user.
			endpointUser, targetUID = resolveApprovalIdentity()
			if endpointUser == "" {
				log.Printf("remote: denying session %s (approval required, console user left before launch)", rs.SessionID)
				a.queue(protocol.MsgRemoteConsent, protocol.RemoteConsentMsg{
					SessionID: rs.SessionID,
					Decision:  models.RemoteConsentNoUser,
				})
				a.reportRemoteConsentOutcome(rs, models.RemoteConsentNoUser, "No user is signed in to approve remote access.")
				return
			}
			consentPath, consentCleanup, err = createConsentResultFileForUID(baseDir, targetUID)
			if err != nil {
				log.Printf("remote: could not prepare consent IPC file: %v", err)
				a.reportRemoteFailure(rs, fmt.Sprintf("this endpoint could not prepare approval state: %v", err))
				return
			}
			// The marker stops other open sessions from clicking Allow on this
			// prompt, so no prompt is shown without it.
			markerCleanup, err := createApprovalPendingMarker(lockDir)
			if err != nil {
				consentCleanup()
				log.Printf("remote: could not mark the approval as pending: %v", err)
				a.reportRemoteFailure(rs, fmt.Sprintf("this endpoint could not prepare approval state: %v", err))
				return
			}
			prevCleanup := consentCleanup
			consentCleanup = func() {
				markerCleanup()
				prevCleanup()
			}
		}
		sessionFile, err := a.writeSessionParamsFile(rs, relay, ticket, allowFiles, requireApproval, chatTechName, companyName, chatLogoPNG, consentPath, lockDir)
		if err != nil {
			consentCleanup()
			log.Printf("remote: could not stage session parameters: %v", err)
			a.reportRemoteFailure(rs, fmt.Sprintf("this endpoint could not prepare session parameters: %v", err))
			return
		}
		sidecarExited, err := launchSidecarForUID(bin, targetUID, "", "", "-session", sessionFile)
		if err != nil {
			_ = os.Remove(sessionFile)
			consentCleanup()
			log.Printf("remote: failed to start sidecar: %v", err)
			a.reportRemoteFailure(rs, fmt.Sprintf("this endpoint could not start the remote module: %v", err))
			return
		}
		if requireApproval {
			go a.watchConsentResultWithExit(rs.SessionID, consentPath, endpointUser, rs.ApprovalTimeoutSec, sidecarExited, consentCleanup)
		}
		return
	}
	// Kind "files" runs the sidecar in file-transfer-only mode (no screen
	// capture); "desktop" (or empty) is the media engine. Desktop sessions can
	// additionally disable in-band file transfer when the operator lacks permission.
	var extra []string
	if rs.Kind == protocol.RemoteKindFiles {
		extra = append(extra, "-files")
		log.Printf("remote: launching sidecar (file-transfer only) for session %s", rs.SessionID)
	} else {
		log.Printf("remote: launching media sidecar for session %s", rs.SessionID)
	}
	if rs.Kind != protocol.RemoteKindFiles && !allowFiles {
		extra = append(extra, "-no-files")
	}
	// A guest's session: the server carries its chat to the technician's
	// session, so a window of its own would be a second one that reaches nobody.
	if rs.Kind != protocol.RemoteKindFiles && rs.NoChat {
		if sidecarSupportsNoChat(bin) {
			extra = append(extra, "-no-chat")
		} else {
			log.Printf("remote: cached sidecar predates -no-chat; it opens its chat window")
		}
	}
	// launchSidecar is per-OS: on Windows it spawns into the interactive user
	// session (CreateProcessAsUser) so a session-0 service can still capture the
	// desktop, falling back to a direct launch; elsewhere it's a plain exec.
	if ticket != "" && !sidecarSupportsTicket(bin) {
		// A cached pre-ticket sidecar cannot parse -ticket. Keep this agent-only
		// bridge during rollout; browser viewers never receive a URL ticket.
		log.Printf("remote: cached sidecar needs the legacy agent relay handshake")
		relay = a.legacyRelayURL(ticket)
		ticket = ""
	}
	if err := launchSidecar(bin, relay, ticket, extra...); err != nil {
		log.Printf("remote: failed to start sidecar: %v", err)
		a.reportRemoteFailure(rs, fmt.Sprintf("this endpoint could not start the remote module: %v", err))
	}
}

// reportRemoteFailure tells the waiting technician why no screen is coming. The
// sidecar is the only peer that ever reaches the relay, so when it cannot be
// prepared or launched nothing at all connects and the viewer shows a black
// canvas until the pairing times out — with nothing to act on. Taking the
// sidecar's place on the relay for one message turns that into a stated reason.
// Best effort by design: a failure to report must not mask the original one.
func (a *agent) reportRemoteFailure(rs protocol.RemoteStartMsg, text string) {
	a.reportRemoteRelayFrame(rs, map[string]string{"t": "notice", "text": text})
}

func (a *agent) reportRemoteConsentOutcome(rs protocol.RemoteStartMsg, decision, text string) {
	a.reportRemoteRelayFrame(rs, map[string]string{"t": "consent_result", "decision": decision, "text": text})
}

func (a *agent) reportRemoteRelayFrame(rs protocol.RemoteStartMsg, payload any) {
	relay, ticket := a.relayForStart(rs)
	if relay == "" {
		return
	}
	var headers http.Header
	if ticket != "" {
		headers = http.Header{"Authorization": []string{"Remote-Agent " + ticket}}
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 10 * time.Second
	rawConn, _, err := dialer.Dial(relay, headers)
	if err != nil {
		log.Printf("remote: could not report the failure to the viewer: %v", err)
		return
	}
	defer rawConn.Close()
	var conn e2e.WSConn = rawConn
	if rs.E2E {
		priv, pub, idErr := a.ensureDeviceIdentity()
		if idErr != nil {
			log.Printf("remote: could not load E2E identity for failure notice: %v", idErr)
			return
		}
		a.mu.Lock()
		agentID := a.st.AgentID
		a.mu.Unlock()
		hs, hsErr := e2e.NewAgentHandshakeFromIdentity(rs.SessionID, agentID, rs.Kind, rs.GuestMode, rs.ViewerKey, priv, pub, 5*time.Minute)
		if hsErr != nil {
			return
		}
		e2eConn, err := e2e.HandshakeAgent(rawConn, hs)
		if err != nil {
			log.Printf("remote: E2E handshake for failure notice failed: %v", err)
			return
		}
		conn = e2eConn
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_ = rawConn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = conn.WriteMessage(websocket.TextMessage, b)
}

func (a *agent) relayForStart(rs protocol.RemoteStartMsg) (relay, ticket string) {
	if rs.AgentTicket == "" && rs.Token != "" {
		return a.legacyRelayURL(rs.Token), ""
	}
	return a.relayURL(rs.SessionID), rs.AgentTicket
}

// relayURL puts the session identifier in the URL. The ticket is sent in the
// WebSocket handshake.
func (a *agent) relayURL(sessionID string) string {
	return a.remoteRelayURL(url.Values{"role": {"agent"}, "session": {sessionID}})
}

func (a *agent) legacyRelayURL(ticket string) string {
	return a.remoteRelayURL(url.Values{"role": {"agent"}, "token": {ticket}})
}

// remoteRelayURL builds the relay address using the configured control origin.
// Start messages supply handshake values. They do not select the destination.
func (a *agent) remoteRelayURL(query url.Values) string {
	origin, err := url.Parse(a.wsURL)
	if err != nil || origin.Hostname() == "" || origin.User != nil ||
		(origin.Scheme != "ws" && origin.Scheme != "wss") {
		return ""
	}
	relay := url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: "/ws/remote", RawQuery: query.Encode()}
	return relay.String()
}

func sidecarSupportsTicket(path string) bool {
	return exec.Command(path, "-print-version").Run() == nil
}

// sidecarSupportsNoChat asks the sidecar for its version with -no-chat set: one
// that does not know the flag refuses it and exits non-zero.
func sidecarSupportsNoChat(path string) bool {
	return exec.Command(path, "-no-chat", "-print-version").Run() == nil
}

func sidecarSupportsE2E(path string) bool {
	v, err := binaryVersion(path)
	if err != nil {
		return false
	}
	return models.AgentVersionAtLeast(v, minSidecarVersionE2E)
}

func sidecarSupportsRemoteApproval(path string) bool {
	v, err := binaryVersion(path)
	if err != nil {
		return false
	}
	return models.AgentVersionAtLeast(v, minSidecarVersionRemoteApproval)
}

func (a *agent) writeE2ESessionFile(rs protocol.RemoteStartMsg, relay, ticket string, allowFiles bool) (string, error) {
	return a.writeSessionParamsFile(rs, relay, ticket, allowFiles, false, "", "", "", "", "")
}

func (a *agent) writeSessionParamsFile(rs protocol.RemoteStartMsg, relay, ticket string, allowFiles, requireApproval bool, chatTechName, companyName, chatLogoPNG, consentResultPath, lockDir string) (string, error) {
	timeoutSec := rs.ApprovalTimeoutSec
	if requireApproval && timeoutSec <= 0 {
		timeoutSec = models.DefaultRemoteApprovalTimeoutSec
	}
	params := e2e.SessionParams{
		Relay:              relay,
		Ticket:             ticket,
		FilesOnly:          rs.Kind == protocol.RemoteKindFiles,
		NoFiles:            rs.Kind != protocol.RemoteKindFiles && !allowFiles,
		NoChat:             rs.Kind != protocol.RemoteKindFiles && rs.NoChat,
		SessionID:          rs.SessionID,
		Kind:               e2e.NormalizeKind(rs.Kind),
		GuestMode:          rs.GuestMode,
		RequireApproval:    requireApproval,
		ApprovalTimeoutSec: timeoutSec,
		RequesterName:      models.CleanRemoteDisplayName(rs.RequesterName),
		ChatTechName:       models.CleanRemoteDisplayName(chatTechName),
		ChatCompanyName:    models.CleanRemoteDisplayName(companyName),
		ChatLogoPNG:        chatLogoPNG,
		ConsentResultPath:  consentResultPath,
		ApprovalLockDir:    lockDir,
	}
	if rs.E2E {
		priv, pub, err := a.ensureDeviceIdentity()
		if err != nil {
			return "", err
		}
		a.mu.Lock()
		agentID := a.st.AgentID
		a.mu.Unlock()
		if agentID == "" {
			return "", errors.New("missing agent_id")
		}
		hs, err := e2e.NewAgentHandshakeFromIdentity(rs.SessionID, agentID, rs.Kind, rs.GuestMode, rs.ViewerKey, priv, pub, 5*time.Minute)
		if err != nil {
			return "", err
		}
		params.E2E = true
		params.AgentID = agentID
		params.Kind = hs.Kind
		params.EKPriv = hs.EKPriv
		params.ViewerKey = hs.ViewerKey
		params.IKPub = hs.IKPub
		params.Exp = hs.Exp
		params.SigDel = hs.SigDel
	}
	body, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	baseDir := os.TempDir()
	if a.statePath != "" {
		baseDir = filepath.Dir(a.statePath)
	}
	// A fresh directory inherits the protected install directory's ACL on
	// Windows. Never reuse a directory left by an earlier installation.
	dir, err := os.MkdirTemp(baseDir, "remote-session-")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "parameters.json")
	cleanup := func() {
		_ = os.Remove(path)
		_ = os.Remove(dir)
	}
	if err := protectE2ESessionDir(dir); err != nil {
		cleanup()
		return "", err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		cleanup()
		return "", err
	}
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		cleanup()
		return "", err
	}
	// Clean up even if a child crashes before consuming its parameters.
	time.AfterFunc(2*time.Minute, cleanup)
	return path, nil
}

func sidecarArgs(relay, ticket string, extra []string) []string {
	if len(extra) >= 2 && extra[0] == "-session" {
		return extra
	}
	args := []string{"-relay", relay}
	if ticket != "" {
		args = append(args, "-ticket", ticket)
	}
	return append(args, extra...)
}

func sidecarName() string {
	if runtime.GOOS == "windows" {
		return "rmm-remote.exe"
	}
	return "rmm-remote"
}

// ensureSidecar returns the sidecar path, downloading it next to the agent
// binary from the server's /dl endpoint if it is not already present.
//
// Check the published version before starting a session on every OS. A
// background-only refresh made the first Linux session silently use stale UI
// and input capabilities even after an operator had published an update.
func (a *agent) ensureSidecar() (string, error) {
	sidecarRefresh.Lock()
	defer sidecarRefresh.Unlock()
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	path := sidecarExePath(filepath.Dir(exe))
	src := a.httpBase() + "/dl/" + sidecarDownloadName(filepath.Dir(a.statePath))
	// Kept beside the agent even when the sidecar is not: on macOS the bundle is
	// replaced wholesale, and a marker inside it would go with the old copy.
	etagPath := filepath.Join(filepath.Dir(exe), sidecarName()+".etag")

	if _, err := os.Stat(path); err == nil {
		// All platforms: a newly opened session must use the published build.
		remoteTag := remoteETag(src)
		installedTag := readETag(etagPath)
		if remoteTag == "" || remoteTag == installedTag {
			return path, nil
		}
		log.Printf("remote: %s changed on server (installed etag %s, published %s); refreshing", filepath.Base(src), orNone(installedTag), remoteTag)
		if err := a.fetchSidecar(src, path, etagPath, remoteTag); err != nil {
			// A failed update must not take away working remote access. Keep the
			// published ETag unmatched so the next session can retry the update.
			if _, statErr := os.Stat(path); statErr == nil {
				log.Printf("remote: update refused; keeping installed sidecar: %v", err)
				return path, nil
			}
			return "", err
		}
		return path, nil
	}
	// No cached sidecar (first session): must download before we can launch.
	log.Printf("remote: downloading sidecar from %s", src)
	if err := a.fetchSidecar(src, path, etagPath, remoteETag(src)); err != nil {
		return "", err
	}
	return path, nil
}

// fetchSidecar downloads, signature-verifies, and atomically installs the
// sidecar, recording its ETag for the cache comparison above.
func (a *agent) fetchSidecar(src, path, etagPath, remoteTag string) error {
	exeDir, err := os.Executable()
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(exeDir), sidecarName()+".new")
	_ = os.Remove(tmp)
	started := time.Now()
	if err := download(src, tmp); err != nil {
		return err
	}
	if info, err := os.Stat(tmp); err == nil {
		log.Printf("remote: downloaded %s (%d bytes) in %s", filepath.Base(src), info.Size(), time.Since(started).Round(time.Millisecond))
	}
	// Verified before anything is unpacked: untrusted archives are never opened.
	if err := enforceArtifactSignature(src, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	candidate, commit, cleanup, err := stageSidecar(tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Reported, not enforced: an identity change costs the operator one re-grant,
	// while refusing the update would freeze the module at the installed version
	// for as long as the build identity keeps changing.
	if err := validateSidecarCandidate(path, candidate); err != nil {
		log.Printf("remote: %v; macOS privacy permissions may have to be granted again", err)
	}
	candidateVersion, err := binaryVersion(candidate)
	if err != nil {
		if quarantined(candidate) {
			return errQuarantined(candidate)
		}
		cleanup()
		return fmt.Errorf("sidecar validation failed: %w", err)
	}
	if currentVersion, err := binaryVersion(path); err == nil {
		if err := validateUpgradeVersion(currentVersion, candidateVersion); err != nil {
			cleanup()
			return fmt.Errorf("sidecar update refused: %w", err)
		}
	}
	if err := commit(path); err != nil {
		if quarantined(candidate) {
			return errQuarantined(candidate)
		}
		cleanup()
		return err
	}
	if remoteTag != "" {
		_ = os.WriteFile(etagPath, []byte(remoteTag), 0o644)
	}
	log.Printf("remote: sidecar %s installed from %s", candidateVersion, filepath.Base(src))
	return nil
}

// orNone keeps an empty value visible in a log line instead of leaving a gap.
func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// quarantined reports that the module we just downloaded is no longer on disk.
// Endpoint security software deletes unsigned executables that a service writes
// and then runs — Windows Defender does exactly this to rmm-remote.exe.new, and
// it does it to every retry, so the session fails forever rather than once. The
// bare "file not found" that surfaces otherwise points at nothing.
func quarantined(tmp string) bool {
	_, err := os.Stat(tmp)
	return errors.Is(err, os.ErrNotExist)
}

func errQuarantined(tmp string) error {
	return fmt.Errorf("the downloaded remote module disappeared before it could be validated (%s); "+
		"endpoint security software most likely quarantined it — exclude the agent directory or sign the binary", tmp)
}

// remoteETag returns the ETag of a URL via HEAD, or "" if unknown.
func remoteETag(src string) string {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Head(src)
	if err != nil {
		return ""
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	return resp.Header.Get("ETag")
}

func readETag(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

// httpBase derives the server's HTTP origin from the agent WebSocket URL.
func (a *agent) httpBase() string {
	u, err := url.Parse(a.wsURL)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "wss":
		u.Scheme = "https"
	default:
		u.Scheme = "http"
	}
	u.Path, u.RawQuery = "", ""
	return u.String()
}

func download(src, dst string) error {
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(src)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", src, resp.StatusCode)
	}
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(tmp, dst)
}
