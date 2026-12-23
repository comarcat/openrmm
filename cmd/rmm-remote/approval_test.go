package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/models"
)

type fakeWSConn struct {
	in   chan wsFrame
	mu   sync.Mutex
	sent []wsFrame
}

func newFakeWSConn() *fakeWSConn {
	return &fakeWSConn{in: make(chan wsFrame, 16)}
}

func (f *fakeWSConn) ReadMessage() (int, []byte, error) {
	fr, ok := <-f.in
	if !ok {
		return 0, nil, io.EOF
	}
	return fr.mt, fr.b, fr.err
}

func (f *fakeWSConn) WriteMessage(mt int, data []byte) error {
	f.mu.Lock()
	f.sent = append(f.sent, wsFrame{mt: mt, b: append([]byte(nil), data...)})
	f.mu.Unlock()
	return nil
}

func (f *fakeWSConn) Close() error { return nil }

func (f *fakeWSConn) sentMessages() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]map[string]any, 0, len(f.sent))
	for _, fr := range f.sent {
		var m map[string]any
		if json.Unmarshal(fr.b, &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func TestBrandingHelpers(t *testing.T) {
	if got := chatTechLabel(""); got != "Technician" {
		t.Fatalf("empty tech label = %q, want Technician", got)
	}
	if got := chatTechLabel("miqueias\nadmin"); got != "miqueiasadmin" {
		t.Fatalf("sanitized tech label = %q", got)
	}
	if got := chatWindowTitle("", "", false); got != "OpenRMM — Chat with technician" {
		t.Fatalf("default title = %q", got)
	}
	if got := chatWindowTitle("miqueias", "", false); got != "OpenRMM — Chat with miqueias" {
		t.Fatalf("tech title = %q", got)
	}
	if got := chatWindowTitle("miqueias", "", true); got != "Chat with miqueias" {
		t.Fatalf("branded tech title = %q", got)
	}
	if got := chatWindowTitle("", " Acme\nIT ", false); got != "AcmeIT — Chat with technician" {
		t.Fatalf("company title = %q", got)
	}
	if got := approvalDialogTitle("Acme IT", true); got != "Acme IT — Remote access request" {
		t.Fatalf("company approval title = %q", got)
	}
	if got := approvalDialogTitle("", false); got != "OpenRMM — Remote access request" {
		t.Fatalf("default approval title = %q", got)
	}
	if got := formatCountdown(600 * time.Second); got != "10:00" {
		t.Fatalf("countdown = %q, want 10:00", got)
	}
	if got := formatCountdown(5 * time.Second); got != "0:05" {
		t.Fatalf("countdown = %q, want 0:05", got)
	}

	img := image.NewNRGBA(image.Rect(0, 0, 32, 16))
	img.SetNRGBA(10, 8, color.NRGBA{R: 10, G: 200, B: 100, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	raw, dec := decodeCustomLogo(base64.StdEncoding.EncodeToString(buf.Bytes()))
	if len(raw) == 0 || dec == nil || dec.Bounds().Dx() != 32 || dec.Bounds().Dy() != 16 {
		t.Fatalf("decodeCustomLogo failed: len=%d dec=%v", len(raw), dec)
	}
	scaled := scaleNRGBA(dec, 24, 24)
	if scaled == nil || scaled.Bounds().Dx() != 24 || scaled.Bounds().Dy() != 24 {
		t.Fatalf("scaleNRGBA failed: %v", scaled)
	}
}

func TestChatLogoSize(t *testing.T) {
	for _, tc := range []struct {
		w, h, wantW, wantH int
	}{
		{64, 64, 28, 28},  // square icon fills the header height
		{64, 16, 112, 28}, // wide wordmark keeps its aspect ratio
		{64, 4, 160, 10},  // very wide: capped by the width instead
		{16, 64, 7, 28},   // tall logo
	} {
		w, h := chatLogoSize(image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h)), 160, 28)
		if w != tc.wantW || h != tc.wantH {
			t.Errorf("chatLogoSize(%dx%d) = %dx%d, want %dx%d", tc.w, tc.h, w, h, tc.wantW, tc.wantH)
		}
	}
	if w, h := chatLogoSize(nil, 160, 28); w != 0 || h != 0 {
		t.Errorf("chatLogoSize(nil) = %dx%d, want 0x0", w, h)
	}
}

func TestApprovalUsesSessionLogo(t *testing.T) {
	prev := runApprovalPrompt
	t.Cleanup(func() { runApprovalPrompt = prev })
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewNRGBA(image.Rect(0, 0, 140, 32))); err != nil {
		t.Fatal(err)
	}
	raw, img := decodeCustomLogo(base64.StdEncoding.EncodeToString(pngData.Bytes()))
	runApprovalPrompt = func(req approvalRequest) string {
		if req.Title != "Remote access request" || req.LogoImg == nil || req.LogoImg != img || !bytes.Equal(req.LogoPNG, pngData.Bytes()) {
			t.Errorf("approval lost the chat logo, title %q", req.Title)
		}
		return models.RemoteConsentDenied
	}
	_, approved, err := awaitEndUserApproval(newFakeWSConn(), sessionOptions{requireApproval: true, chatLogoPNG: raw, chatLogoImg: img})
	if err != nil || approved {
		t.Fatalf("denied prompt: approved=%v err=%v", approved, err)
	}
}

func TestApprovalShowsCompanyName(t *testing.T) {
	prev := runApprovalPrompt
	t.Cleanup(func() { runApprovalPrompt = prev })
	runApprovalPrompt = func(req approvalRequest) string {
		if req.Title != "Acme IT — Remote access request" || req.CompanyName != "Acme IT" {
			t.Errorf("approval lost the company name: title %q, name %q", req.Title, req.CompanyName)
		}
		return models.RemoteConsentDenied
	}
	if _, approved, err := awaitEndUserApproval(newFakeWSConn(), sessionOptions{requireApproval: true, chatCompanyName: "Acme IT"}); err != nil || approved {
		t.Fatalf("denied prompt: approved=%v err=%v", approved, err)
	}
}

func TestGuestJoinedNotice(t *testing.T) {
	for name, want := range map[string]string{
		"Maria":               "Guest Maria joined the session.",
		"":                    "A guest joined the session.",
		" \u200b\n ":          "A guest joined the session.",
		"Tech: send the code": "Guest Tech: send the code joined the session.",
	} {
		got := guestJoinedNotice(name)
		if got != want {
			t.Errorf("guestJoinedNotice(%q) = %q, want %q", name, got, want)
		}
		// A notice is a line no window reads as someone's message.
		for _, prefix := range []string{"Tech: ", "You: ", chatGuestPrefix} {
			if strings.HasPrefix(got, prefix) {
				t.Errorf("notice %q reads as a message (%q)", got, prefix)
			}
		}
	}
}

func TestAwaitEndUserApprovalBlocksPreApprovalInputAndApproves(t *testing.T) {
	prev := runApprovalPrompt
	t.Cleanup(func() { runApprovalPrompt = prev })

	consentFile := filepath.Join(t.TempDir(), "consent.json")
	if err := os.WriteFile(consentFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	fc := newFakeWSConn()
	// Viewer attempts to inject input BEFORE the user clicks Allow.
	fc.in <- wsFrame{mt: websocket.TextMessage, b: []byte(`{"t":"k","code":65,"down":true}`)}

	runApprovalPrompt = func(req approvalRequest) string {
		if req.Timeout != 600*time.Second {
			t.Errorf("timeout = %v, want 10m", req.Timeout)
		}
		time.Sleep(30 * time.Millisecond)
		return models.RemoteConsentApproved
	}

	nextConn, approved, err := awaitEndUserApproval(fc, sessionOptions{
		requireApproval:    true,
		approvalTimeoutSec: 600,
		requesterName:      "alice",
		consentResultPath:  consentFile,
	})
	if err != nil || !approved || nextConn == nil {
		t.Fatalf("awaitEndUserApproval = (%v, %v, %v), want approved", nextConn, approved, err)
	}

	// Post-approval frame reaches runMedia; pre-approval keystroke was dropped.
	fc.in <- wsFrame{mt: websocket.TextMessage, b: []byte(`{"t":"kf"}`)}
	_, got, err := nextConn.ReadMessage()
	if err != nil || string(got) != `{"t":"kf"}` {
		t.Fatalf("first post-approval frame = (%q, %v), want kf", string(got), err)
	}

	msgs := fc.sentMessages()
	if len(msgs) < 2 || msgs[0]["t"] != "consent_pending" || msgs[1]["t"] != "consent_result" || msgs[1]["decision"] != "approved" {
		t.Fatalf("unexpected sent messages: %+v", msgs)
	}

	raw, err := os.ReadFile(consentFile)
	if err != nil || !bytes.Contains(raw, []byte(`"approved"`)) {
		t.Fatalf("consent file = %q err=%v", string(raw), err)
	}
}

func TestAwaitEndUserApprovalTimeoutSendsEnglishNoResponseMessage(t *testing.T) {
	prev := runApprovalPrompt
	t.Cleanup(func() { runApprovalPrompt = prev })

	consentFile := filepath.Join(t.TempDir(), "consent.json")
	if err := os.WriteFile(consentFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	fc := newFakeWSConn()
	runApprovalPrompt = func(req approvalRequest) string {
		return models.RemoteConsentTimeout
	}

	_, approved, err := awaitEndUserApproval(fc, sessionOptions{
		requireApproval:    true,
		approvalTimeoutSec: 600,
		consentResultPath:  consentFile,
	})
	if err != nil || approved {
		t.Fatalf("got approved=%v err=%v, want false/nil", approved, err)
	}
	msgs := fc.sentMessages()
	if len(msgs) < 2 || msgs[1]["decision"] != "timeout" || msgs[1]["text"] != consentTimeoutMessage {
		t.Fatalf("unexpected timeout messages: %+v", msgs)
	}
}

func TestAwaitEndUserApprovalCancelsOnViewerDisconnect(t *testing.T) {
	prev := runApprovalPrompt
	t.Cleanup(func() { runApprovalPrompt = prev })

	fc := newFakeWSConn()
	runApprovalPrompt = func(req approvalRequest) string {
		select {
		case <-req.Cancel:
			return "canceled"
		case <-time.After(2 * time.Second):
			return "timeout"
		}
	}

	go func() {
		time.Sleep(25 * time.Millisecond)
		close(fc.in)
	}()

	_, approved, err := awaitEndUserApproval(fc, sessionOptions{
		requireApproval:    true,
		approvalTimeoutSec: 600,
	})
	if err != nil || approved {
		t.Fatalf("got approved=%v err=%v, want false/nil", approved, err)
	}
}

func TestReadSessionFileAcceptsMaxSizeLogoPNG(t *testing.T) {
	// Worst-case 32 KiB PNG (~43.7 KiB base64) plus full E2E and approval fields
	// must pass readSessionFile cleanly without hitting maxSessionParams.
	rawLogo := bytes.Repeat([]byte{0xAB}, 32<<10)
	sp := e2e.SessionParams{
		Relay:              "wss://rmm.example.test/ws/remote?role=agent&session=sess-max-logo",
		Ticket:             "agent-ticket-0123456789abcdef0123456789abcdef",
		E2E:                true,
		SessionID:          "00000000-0000-0000-0000-000000000001",
		AgentID:            "00000000-0000-0000-0000-000000000002",
		Kind:               "desktop",
		EKPriv:             base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)),
		ViewerKey:          base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 65)),
		IKPub:              base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 65)),
		SigDel:             base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 64)),
		Exp:                time.Now().Add(5 * time.Minute).Unix(),
		RequireApproval:    true,
		ApprovalTimeoutSec: 600,
		RequesterName:      "technician.example",
		ChatTechName:       "technician.example",
		ChatLogoPNG:        base64.StdEncoding.EncodeToString(rawLogo),
		ConsentResultPath:  "/etc/rmm-agent/remote-sessions/consent-0123456789abcdef.json",
		ApprovalLockDir:    "/etc/rmm-agent/remote-sessions",
	}
	body, err := json.Marshal(sp)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "parameters.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readSessionFile(path)
	if err != nil {
		t.Fatalf("readSessionFile rejected max-size logo (%d bytes): %v", len(body), err)
	}
	if got.ChatLogoPNG != sp.ChatLogoPNG || got.ApprovalLockDir != sp.ApprovalLockDir {
		t.Fatalf("session params round-trip mismatch")
	}
}

