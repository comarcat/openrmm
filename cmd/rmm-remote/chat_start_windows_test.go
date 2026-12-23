//go:build windows

package main

import (
	"bytes"
	"fmt"
	"image"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/windows"

	"github.com/p1ngu/rmm/internal/models"
)

func waitOpenChat(t *testing.T, cw *chatWindow) {
	t.Helper()
	var hwnd uintptr
	waitChat(t, "visible chat before the first message", func() bool {
		cw.mu.Lock()
		hwnd = cw.target
		cw.mu.Unlock()
		if hwnd == 0 {
			return false
		}
		visible, _, _ := procIsWindowVisible.Call(hwnd)
		iconic, _, _ := procIsIconic.Call(hwnd)
		monitor, _, _ := procMonitorFromWindow.Call(hwnd, 0)
		return visible != 0 && iconic == 0 && monitor != 0
	})
	if foreground, _, _ := user32.NewProc("GetForegroundWindow").Call(); foreground == hwnd {
		t.Fatal("chat took the foreground")
	}
}

func testApprovalRequest(logo *image.NRGBA, cancel <-chan struct{}) approvalRequest {
	return approvalRequest{
		Title: fmt.Sprintf("OpenRMM approval test %d", os.Getpid()), Message: approvalMessage(""),
		LogoImg: logo, Timeout: 15 * time.Second, Cancel: cancel,
	}
}

// allowPromptOf approves the prompt of one test process, never another's.
func allowPromptOf(t *testing.T, process int) {
	t.Helper()
	title := fmt.Sprintf("OpenRMM approval test %d", process)
	find := user32.NewProc("FindWindowW")
	var hwnd uintptr
	waitChat(t, "visible approval dialog", func() bool {
		hwnd, _, _ = find.Call(uintptr(unsafe.Pointer(u16("RMMApprovalDialog"))), uintptr(unsafe.Pointer(u16(title))))
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err != nil || pid != uint32(process) {
			return false
		}
		v, _, _ := procIsWindowVisible.Call(hwnd)
		return v != 0
	})
	if ok, _, err := procPostMessage.Call(hwnd, wmCommand, idApprovalAllow, 0); ok == 0 {
		t.Fatalf("post Allow: %v", err)
	}
}

func allowTestPrompt(t *testing.T, logo *image.NRGBA) {
	t.Helper()
	cancel := make(chan struct{})
	defer close(cancel)
	result := make(chan string, 1)
	go func() { result <- showApprovalPrompt(testApprovalRequest(logo, cancel)) }()
	allowPromptOf(t, os.Getpid())
	select {
	case decision := <-result:
		if decision != models.RemoteConsentApproved {
			t.Fatalf("approval returned %q", decision)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("approval did not finish")
	}
}

const chatAfterApprovalChild = "RMM_TEST_CHAT_AFTER_APPROVAL"

// Go never ends the process's main thread. Keep it for the main goroutine in
// the test below, so that the approval window gets a thread that does end.
func init() {
	if os.Getenv(chatAfterApprovalChild) != "" {
		runtime.LockOSThread()
	}
}

// On a device nothing else in the process has used a window when the user
// answers, so the approval window's thread is its last one with windows. When
// that thread ends, Windows destroys the process's window classes, with the
// brushes in them. The chat, which reused the approval window's brush, then
// never opened. So the answer comes from another process here: looking for the
// window from this one would keep the classes alive and hide the defect.
func TestWindowsChatOpensAfterApprovalThreadEnds(t *testing.T) {
	if mode := os.Getenv(chatAfterApprovalChild); mode != "" {
		var logo *image.NRGBA
		if mode == "logo" {
			logo = image.NewNRGBA(image.Rect(0, 0, 400, 96))
		}
		if decision := showApprovalPrompt(testApprovalRequest(logo, nil)); decision != models.RemoteConsentApproved {
			t.Fatalf("approval returned %q", decision)
		}
		time.Sleep(300 * time.Millisecond) // the thread ends after the answer
		hInst, _, _ := procGetModuleH.Call(0)
		var wc wndClassExW
		wc.cbSize = uint32(unsafe.Sizeof(wc))
		if atom, _, _ := user32.NewProc("GetClassInfoExW").Call(hInst, uintptr(unsafe.Pointer(u16("RMMApprovalDialog"))), uintptr(unsafe.Pointer(&wc))); atom != 0 {
			t.Error("the approval window's class is still there: this test no longer covers the defect")
		}
		b := openSessionBanner(func() {})
		defer procSendMessage.Call(b.hwnd, wmApp+1, 0, 0)
		s := &session{inputCh: make(chan []byte), requireApproval: true}
		s.openChat(sessionOptions{chat: true, requireApproval: true, chatLogoImg: logo})
		defer stopTestChat(t, s.chat)
		waitOpenChat(t, s.chat)
		return
	}
	for _, mode := range []string{"logo", "default"} {
		t.Run(mode, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWindowsChatOpensAfterApprovalThreadEnds$", "-test.timeout=60s")
			cmd.Env = append(os.Environ(), chatAfterApprovalChild+"="+mode)
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			allowPromptOf(t, cmd.Process.Pid)
			if err := cmd.Wait(); err != nil || strings.Contains(out.String(), "RegisterClassEx") {
				t.Errorf("%v\n%s", err, out.String())
			}
		})
	}
}

