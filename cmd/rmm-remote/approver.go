package main

import (
	"errors"
	"log"
	"time"

	"github.com/gorilla/websocket"

	"github.com/p1ngu/rmm/internal/e2e"
	"github.com/p1ngu/rmm/internal/models"
)

// An approval is one person's: when they sign out or someone else takes the
// screen, the session ends, and the next person is asked for themselves.
// Linux checks this where it follows the active session (media_linux.go).
// Windows and macOS keep the sidecar in the session it started in, so they
// watch for that session leaving the screen.

// errApproverLeft is the session's result when the person who approved it no
// longer has the screen.
var errApproverLeft = errors.New("the user who approved the session no longer has the screen")

// approverCheckInterval bounds how long a session outlives its approver.
const approverCheckInterval = 500 * time.Millisecond

// approverScreen is the console user who approved this sidecar's session.
var approverScreen string

// approveForConsoleUser binds consent to the same console user before and
// after the prompt. A failed identity check must leave forwarding disabled.
func approveForConsoleUser(req approvalRequest, prompt func(approvalRequest) string, currentUser func() string) (decision, approver string) {
	initial := currentUser()
	if initial == "" {
		return models.RemoteConsentDenied, ""
	}
	decision = prompt(req)
	if decision != models.RemoteConsentApproved {
		return decision, ""
	}
	if currentUser() != initial {
		return models.RemoteConsentDenied, ""
	}
	return decision, initial
}

// watchApprover ends the session once current differs from approver. An empty
// current means that nobody, or someone in another session, has the screen.
func watchApprover(conn e2e.WSConn, approver string, current func() string, every time.Duration, errc chan<- error, done <-chan struct{}) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if now := current(); now == "" || now != approver {
			log.Printf("rmm-remote: the approving user left the screen (was %q, now %q); ending the session", approver, now)
			stopGatedConn(conn)
			select {
			case errc <- errApproverLeft:
			case <-done:
			}
			return
		}
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}

// tellApproverLeft tells the technician why the session is over, once capture
// has stopped.
func tellApproverLeft(raw *websocket.Conn, conn e2e.WSConn) {
	g, ok := conn.(*gatedWSConn)
	if !ok {
		return
	}
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		_ = g.writeJSON(map[string]any{"t": "notice", "text": "The approved user session ended."})
	}()
	select {
	case <-sent:
		closeAndWait(raw, g, websocket.CloseNormalClosure, "approver_left")
	case <-time.After(2 * time.Second): // the connection is stuck
	}
}
