//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa -framework ApplicationServices
#include <stdlib.h>
void rmmUIRun(void);
void rmmUIStop(void);
void rmmChatOpen(const char *selfName, const char *techName, const char *title, const char *company, const void *logoData, int logoLen);
void rmmChatAppend(const char *text, int role);
void rmmChatClose(void);
void rmmBannerOpen(const char *text, const char *endText);
void rmmBannerClose(void);
void rmmApprovalPrompt(const char *title, const char *message, const char *company, const void *logoData, int logoLen, int timeoutSec);
void rmmApprovalCancel(void);
int rmmSetClipboard(const char *text);
char *rmmReadClipboard(void);
int rmmScreenIsLocked(void);
void rmmPermissionNotice(int screenAllowed, int accessibilityAllowed);
*/
import "C"

import (
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/p1ngu/rmm/internal/models"
)

// AppKit's event loop must live on the initial process thread. File-only
// sessions never initialize Cocoa or open a window.
func init() {
	runtime.LockOSThread()
	screenIsLocked = func() bool { return C.rmmScreenIsLocked() != 0 }
}

func runPlatformUI(desktop bool, run func() error) error {
	if !desktop {
		return run()
	}
	result := make(chan error, 1)
	go func() { result <- run(); C.rmmUIStop() }()
	C.rmmUIRun()
	return <-result
}

var macChat struct {
	sync.RWMutex
	send func(string)
}

// openMacChat opens the window. account names the person here (selfLabel).
func openMacChat(send func(string), account, techName, title, company string, logoPNG []byte) {
	macChat.Lock()
	macChat.send = send
	macChat.Unlock()
	cSelf := C.CString(account)
	cTech := C.CString(chatTechLabel(techName))
	cTitle := C.CString(title)
	cCompany := C.CString(company)
	defer C.free(unsafe.Pointer(cSelf))
	defer C.free(unsafe.Pointer(cTech))
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cCompany))
	var logoPtr unsafe.Pointer
	if len(logoPNG) > 0 {
		logoPtr = unsafe.Pointer(&logoPNG[0])
	}
	C.rmmChatOpen(cSelf, cTech, cTitle, cCompany, logoPtr, C.int(len(logoPNG)))
}

var macBanner struct {
	sync.Mutex
	end func()
}

// openMacBanner shows the pill. With end set it has an "End session" button.
func openMacBanner(text string, end func()) {
	macBanner.Lock()
	macBanner.end = end
	macBanner.Unlock()
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	var cEnd *C.char
	if end != nil {
		cEnd = C.CString(sessionEndText)
		defer C.free(unsafe.Pointer(cEnd))
	}
	C.rmmBannerOpen(c, cEnd)
}

//export rmmBannerEnd
func rmmBannerEnd() {
	macBanner.Lock()
	end := macBanner.end
	macBanner.Unlock()
	if end != nil {
		end()
	}
}

func closeMacBanner() {
	C.rmmBannerClose()
}

var macApproval struct {
	sync.Mutex
	ch chan string
}

func showApprovalPrompt(req approvalRequest) string {
	ch := make(chan string, 1)
	macApproval.Lock()
	macApproval.ch = ch
	macApproval.Unlock()
	defer func() {
		macApproval.Lock()
		if macApproval.ch == ch {
			macApproval.ch = nil
		}
		macApproval.Unlock()
	}()

	cTitle := C.CString(req.Title)
	cMsg := C.CString(req.Message)
	cCompany := C.CString(req.CompanyName)
	defer C.free(unsafe.Pointer(cTitle))
	defer C.free(unsafe.Pointer(cMsg))
	defer C.free(unsafe.Pointer(cCompany))
	var logoPtr unsafe.Pointer
	if len(req.LogoPNG) > 0 {
		logoPtr = unsafe.Pointer(&req.LogoPNG[0])
	}
	timeoutSec := int(req.Timeout.Seconds())
	if timeoutSec <= 0 {
		timeoutSec = models.DefaultRemoteApprovalTimeoutSec
	}
	C.rmmApprovalPrompt(cTitle, cMsg, cCompany, logoPtr, C.int(len(req.LogoPNG)), C.int(timeoutSec))

	select {
	case dec := <-ch:
		return dec
	case <-req.Cancel:
		C.rmmApprovalCancel()
		return "canceled"
	}
}

//export rmmApprovalDecided
func rmmApprovalDecided(code C.int) {
	var dec string
	switch int(code) {
	case 1:
		dec = models.RemoteConsentApproved
	case 3:
		dec = models.RemoteConsentTimeout
	case 4:
		dec = "canceled"
	default:
		dec = models.RemoteConsentDenied
	}
	macApproval.Lock()
	ch := macApproval.ch
	macApproval.Unlock()
	if ch != nil {
		select {
		case ch <- dec:
		default:
		}
	}
}

// Who a line in the macOS chat window is from (rmmChatAppend's role).
const (
	chatRoleYou    = 0
	chatRoleTech   = 1
	chatRoleGuest  = 2 // the text carries the guest's label (chatLine)
	chatRoleNotice = 3 // from the session itself (guestJoinedNotice), centered
)

func appendMacChat(text string, role int) {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	C.rmmChatAppend(c, C.int(role))
}

func closeMacChat() {
	macChat.Lock()
	macChat.send = nil
	macChat.Unlock()
	C.rmmChatClose()
}

// The native TCC sheet is not guaranteed to reappear after a denial. Keep a
// host-side explanation with direct links as a reliable fallback.
func showMacPermissionNotice(screenAllowed, accessibilityAllowed bool) {
	screen := C.int(0)
	if screenAllowed {
		screen = 1
	}
	accessibility := C.int(0)
	if accessibilityAllowed {
		accessibility = 1
	}
	C.rmmPermissionNotice(screen, accessibility)
}

//export rmmChatSend
func rmmChatSend(value *C.char) {
	text := strings.TrimSpace(C.GoString(value))
	if text == "" {
		return
	}
	macChat.RLock()
	send := macChat.send
	macChat.RUnlock()
	if send != nil {
		go send(text)
	}
}

// setMacClipboard replaces this Mac's pasteboard with the technician's text.
func setMacClipboard(text string) bool {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	return C.rmmSetClipboard(c) != 0
}

// readClipboard returns this Mac's clipboard text, or an empty string when it
// holds something that is not text.
func readClipboard() (string, error) {
	c := C.rmmReadClipboard()
	if c == nil {
		return "", nil
	}
	defer C.free(unsafe.Pointer(c))
	return C.GoString(c), nil
}
