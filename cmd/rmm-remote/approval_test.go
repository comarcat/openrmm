package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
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
	if got := chatWindowTitle("", false); got != "OpenRMM — Chat with technician" {
		t.Fatalf("default title = %q", got)
	}
	if got := chatWindowTitle("miqueias", false); got != "OpenRMM — Chat with miqueias" {
		t.Fatalf("tech title = %q", got)
	}
	if got := chatWindowTitle("miqueias", true); got != "Chat with miqueias" {
		t.Fatalf("branded tech title = %q", got)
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