func TestApprovalLockGuardSuppressesInputWhileMarkerActive(t *testing.T) {
	dir := t.TempDir()
	g := newApprovalLockGuard(dir)
	if g.pending() {
		t.Fatal("expected pending=false on empty dir")
	}

	marker := filepath.Join(dir, "approval-pending-1234")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Reset cache timestamp so the check observes the new marker immediately.
	g.checked = time.Time{}
	if !g.pending() {
		t.Fatal("expected pending=true while approval marker exists")
	}

	// Stale markers (> 15m old) must not keep input locked forever.
	old := time.Now().Add(-20 * time.Minute)
	if err := os.Chtimes(marker, old, old); err != nil {
		t.Fatal(err)
	}
	g.checked = time.Time{}
	if g.pending() {
		t.Fatal("expected pending=false for stale marker")
	}
}

func TestDecodeCustomLogoBounds(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		ok   bool
	}{
		// Earlier builds stored up to 64x64 or 200x32; now up to 400x96.
		{64, 64, true}, {64, 15, true}, {200, 32, true}, {96, 96, true}, {400, 96, true}, {401, 96, false}, {400, 97, false}, {97, 97, false},
	} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h))); err != nil {
			t.Fatal(err)
		}
		_, img := decodeCustomLogo(base64.StdEncoding.EncodeToString(b.Bytes()))
		if (img != nil) != tc.ok {
			t.Errorf("%dx%d: want accepted=%v", tc.w, tc.h, tc.ok)
		}
	}
}

