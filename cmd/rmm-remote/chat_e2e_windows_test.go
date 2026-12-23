//go:build windows

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
)

func waitChat(t *testing.T, what string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitVisibleMessage(t *testing.T, cw *chatWindow, want string) {
	t.Helper()
	waitChat(t, "restored chat showing "+want, func() bool {
		cw.mu.Lock()
		target := cw.target
		cw.mu.Unlock()
		if target == 0 {
			return false
		}
		visible, _, _ := procIsWindowVisible.Call(cw.history)
		iconic, _, _ := procIsIconic.Call(target)
		monitor, _, _ := procMonitorFromWindow.Call(target, 0)
		if visible == 0 || iconic != 0 || monitor == 0 {
			return false
		}
		var buf [4096]uint16
		const wmGetText = 0x000D
		procSendMessage.Call(cw.history, wmGetText, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
		return strings.Contains(syscall.UTF16ToString(buf[:]), want)
	})
}

func TestChatRecoversAfterFailedCreation(t *testing.T) {
	cw := &chatWindow{techLabel: "Operator"}
	attempts := 0
	cw.start(func() bool {
		attempts++
		if attempts == 1 {
			// Simulate failure after creating the frame, before publication.
			if cw.create("partial chat") {
				procDestroyWindow.Call(cw.hwnd)
			}
			return false
		}
		return cw.create("recovered chat")
	})
	defer stopTestChat(t, cw)
	cw.append("Tech: first line")
	cw.append("Tech: second line")
	waitVisibleMessage(t, cw, "first line")
	waitVisibleMessage(t, cw, "second line")
	cw.append("Tech: still running")
	waitVisibleMessage(t, cw, "still running")
}

// A guest writes the name and the text, and RichEdit parses RTF on insert. Both
// must show exactly as they were typed.
func TestChatShowsRTFAsText(t *testing.T) {
	cw := &chatWindow{techLabel: "Operator"}
	cw.start(func() bool { return cw.create("rtf chat") })
	defer stopTestChat(t, cw)
	for i, text := range []string{
		`{\rtf1\ansi\b forged one}`,
		`{\urtf1 forged two}`,
		`{{\rtf1 forged four}}`,
		`plain {braces} {`,
	} {
		cw.append(chatLine("guest", "Ana", text))
		waitVisibleMessage(t, cw, text)
		name := fmt.Sprintf(`{\rtf1 Operator %d}`, i)
		cw.append(chatLine("guest", name, "hello"))
		waitVisibleMessage(t, cw, name+" (guest)")
	}
}

// Use the real relay loops and Win32 controls. No capture, input hooks,
// clipboard or system settings are needed for a chat session.
func TestWindowsChatE2E(t *testing.T) {
	up := websocket.Upgrader{}
	peer := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err == nil {
			peer <- conn
		}
	}))
	defer srv.Close()
	viewer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	endpoint := <-peer
	defer endpoint.Close()
	s := &session{conn: endpoint, out: make(chan wsMsg, 8), done: make(chan struct{}), inputCh: make(chan []byte)}
	defer close(s.done)
	s.openChat(sessionOptions{chat: true, chatTechName: "María", chatCompanyName: "Demo"})
	cw := s.chat
	if cw == nil {
		t.Fatal("missing session chat")
	}
	defer stopTestChat(t, cw)
	errc := make(chan error, 2)
	go s.readMessages(errc)
	go s.writeMessages(errc)
	send := func(payload string) {
		t.Helper()
		if err := viewer.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
			t.Fatal(err)
		}
	}
	send(`{"t":"chat","from":"tech","text":"Olá, teste inicial"}`)
	waitVisibleMessage(t, cw, "Olá, teste inicial")
	waitVisibleMessage(t, cw, "María")
	procSendMessage.Call(cw.hwnd, wmClose, 0, 0)
	if visible, _, _ := procIsWindowVisible.Call(cw.hwnd); visible != 0 {
		t.Fatal("X did not hide the chat")
	}
	send(`{"t":"chat","from":"tech","text":"after close"}`)
	waitVisibleMessage(t, cw, "after close")

	const wmSysCommand, scMinimize = 0x0112, 0xF020
	procSendMessage.Call(cw.hwnd, wmSysCommand, scMinimize, 0)
	waitChat(t, "minimized chat", func() bool { v, _, _ := procIsIconic.Call(cw.hwnd); return v != 0 })
	send(`{"t":"chat","from":"tech","text":"after minimize"}`)
	waitVisibleMessage(t, cw, "after minimize")
	const swpNoSize, swpNoZOrder, swpNoActivate = 1, 4, 0x10
	procSetWindowPos.Call(cw.hwnd, 0, 30000, 30000, 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
	if mon, _, _ := procMonitorFromWindow.Call(cw.hwnd, 0); mon != 0 {
		t.Fatal("chat was not moved off screen")
	}
	send(`{"t":"guest_joined","name":"João"}`)
	waitVisibleMessage(t, cw, "Guest João joined the session.")
	waitVisibleMessage(t, cw, "Olá, teste inicial")

	const reply = "Recebido, obrigado!"
	procSendMessage.Call(cw.input, 0x000C, 0, uintptr(unsafe.Pointer(u16(reply))))
	procSendMessage.Call(cw.input, wmKeyDown, vkReturn, 0)
	viewer.SetReadDeadline(time.Now().Add(5 * time.Second))
	var got struct{ T, From, Text string }
	if err := viewer.ReadJSON(&got); err != nil {
		t.Fatal(err)
	}
	if got.T != "chat" || got.From != "user" || got.Text != reply {
		t.Fatalf("unexpected reply %+v", got)
	}
	waitVisibleMessage(t, cw, reply)
}
