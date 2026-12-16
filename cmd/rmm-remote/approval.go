package main

import (
	"encoding/json"
	"image"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/models"
)

const (
	consentKeepaliveInterval = 20 * time.Second
	consentTimeoutMessage    = "No response from the user. Remote access request timed out."
	consentDeniedMessage     = "Remote access request was denied by the user."
)

type approvalRequest struct {
	Title   string
	Message string
	LogoPNG []byte
	LogoImg *image.NRGBA
	Timeout time.Duration
	Cancel  <-chan struct{}
}

// runApprovalPrompt is swapped in unit tests to verify the approval state
// machine without opening a desktop window.
var runApprovalPrompt = promptEndUserApproval

type wsFrame struct {
	mt  int
	b   []byte
	err error
}

// gatedWSConn wraps a WebSocket connection during the pre-approval phase so a
// single reader goroutine continuously observes viewer disconnects and
// consent_cancel messages while dropping ALL media/input/clipboard/file frames
// until approval succeeds. Once enableForwarding() is called, subsequent
// inbound frames flow to runMedia without ever corrupting the WebSocket reader.
type gatedWSConn struct {
	inner      e2e.WSConn
	wmu        sync.Mutex
	forwarding atomic.Bool
	frames     chan wsFrame
	cancel     chan struct{}
	cancelOnce sync.Once
	closed     chan struct{}
	closeOnce  sync.Once
}

func newGatedWSConn(inner e2e.WSConn) *gatedWSConn {
	g := &gatedWSConn{
		inner:  inner,
		frames: make(chan wsFrame, 64),
		cancel: make(chan struct{}),
		closed: make(chan struct{}),
	}
	go g.readLoop()
	return g
}

func (g *gatedWSConn) signalCancel() {
	g.cancelOnce.Do(func() { close(g.cancel) })
}

func (g *gatedWSConn) enableForwarding() {
	g.forwarding.Store(true)
}

func (g *gatedWSConn) readLoop() {
	for {
		mt, b, err := g.inner.ReadMessage()
		if err != nil {
			g.signalCancel()
			select {
			case g.frames <- wsFrame{err: err}:
			case <-g.closed:
			}
			return
		}
		if !g.forwarding.Load() {
			// Strictly drop every pre-approval frame; only recognize an
			// explicit viewer cancellation so the dialog closes immediately.
			if mt == websocket.TextMessage {
				var ev struct {
					T string `json:"t"`
				}
				if json.Unmarshal(b, &ev) == nil && ev.T == "consent_cancel" {
					g.signalCancel()
				}
			}
			continue
		}
		select {
		case g.frames <- wsFrame{mt: mt, b: b}:
		case <-g.closed:
			return
		}
	}
}

func (g *gatedWSConn) ReadMessage() (int, []byte, error) {
	select {
	case f := <-g.frames:
		return f.mt, f.b, f.err
	case <-g.closed:
		return 0, nil, os.ErrClosed
	}
}

func (g *gatedWSConn) WriteMessage(mt int, data []byte) error {
	g.wmu.Lock()
	defer g.wmu.Unlock()
	return g.inner.WriteMessage(mt, data)
}

func (g *gatedWSConn) Close() error {
	g.closeOnce.Do(func() { close(g.closed) })
	g.signalCancel()
	return g.inner.Close()
}

func (g *gatedWSConn) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return g.WriteMessage(websocket.TextMessage, b)
}

