//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
)

// The RichEdit and owner-draw structures must match their Win32 layouts.
func TestChatWin32StructSizes(t *testing.T) {
	if got := unsafe.Sizeof(chatParaFormat{}); got != 188 {
		t.Errorf("PARAFORMAT2 size = %d, want 188", got)
	}
	if got := unsafe.Sizeof(chatCharFormat{}); got != 92 {
		t.Errorf("CHARFORMATW size = %d, want 92", got)
	}
	if got := unsafe.Sizeof(drawItemStruct{}); got != 64 {
		t.Errorf("DRAWITEMSTRUCT size = %d, want 64", got)
	}
}

// The layout keeps every part inside the window and in order, at the usual
// scales.
func TestChatLayoutFits(t *testing.T) {
	for _, dpi := range []int{96, 120, 144, 192} {
		l := newChatLayout(dpi)
		if !(l.headerH < int(l.msgs.Top) && l.msgs.Bottom < int32(l.composerTop) && int32(l.composerTop) < l.inputBox.Top) {
			t.Errorf("dpi %d: header, messages and composer overlap: %+v", dpi, l)
		}
		if l.inputBox.Right >= l.send.Left || l.send.Right > int32(l.w) || l.inputBox.Bottom > int32(l.h) {
			t.Errorf("dpi %d: input and Send do not fit: %+v", dpi, l)
		}
		if l.inputEdit.Top < l.inputBox.Top || l.inputEdit.Bottom > l.inputBox.Bottom {
			t.Errorf("dpi %d: the edit control leaves its box: %+v", dpi, l)
		}
	}
}