func TestWindowsChatAtSessionStart(t *testing.T) {
	for _, name := range []string{"approved-logo", "approved-default", "no-approval"} {
		t.Run(name, func(t *testing.T) {
			opts := sessionOptions{chat: true, requireApproval: name != "no-approval"}
			if name == "approved-logo" {
				opts.chatLogoImg = image.NewNRGBA(image.Rect(0, 0, 400, 96))
			}
			var end func()
			if opts.requireApproval {
				allowTestPrompt(t, opts.chatLogoImg)
				end = func() {}
			}
			b := openSessionBanner(end)
			// Finish WM_DESTROY before the next cycle replaces activeBanner.
			defer procSendMessage.Call(b.hwnd, wmApp+1, 0, 0)
			if v, _, _ := procIsWindowVisible.Call(b.hwnd); v == 0 || (opts.requireApproval && b.button.Right <= b.button.Left) {
				t.Fatal("missing session banner or End button")
			}
			s := &session{inputCh: make(chan []byte), requireApproval: opts.requireApproval}
			s.openChat(opts)
			if s.chat == nil {
				t.Fatal("missing session chat")
			}
			defer stopTestChat(t, s.chat)
			waitOpenChat(t, s.chat)
			s.onMessage(websocket.TextMessage, []byte(`{"t":"chat","from":"tech","text":"after startup"}`))
			waitVisibleMessage(t, s.chat, "after startup")
		})
	}
}

func TestWindowsChatRetriesBadStartup(t *testing.T) {
	for _, failure := range []string{"panic", "destroyed-frame"} {
		t.Run(failure, func(t *testing.T) {
			var logs bytes.Buffer
			prev := log.Writer()
			log.SetOutput(&logs)
			t.Cleanup(func() {
				log.SetOutput(prev)
				if got := logs.String(); strings.Count(got, "chat: opened ") != 1 || strings.Contains(got, "private") {
					t.Error("expected one opening log and no private data")
				}
			})
			cw := &chatWindow{}
			var first uintptr
			cw.start(func() bool {
				if !cw.create("private title") {
					return false
				}
				if first == 0 {
					first = cw.hwnd
					if failure == "panic" {
						panic("private panic value")
					}
					// Creation succeeded, but the frame is gone before show.
					procDestroyWindow.Call(first)
				}
				return true
			})
			defer stopTestChat(t, cw)
			waitOpenChat(t, cw)
			if alive, _, _ := user32.NewProc("IsWindow").Call(first); alive != 0 {
				t.Fatal("failed frame was not destroyed")
			}
			cw.append("Tech: private message")
			waitVisibleMessage(t, cw, "private message")
		})
	}
}

// Only the session ends the chat. The window here is destroyed from outside,
// which ends its message loop as a stray WM_QUIT would.
func TestWindowsChatReturnsAfterLoss(t *testing.T) {
	cw := &chatWindow{techLabel: "Operator"}
	cw.start(func() bool { return cw.create("lost chat") })
	defer stopTestChat(t, cw)
	waitOpenChat(t, cw)
	cw.append("Tech: before")
	waitVisibleMessage(t, cw, "before")
	cw.mu.Lock()
	lost := cw.target
	cw.mu.Unlock()
	procSendMessage.Call(lost, wmApp+1, 0, 0)
	waitChat(t, "another chat window", func() bool {
		cw.mu.Lock()
		defer cw.mu.Unlock()
		return cw.target != 0 && cw.target != lost
	})
	waitOpenChat(t, cw)
	cw.append("Tech: after")
	waitVisibleMessage(t, cw, "after")
}

// A visible chat under another always-on-top window is as good as closed for
// the person at the machine: a message must bring it up.
func TestWindowsChatRisesOnMessage(t *testing.T) {
	cw := &chatWindow{techLabel: "Operator"}
	cw.start(func() bool { return cw.create("covered chat") })
	defer stopTestChat(t, cw)
	waitOpenChat(t, cw)

	runtime.LockOSThread() // a window dies with its thread
	defer runtime.UnlockOSThread()
	const wsPopupVisible = 0x90000000
	cover, _, err := procCreateWindow.Call(wsExTopmost|wsExNoActivate, uintptr(unsafe.Pointer(u16("STATIC"))), 0,
		wsPopupVisible, 0, 0, 3000, 3000, 0, 0, 0, 0)
	if cover == 0 {
		t.Fatalf("cover window: %v", err)
	}
	defer procDestroyWindow.Call(cover)
	getWindow := user32.NewProc("GetWindow")
	chatIsAbove := func() bool {
		const gwHwndNext = 2
		for h := cw.hwnd; h != 0; {
			h, _, _ = getWindow.Call(h, gwHwndNext)
			if h == cover {
				return true
			}
		}
		return false
	}
	if chatIsAbove() {
		t.Fatal("the other window does not cover the chat")
	}
	cw.append("Tech: over here")
	waitVisibleMessage(t, cw, "over here")
	waitChat(t, "chat above the other window", chatIsAbove)
	if foreground, _, _ := user32.NewProc("GetForegroundWindow").Call(); foreground == cw.hwnd {
		t.Fatal("chat took the foreground")
	}
}