// awaitEndUserApproval blocks all screen capture, input, clipboard, file
// transfer, and chat activity until the local user explicitly approves the
// session. On Deny, Timeout, or viewer cancellation, it informs the viewer and
// writes the one-shot consent outcome for rmm-agent to audit on the server.
func awaitEndUserApproval(conn e2e.WSConn, opts sessionOptions) (e2e.WSConn, bool, error) {
	timeoutSec := opts.approvalTimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = models.DefaultRemoteApprovalTimeoutSec
	}
	if timeoutSec < 10 {
		timeoutSec = 10
	}
	if timeoutSec > 3600 {
		timeoutSec = 3600
	}
	timeout := time.Duration(timeoutSec) * time.Second
	deadline := time.Now().Add(timeout)

	gated := newGatedWSConn(conn)
	if err := gated.writeJSON(map[string]any{
		"t":             "consent_pending",
		"timeout_sec":   timeoutSec,
		"remaining_sec": timeoutSec,
	}); err != nil {
		return nil, false, err
	}

	stopKeepalive := make(chan struct{})
	keepaliveDone := make(chan struct{})
	go func() {
		defer close(keepaliveDone)
		ticker := time.NewTicker(consentKeepaliveInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopKeepalive:
				return
			case <-gated.cancel:
				return
			case <-ticker.C:
				rem := int(time.Until(deadline).Seconds())
				if rem < 0 {
					rem = 0
				}
				if err := gated.writeJSON(map[string]any{
					"t":             "consent_pending",
					"timeout_sec":   timeoutSec,
					"remaining_sec": rem,
				}); err != nil {
					gated.signalCancel()
					return
				}
			}
		}
	}()

	hasLogo := opts.chatLogoImg != nil
	decision := runApprovalPrompt(approvalRequest{
		Title:   approvalDialogTitle(hasLogo),
		Message: approvalMessage(opts.requesterName),
		LogoPNG: opts.chatLogoPNG,
		LogoImg: opts.chatLogoImg,
		Timeout: timeout,
		Cancel:  gated.cancel,
	})

	close(stopKeepalive)
	<-keepaliveDone

	switch decision {
	case models.RemoteConsentApproved:
		log.Printf("rmm-remote: end user approved remote access")
		writeConsentResultFile(opts.consentResultPath, models.RemoteConsentApproved)
		// Enable forwarding before notifying the viewer so an immediate
		// post-approval keyframe request or control message is never dropped.
		gated.enableForwarding()
		if err := gated.writeJSON(map[string]any{
			"t":        "consent_result",
			"decision": models.RemoteConsentApproved,
		}); err != nil {
			return nil, false, err
		}
		return gated, true, nil

	case models.RemoteConsentTimeout:
		log.Printf("rmm-remote: remote access request timed out (no response)")
		_ = gated.writeJSON(map[string]any{
			"t":        "consent_result",
			"decision": models.RemoteConsentTimeout,
			"text":     consentTimeoutMessage,
		})
		writeConsentResultFile(opts.consentResultPath, models.RemoteConsentTimeout)
		return nil, false, nil

	case "canceled":
		log.Printf("rmm-remote: remote access request canceled before user responded")
		writeConsentResultFile(opts.consentResultPath, "canceled")
		return nil, false, nil

	default:
		log.Printf("rmm-remote: end user denied remote access")
		_ = gated.writeJSON(map[string]any{
			"t":        "consent_result",
			"decision": models.RemoteConsentDenied,
			"text":     consentDeniedMessage,
		})
		writeConsentResultFile(opts.consentResultPath, models.RemoteConsentDenied)
		return nil, false, nil
	}
}

// writeConsentResultFile writes a complete newline-terminated JSON line into
// the pre-created IPC file owned by the session user so rmm-agent can report
// the decision over /ws/agent without creating files inside root-owned dirs.
func writeConsentResultFile(path, decision string) {
	if path == "" || (decision != "canceled" && !models.ValidRemoteConsentDecision(decision)) {
		return
	}
	payload, err := json.Marshal(map[string]string{"decision": decision})
	if err != nil {
		return
	}
	payload = append(payload, '\n')
	f, err := openConsentWriteNoFollow(path)
	if err != nil {
		log.Printf("rmm-remote: write consent result: %v", err)
		return
	}
	_, _ = f.Write(payload)
	_ = f.Sync()
	_ = f.Close()
}

// approvalLockGuard checks whether rmm-agent currently has an active pending
// end-user approval marker in lockDir. Every running desktop sidecar consults
// this guard before injecting mouse, keyboard, or paste events so another
// technician or controlling guest cannot click "Allow" on a pending prompt.
type approvalLockGuard struct {
	dir     string
	mu      sync.Mutex
	checked time.Time
	active  bool
}

func newApprovalLockGuard(dir string) *approvalLockGuard {
	return &approvalLockGuard{dir: dir}
}

func (g *approvalLockGuard) pending() bool {
	if g == nil || g.dir == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if now.Sub(g.checked) < 100*time.Millisecond {
		return g.active
	}
	g.checked = now
	g.active = hasPendingApprovalMarker(g.dir, now)
	return g.active
}

func hasPendingApprovalMarker(dir string, now time.Time) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	cutoff := now.Add(-15 * time.Minute)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "approval-pending-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if !info.ModTime().Before(cutoff) {
			return true
		}
	}
	return false
}
