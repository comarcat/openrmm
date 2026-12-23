package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/protocol"
)

func TestSyncChatLogoCache(t *testing.T) {
	dir := t.TempDir()
	a := &agent{statePath: filepath.Join(dir, "state.json")}

	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-normalized-logo")
	sum := sha256.Sum256(pngBytes)
	shaHex := hex.EncodeToString(sum[:])
	b64 := base64.StdEncoding.EncodeToString(pngBytes)

	// Mismatched hash must be rejected.
	if got := a.syncChatLogoCache(strings.Repeat("0", 64), b64); got != "" {
		t.Fatalf("mismatched hash accepted: %q", got)
	}
	if got := a.cachedChatLogoSHA(); got != "" {
		t.Fatalf("unexpected cached sha after rejected write: %q", got)
	}

	// Valid logo is cached and returned.
	if got := a.syncChatLogoCache(shaHex, b64); got != b64 {
		t.Fatalf("syncChatLogoCache returned %q, want %q", got, b64)
	}
	if got := a.cachedChatLogoSHA(); got != shaHex {
		t.Fatalf("cachedChatLogoSHA = %q, want %q", got, shaHex)
	}

	// Subsequent call with matching hash and omitted PNG serves from cache.
	if got := a.syncChatLogoCache(shaHex, ""); got != b64 {
		t.Fatalf("cached lookup returned %q, want %q", got, b64)
	}
}

// Other sidecars block their input while the marker exists, so a prompt must not
// open when the marker could not be written.
func TestApprovalPendingMarker(t *testing.T) {
	dir := t.TempDir()
	cleanup, err := createApprovalPendingMarker(dir)
	if err != nil {
		t.Fatal(err)
	}
	if found, _ := filepath.Glob(filepath.Join(dir, "approval-pending-*")); len(found) != 1 {
		t.Fatalf("markers = %q, want one", found)
	}
	cleanup()
	if found, _ := filepath.Glob(filepath.Join(dir, "approval-pending-*")); len(found) != 0 {
		t.Fatalf("cleanup left %q", found)
	}

	file := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, lockDir := range []string{"", file} {
		if _, err := createApprovalPendingMarker(lockDir); err == nil {
			t.Errorf("lock dir %q: no error for a marker that was not written", lockDir)
		}
	}
}