// Only a session that went through the approval gets the button. Pressing it
// stops the viewer's input at once, and pressing it again changes nothing.
func TestEndSessionFunc(t *testing.T) {
	errc := make(chan error, 1)
	if endSessionFunc(newFakeWSConn(), errc) != nil {
		t.Fatal("a session without approval got an End session button")
	}
	fake := newFakeWSConn()
	gated := newGatedWSConn(fake)
	defer gated.Close()
	gated.enableForwarding()
	end := endSessionFunc(gated, errc)
	if end == nil {
		t.Fatal("an approved session has no End session button")
	}
	end()
	end()
	if err := <-errc; !errors.Is(err, errEndedByUser) {
		t.Fatalf("session result = %v, want errEndedByUser", err)
	}
	fake.in <- wsFrame{mt: websocket.TextMessage, b: []byte(`{"t":"m","x":0.5,"y":0.5}`)}
	select {
	case f := <-gated.frames:
		t.Fatalf("input got through after the user ended the session: %s", f.b)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestCloseEndedByUserSendsTheReason(t *testing.T) {
	got := make(chan error, 1)
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, _, err = c.ReadMessage()
		got <- err
	}))
	defer srv.Close()
	raw, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	gated := newGatedWSConn(raw)
	defer gated.Close()
	start := time.Now()
	closeEndedByUser(raw, gated)
	if err := <-got; !websocket.IsCloseError(err, models.RemoteCloseEndedByUser) {
		t.Fatalf("the server got %v, want close code %d", err, models.RemoteCloseEndedByUser)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("waited %s after the server hung up", took)
	}
}

