package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/p1ngu/rmm/internal/models"
)

func TestApproveForConsoleUser(t *testing.T) {
	for _, tc := range []struct {
		name, before, after, response, decision, approver string
		promptShown                                       bool
	}{
		{"no console user", "", "", models.RemoteConsentApproved, models.RemoteConsentDenied, "", false},
		{"same console user", "ana", "ana", models.RemoteConsentApproved, models.RemoteConsentApproved, "ana", true},
		{"console user signs out", "ana", "", models.RemoteConsentApproved, models.RemoteConsentDenied, "", true},
		{"console user changes", "ana", "rui", models.RemoteConsentApproved, models.RemoteConsentDenied, "", true},
		{"request times out", "ana", "ana", models.RemoteConsentTimeout, models.RemoteConsentTimeout, "", true},
		{"viewer cancels", "ana", "ana", "canceled", "canceled", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := tc.before
			shown := false
			decision, approver := approveForConsoleUser(approvalRequest{}, func(approvalRequest) string {
				shown = true
				current = tc.after
				return tc.response
			}, func() string { return current })
			if decision != tc.decision || approver != tc.approver || shown != tc.promptShown {
				t.Errorf("got (%q, %q, %t), want (%q, %q, %t)",
					decision, approver, shown, tc.decision, tc.approver, tc.promptShown)
			}
		})
	}
}

// The session lasts while the person who approved it has the screen, and ends
// for a sign-out, a switch, or an approval nobody could be named for.
func TestWatchApprover(t *testing.T) {
	for _, tc := range []struct {
		name, approver, next string
	}{
		{"someone else took the screen", "2:ana", "3:bruno"},
		{"nobody has the screen", "2:ana", ""},
		{"no approver was recorded", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeWSConn()
			gated := newGatedWSConn(fake)
			defer gated.Close()
			gated.enableForwarding()
			var now atomic.Value
			now.Store(tc.approver)
			errc, done := make(chan error, 1), make(chan struct{})
			defer close(done)
			go watchApprover(gated, tc.approver, func() string { return now.Load().(string) }, 5*time.Millisecond, errc, done)
			if tc.approver != "" {
				select {
				case err := <-errc:
					t.Fatalf("ended while the approver had the screen: %v", err)
				case <-time.After(60 * time.Millisecond):
				}
			}
			now.Store(tc.next)
			select {
			case err := <-errc:
				if !errors.Is(err, errApproverLeft) {
					t.Fatalf("session result = %v, want errApproverLeft", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("the session outlived its approver")
			}
			fake.in <- wsFrame{mt: websocket.TextMessage, b: []byte(`{"t":"m","x":0.5,"y":0.5}`)}
			select {
			case f := <-gated.frames:
				t.Fatalf("input got through after the approver left: %s", f.b)
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

func TestWatchApproverStopsWithTheSession(t *testing.T) {
	errc, done, stopped := make(chan error), make(chan struct{}), make(chan struct{})
	go func() {
		watchApprover(newFakeWSConn(), "2:ana", func() string { return "2:ana" }, time.Millisecond, errc, done)
		close(stopped)
	}()
	close(done)
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("still watching after the session ended")
	}
}

// The technician reads the reason before the connection closes.
func TestTellApproverLeft(t *testing.T) {
	type result struct {
		msg []byte
		err error
	}
	got := make(chan result, 1)
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, msg, err := c.ReadMessage()
		if err == nil {
			_, _, err = c.ReadMessage()
		}
		got <- result{msg, err}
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
	tellApproverLeft(raw, gated)
	res := <-got
	if want := `{"t":"notice","text":"The approved user session ended."}`; string(res.msg) != want {
		t.Fatalf("the server got %q, want %s", res.msg, want)
	}
	if !websocket.IsCloseError(res.err, websocket.CloseNormalClosure) {
		t.Fatalf("the session closed with %v, want a normal close", res.err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("waited %s after the server hung up", took)
	}
}