func TestChatUnicodeReply(t *testing.T) {
	replies := make(chan string, 2)
	cw := newChatWindow("OpenRMM chat regression test", func(text string) { replies <- text })
	defer stopTestChat(t, cw)
	cw.mu.Lock()
	ready := cw.target != 0 && cw.input != 0 && cw.history != 0
	cw.mu.Unlock()
	if !ready {
		t.Fatal("native chat controls failed to initialize")
	}
	for _, want := range []string{"Olá, técnico! Ação e resolução — 日本語", "Segunda resposta"} {
		procSendMessage.Call(cw.input, 0x000C, 0, uintptr(unsafe.Pointer(u16(want))))
		procSendMessage.Call(cw.input, wmKeyDown, vkReturn, 0)
		select {
		case got := <-replies:
			if got != want {
				t.Fatalf("reply = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("native chat reply timed out")
		}
	}
}

func TestFilesOnlyRejectsDesktopControls(t *testing.T) {
	s := &session{out: make(chan wsMsg, 8), done: make(chan struct{})}
	for _, command := range []string{"cad", "uac", "lockinput", "chat", "mon"} {
		s.onMessage(websocket.TextMessage, []byte(`{"t":"`+command+`","enable":true,"text":"test"}`))
	}
	if len(s.out) != 0 {
		t.Fatal("files-only session processed a desktop command")
	}
}

// While an approval prompt is open the input lock can be released, not taken.
func TestInputLockDuringApproval(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "approval-pending-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &session{out: make(chan wsMsg, 4), done: make(chan struct{}), inputCh: make(chan []byte),
		approvalGuard: newApprovalLockGuard(dir)}
	defer close(s.done)
	s.lockWanted.Store(true)
	s.onMessage(websocket.TextMessage, []byte(`{"t":"lockinput","enable":false}`))
	waitChat(t, "released input lock", func() bool { return !s.lockWanted.Load() })
	<-s.out // the acknowledgement
	s.onMessage(websocket.TextMessage, []byte(`{"t":"lockinput","enable":true}`))
	select {
	case <-s.out:
		t.Fatal("the input lock was taken while an approval prompt was open")
	case <-time.After(200 * time.Millisecond):
	}
}

// In a session the user approved, the lock is refused and the viewer is told;
// releasing still works.
func TestInputLockRefusedAfterApproval(t *testing.T) {
	s := &session{out: make(chan wsMsg, 4), done: make(chan struct{}), inputCh: make(chan []byte),
		approvalGuard: newApprovalLockGuard(t.TempDir()), requireApproval: true}
	defer close(s.done)
	s.onMessage(websocket.TextMessage, []byte(`{"t":"lockinput","enable":true}`))
	var ack struct {
		T       string `json:"t"`
		Enabled bool   `json:"enabled"`
		Err     string `json:"err"`
	}
	if err := json.Unmarshal((<-s.out).data, &ack); err != nil || ack.T != "inputlocked" || ack.Enabled || ack.Err == "" {
		t.Fatalf("answer to the lock = %+v err=%v, want a refusal", ack, err)
	}
	if s.lockWanted.Load() {
		t.Fatal("the technician locked the input of a user who approved the session")
	}
	s.lockWanted.Store(true)
	s.onMessage(websocket.TextMessage, []byte(`{"t":"lockinput","enable":false}`))
	waitChat(t, "released input lock", func() bool { return !s.lockWanted.Load() })
}

// The security screen would cover the user's own screen and the technician would
// see nothing of it, so the button is off and a request is answered with why.
func TestSecureAttentionRefusedAfterApproval(t *testing.T) {
	s := &session{out: make(chan wsMsg, 4), done: make(chan struct{}), inputCh: make(chan []byte),
		approvalGuard: newApprovalLockGuard(t.TempDir()), requireApproval: true}
	defer close(s.done)
	if err := s.secureAttention(); !errors.Is(err, errSecureAttentionRefused) {
		t.Fatalf("hello announces Ctrl+Alt+Delete: %v", err)
	}
	s.onMessage(websocket.TextMessage, []byte(`{"t":"cad"}`))
	var ack struct {
		T   string `json:"t"`
		OK  bool   `json:"ok"`
		Err string `json:"err"`
	}
	if err := json.Unmarshal((<-s.out).data, &ack); err != nil || ack.T != "cad" || ack.OK || ack.Err != errSecureAttentionRefused.Error() {
		t.Fatalf("answer to Ctrl+Alt+Delete = %+v err=%v, want a refusal", ack, err)
	}
}

func stopTestChat(t *testing.T, cw *chatWindow) {
	t.Helper()
	cw.close()
	select {
	case <-cw.done:
	case <-time.After(5 * time.Second):
		t.Fatal("chat thread did not stop")
	}
}

func TestChatPendingWhileUnavailable(t *testing.T) {
	cw := &chatWindow{}
	cw.start(func() bool { return false })
	for range 300 {
		cw.append("pending")
	}
	cw.append("latest")
	stopTestChat(t, cw)
	cw.close()
	cw.append("after disconnect")
	if len(cw.pending) != 256 || cw.pending[len(cw.pending)-1] != "latest" {
		t.Fatal("backlog did not retain the newest 256 messages up to disconnect")
	}
}

func TestChatParseLines(t *testing.T) {
	cw := &chatWindow{self: "Local", techLabel: "Operator"}
	for _, c := range []struct{ line, sender, body string }{
		{chatLine("tech", "", "one"), "Operator", "one"},
		{"You: two", "Local", "two"},
		{chatLine("guest", "Team: Ana", "three"), "Team: Ana (guest)", "three"},
		{chatGuestPrefix + "no label", "", "no label"},
		{guestJoinedNotice("João"), "", "Guest João joined the session."},
	} {
		if got := cw.parseLine(c.line); got.sender != c.sender || got.body != c.body {
			t.Errorf("parse %q = %+v", c.line, got)
		}
	}
}

func TestChatDisabled(t *testing.T) {
	s := &session{inputCh: make(chan []byte)}
	s.openChat(sessionOptions{chat: false})
	s.onMessage(websocket.TextMessage, []byte(`{"t":"chat","text":"hello"}`))
	s.onMessage(websocket.TextMessage, []byte(`{"t":"guest_joined","name":"Ana"}`))
	if s.chat != nil {
		stopTestChat(t, s.chat)
		t.Fatal("disabled chat was opened")
	}
}

func TestChatRetriesBeforeFirstMessage(t *testing.T) {
	cw := &chatWindow{}
	retried := make(chan struct{})
	attempts := 0
	cw.start(func() bool {
		attempts++
		if attempts == 2 {
			close(retried)
		}
		return false
	})
	defer stopTestChat(t, cw)
	select {
	case <-retried:
	case <-time.After(5 * time.Second):
		t.Fatal("chat did not retry automatically")
	}
}

func TestU16StripsEmbeddedNul(t *testing.T) {
	if p := u16("hello\x00world"); p == nil {
		t.Fatal("u16 returned nil on embedded NUL")
	}
}