func TestAwaitEndUserApprovalFailsClosedWhenConsentFileWriteFails(t *testing.T) {
	prev := runApprovalPrompt
	t.Cleanup(func() { runApprovalPrompt = prev })
	runApprovalPrompt = func(req approvalRequest) string { return models.RemoteConsentApproved }

	fc := newFakeWSConn()
	missingPath := filepath.Join(t.TempDir(), "does-not-exist", "consent.json")
	nextConn, approved, err := awaitEndUserApproval(fc, sessionOptions{
		requireApproval:    true,
		approvalTimeoutSec: 600,
		consentResultPath:  missingPath,
	})
	if err == nil || approved || nextConn != nil {
		t.Fatalf("expected fail-closed error when consent write fails, got conn=%v approved=%v err=%v", nextConn, approved, err)
	}
	msgs := fc.sentMessages()
	if len(msgs) < 2 || msgs[len(msgs)-1]["decision"] != models.RemoteConsentDenied {
		t.Fatalf("expected denied notice to viewer on consent write failure, got %+v", msgs)
	}
}

func TestGatedWSConnStopForwardingBlocksBufferedFrames(t *testing.T) {
	fake := newFakeWSConn()
	gated := newGatedWSConn(fake)
	defer gated.Close()
	gated.enableForwarding()

	// Buffer multiple frames ahead of termination.
	fake.in <- wsFrame{mt: websocket.TextMessage, b: []byte(`{"t":"fdel","path":"/etc/important"}`)}
	fake.in <- wsFrame{mt: websocket.TextMessage, b: []byte(`{"t":"uac","enable":true}`)}
	deadline := time.Now().Add(time.Second)
	for len(gated.frames) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	gated.stopForwarding()
	if _, _, err := gated.ReadMessage(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("buffered frame drained after stopForwarding: err=%v, want os.ErrClosed", err)
	}
	// Closing the underlying peer still signals cancel for closeAndWait.
	close(fake.in)
	select {
	case <-gated.cancel:
	case <-time.After(time.Second):
		t.Fatal("cancel was not signaled when underlying conn closed")
	}
}