func TestWatchConsentResultQueuesControlMessage(t *testing.T) {
	dir := t.TempDir()
	path, cleanup, err := createConsentResultFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &agent{send: make(chan []byte, 4)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.watchConsentResult("sess-123", path, "alice", 5, cleanup)
	}()

	time.Sleep(50 * time.Millisecond)
	if err := os.WriteFile(path, []byte(`{"decision":"approved"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watchConsentResult did not return after decision was written")
	}

	select {
	case raw := <-a.send:
		var env protocol.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != protocol.MsgRemoteConsent {
			t.Fatalf("env.Type = %q, want %q", env.Type, protocol.MsgRemoteConsent)
		}
		var msg protocol.RemoteConsentMsg
		if err := json.Unmarshal(env.Data, &msg); err != nil {
			t.Fatal(err)
		}
		if msg.SessionID != "sess-123" || msg.Decision != models.RemoteConsentApproved || msg.EndpointUser != "alice" {
			t.Fatalf("unexpected consent msg: %+v", msg)
		}
	default:
		t.Fatal("expected MsgRemoteConsent on agent send queue")
	}

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("consent IPC file was not cleaned up: %v", err)
	}
}

func TestStartRemoteSessionDeniesWhenNoUserSignedIn(t *testing.T) {
	prev := currentLoggedInUser
	currentLoggedInUser = func() string { return "" }
	t.Cleanup(func() { currentLoggedInUser = prev })

	gotFrame := make(chan []byte, 1)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, raw, err := c.ReadMessage()
		if err == nil {
			gotFrame <- raw
		}
	}))
	defer srv.Close()

	a := &agent{
		wsURL: "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/agent",
		send:  make(chan []byte, 4),
	}
	a.startRemoteSession(protocol.RemoteStartMsg{
		SessionID:       "sess-nouser",
		AgentTicket:     "ticket-nouser",
		Kind:            protocol.RemoteKindDesktop,
		RequireApproval: true,
	})

	select {
	case raw := <-a.send:
		var env protocol.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		var msg protocol.RemoteConsentMsg
		if err := json.Unmarshal(env.Data, &msg); err != nil {
			t.Fatal(err)
		}
		if env.Type != protocol.MsgRemoteConsent || msg.Decision != models.RemoteConsentNoUser || msg.SessionID != "sess-nouser" {
			t.Fatalf("unexpected control message: type=%q msg=%+v", env.Type, msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("agent did not queue no_user consent report")
	}

	select {
	case raw := <-gotFrame:
		var ev struct {
			T        string `json:"t"`
			Decision string `json:"decision"`
			Text     string `json:"text"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatal(err)
		}
		if ev.T != "consent_result" || ev.Decision != models.RemoteConsentNoUser {
			t.Fatalf("unexpected viewer frame: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("viewer did not receive no_user consent_result frame")
	}
}

func TestReadConsentResultBoundedRejectsOversizedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "consent.json")
	if err := os.WriteFile(path, []byte(strings.Repeat("A", maxConsentResultBytes+64)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConsentResultBounded(path); err == nil {
		t.Fatal("expected oversized consent file to be rejected")
	}
}

func TestInteractiveApprovalUserFiltersSSHLockedGreeterAndRDP(t *testing.T) {
	sessions := []logindSession{
		{ID: "1", Name: "sshuser", Class: "user", State: "active", Remote: true, Active: true, Type: "tty"},
		{ID: "c1", Name: "gdm", Class: "greeter", State: "active", Seat: "seat0", Active: true, Type: "x11"},
		{ID: "2", Name: "lockeduser", Class: "user", State: "active", Seat: "seat0", Active: true, Type: "x11", LockedHint: true},
		{ID: "3", Name: "inactiveuser", Class: "user", State: "online", Seat: "seat0", Active: false, Type: "x11"},
	}
	if got := logindGraphicalApprovalUser(sessions); got != "" {
		t.Fatalf("expected empty approval user for SSH/greeter/locked/inactive sessions, got %q", got)
	}
	sessions = append(sessions, logindSession{
		ID: "4", Name: "alice", Class: "user", State: "active", Seat: "seat0", Active: true, Type: "x11", LockedHint: false,
	})
	if got := logindGraphicalApprovalUser(sessions); got != "alice" {
		t.Fatalf("expected alice, got %q", got)
	}

	// Windows RDP-only session (not on consoleID=1) must fail closed for approval.
	winRDPOnly := []winSession{{ID: 2, Domain: "CORP", User: "rdpuser"}}
	if got := windowsConsoleUser(winRDPOnly, 1); got != "" {
		t.Fatalf("expected empty console user for RDP-only session, got %q", got)
	}
	winConsole := append(winRDPOnly, winSession{ID: 1, Domain: "CORP", User: "consoleuser"})
	if got := windowsConsoleUser(winConsole, 1); got != `CORP\consoleuser` {
		t.Fatalf("expected CORP\\consoleuser, got %q", got)
	}
}

func TestWatchConsentResultWithExitReleasesMarkerOnCrash(t *testing.T) {
	dir := t.TempDir()
	path, consentCleanup, err := createConsentResultFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	markerCleanup, err := createApprovalPendingMarker(dir)
	if err != nil {
		consentCleanup()
		t.Fatal(err)
	}
	cleanup := func() {
		markerCleanup()
		consentCleanup()
	}

	a := &agent{send: make(chan []byte, 4), quit: make(chan struct{})}
	exited := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.watchConsentResultWithExit("sess-crash", path, "alice", 600, exited, cleanup)
	}()

	// Sidecar dies without writing consent.json (e.g., SIGKILL / handshake error).
	close(exited)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchConsentResultWithExit did not return promptly after sidecar exit")
	}
	if found, _ := filepath.Glob(filepath.Join(dir, "approval-pending-*")); len(found) != 0 {
		t.Fatalf("approval-pending marker leaked after sidecar exit: %v", found)
	}
}

func TestWatchConsentResultUsesActualEndpointUserFromConsentFile(t *testing.T) {
	dir := t.TempDir()
	path, cleanup, err := createConsentResultFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &agent{send: make(chan []byte, 4), quit: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.watchConsentResult("sess-attr", path, "alice", 60, cleanup)
	}()

	if err := os.WriteFile(path, []byte(`{"decision":"approved","endpoint_user":"bob"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchConsentResult did not return")
	}
	raw := <-a.send
	var env protocol.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	var msg protocol.RemoteConsentMsg
	if err := json.Unmarshal(env.Data, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.EndpointUser != "bob" {
		t.Fatalf("EndpointUser = %q, want bob", msg.EndpointUser)
	}
}