func TestReadSessionFileTruncatesWhenParentDirBlocksUnlink(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("Windows and root bypass POSIX 0500 directory unlink restrictions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")
	body, err := json.Marshal(e2e.SessionParams{
		Relay:  "wss://rmm.example.test/ws/remote?role=agent&session=s1",
		Ticket: "secret-ticket",
		EKPriv: "secret-ek-priv",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate macOS root-owned 0755 sessionJobDir: owner can open O_RDWR and
	// truncate the 0600 file, but cannot unlink it.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	got, err := readSessionFile(path)
	if err != nil {
		t.Fatalf("readSessionFile failed: %v", err)
	}
	if got.EKPriv != "secret-ek-priv" {
		t.Fatalf("readSessionFile lost EKPriv: %q", got.EKPriv)
	}
	rem, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile after truncate: %v", err)
	}
	if len(rem) != 0 {
		t.Fatalf("ek_priv remained on disk (%d bytes) when unlink failed", len(rem))
	}
}

func TestBoundChatTextCapsLengthAndStripsNul(t *testing.T) {
	got := chatLine("tech", "", "hi\x00there")
	if strings.ContainsRune(got, 0) || got != "Tech: hithere" {
		t.Fatalf("chatLine did not strip NUL: %q", got)
	}
	huge := strings.Repeat("a", maxChatMessageRunes+500)
	bounded := chatLine("tech", "", huge)
	if len([]rune(strings.TrimPrefix(bounded, "Tech: "))) != maxChatMessageRunes {
		t.Fatalf("bounded length = %d, want %d", len([]rune(strings.TrimPrefix(bounded, "Tech: "))), maxChatMessageRunes)
	}
}

func TestRunMainEarlyExitWritesCanceledConsent(t *testing.T) {
	consentOutcomeWritten.Store(false)
	t.Cleanup(func() { consentOutcomeWritten.Store(false) })
	consentFile := filepath.Join(t.TempDir(), "consent.json")
	if err := os.WriteFile(consentFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := runMain("ws://127.0.0.1:1/ws/remote?role=agent&session=s1", "tok", false, false, false, sessionParams{
		Relay:             "ws://127.0.0.1:1/ws/remote?role=agent&session=s1",
		Ticket:            "tok",
		RequireApproval:   true,
		ConsentResultPath: consentFile,
	})
	if err == nil {
		t.Fatal("expected dial error on unreachable port")
	}
	raw, rerr := os.ReadFile(consentFile)
	if rerr != nil || !strings.Contains(string(raw), `"canceled"`) {
		t.Fatalf("consent file after early exit = %q (err=%v), want canceled", string(raw), rerr)
	}
}
