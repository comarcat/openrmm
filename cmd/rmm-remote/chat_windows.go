//go:build windows

package main

import (
	"fmt"
	"image"
	"log"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// chatWindow is a small always-on-top Win32 chat window shown to the person at
// the remote machine: it displays messages from the technician and lets the
// user reply. Pure syscall (no CGO). One per sidecar process. Best-effort: if
// creation fails the rest of the session (video/input/files) is unaffected.
//
// Layout, top to bottom: a white header with the logo alone (the company's, or
// the OpenRMM mark and name), a divider, the messages (or a hint while there
// are none), and a light composer band with a bordered input and a Send
// button. The title bar draws neither title nor icon: the logo names the
// window. Sizes are in 96-DPI units and scaled to the system DPI.

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procMoveMemory       = kernel32.NewProc("RtlMoveMemory")
	procGetModuleH       = kernel32.NewProc("GetModuleHandleW")
	procRegisterClass    = user32.NewProc("RegisterClassExW")
	procCreateWindow     = user32.NewProc("CreateWindowExW")
	procDefWindowProc    = user32.NewProc("DefWindowProcW")
	procGetMessage       = user32.NewProc("GetMessageW")
	procTranslateMsg     = user32.NewProc("TranslateMessage")
	procDispatchMsg      = user32.NewProc("DispatchMessageW")
	procPostQuit         = user32.NewProc("PostQuitMessage")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procShowWindow       = user32.NewProc("ShowWindow")
	procSendMessage      = user32.NewProc("SendMessageW")
	procPostMessage      = user32.NewProc("PostMessageW")
	procGetWindowText    = user32.NewProc("GetWindowTextW")
	procMoveWindow       = user32.NewProc("MoveWindow")
	procCreateFont       = gdi32.NewProc("CreateFontW")
	procCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	procGetStockObject   = gdi32.NewProc("GetStockObject")
	procSetBkColor       = gdi32.NewProc("SetBkColor")
	procSetTextColor     = gdi32.NewProc("SetTextColor")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc   = user32.NewProc("CallWindowProcW")
	procLoadImage        = user32.NewProc("LoadImageW")

	procGetWindowRect       = user32.NewProc("GetWindowRect")
	procGetThreadDesktop    = user32.NewProc("GetThreadDesktop")
	procWindowFromPoint     = user32.NewProc("WindowFromPoint")
	procGetAncestor         = user32.NewProc("GetAncestor")
	procIsIconic            = user32.NewProc("IsIconic")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
	procMonitorFromWindow   = user32.NewProc("MonitorFromWindow")
	procSetWindowPos        = user32.NewProc("SetWindowPos")
	chatRichEdit            = syscall.NewLazyDLL("Msftedit.dll")
	procAdjustWindowRectEx  = user32.NewProc("AdjustWindowRectEx")
	procSystemParametersInf = user32.NewProc("SystemParametersInfoW")
	procGetDpiForSystem     = user32.NewProc("GetDpiForSystem")
	procInvalidateRect      = user32.NewProc("InvalidateRect")
	procGetClientRect       = user32.NewProc("GetClientRect")
	procGetWindowTextLength = user32.NewProc("GetWindowTextLengthW")
	procHideCaret           = user32.NewProc("HideCaret")
	procShowCaret           = user32.NewProc("ShowCaret")

	dwmapi                    = syscall.NewLazyDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")

	uxtheme                     = syscall.NewLazyDLL("uxtheme.dll")
	procSetWindowThemeAttribute = uxtheme.NewProc("SetWindowThemeAttribute")
)

const (
	wmCtlEdit   = 0x0133
	wmCtlStatic = 0x0138
)

// The chat and approval windows' light look (COLORREF 0x00BBGGRR). The accent
// is the Windows 11 default blue; sender colors are dark enough to read on white.
const (
	clrChatBg         = 0x00FFFFFF
	clrChatComposer   = 0x00F7F7F7
	clrChatDivider    = 0x00E5E5E5
	clrChatText       = 0x001F1F1F
	clrChatMuted      = 0x00707070
	clrChatNotice     = 0x005F5F5F // session notices: centered, a little darker than the time
	clrChatBorder     = 0x00C8C8C8
	clrChatAccent     = 0x00BD6C0F // RGB 15,108,189
	clrChatAccentDown = 0x00A35E11 // RGB 17,94,163
	clrChatTech       = 0x00A83571 // purple
	clrChatYou        = 0x00386B14 // green
	clrChatGuest      = 0x00005CA1 // amber: a guest, neither the technician nor the person here
)

// Layout in 96-DPI units (chatLayout scales them).
const (
	chatClientW   = 380
	chatClientH   = 520
	chatHeaderH   = brandHeaderH
	chatComposerH = 68
	chatPadX      = 16
	chatMarkSize  = 32 // the OpenRMM mark when no company logo is set (SM_CXICON, so not resampled)
	chatInputH    = 36
	chatSendW     = 76
	chatEditH     = 20
	chatRadius    = 12 // RoundRect takes the corner's diameter: a 6 px radius
)

// chatBackground is the brush the chat and the approval window paint their
// controls' background with. A stock object: nobody owns it, nobody deletes it.
var chatBackground = sync.OnceValue(func() uintptr {
	const whiteBrush = 0 // clrChatBg
	brush, _, _ := procGetStockObject.Call(whiteBrush)
	return brush
})

// registerWindowClass registers the class of a window that sets its own icon
// and paints itself. No brush or icon goes in the class. When the last thread
// that used windows ends, Windows destroys the process's classes and deletes
// their brushes. The chat reused the approval window's, so when that window's
// thread ended first, Windows refused the chat's class ("The parameter is
// incorrect") for the rest of the session.
func registerWindowClass(name string, wndProc, hInst uintptr) error {
	const colorWindow = 5
	wc := wndClassExW{
		lpfnWndProc:   wndProc,
		hInstance:     hInst,
		hbrBackground: colorWindow + 1, // a system color, not a brush handle
		lpszClassName: u16(name),
	}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	if atom, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 && err != syscall.Errno(1410) { // already registered
		return fmt.Errorf("RegisterClassEx %s: %w (%d)", name, err, err)
	}
	return nil
}

const (
	wsOverlapped      = 0x00CF0000
	wsVisible         = 0x10000000
	wsChild           = 0x40000000
	wsVScroll         = 0x00200000
	wsCaption         = 0x00C00000
	wsSysMenu         = 0x00080000
	wsMinimizeBox     = 0x00020000
	wsClipChildren    = 0x02000000
	wsTabStop         = 0x00010000
	wsExTopmost       = 0x00000008
	wsExToolwindow    = 0x00000080
	wsExDlgModalFrame = 0x00000001 // no icon in the title bar
	cwUseDefault      = 0x80000000
	// Caption + system menu + minimize button (no resize/maximize): a normal,
	// minimizable window that shows in the taskbar so it can be restored.
	wsChatStyle = wsCaption | wsSysMenu | wsMinimizeBox | wsClipChildren

	dwmaCornerPref   = 33 // DWMWA_WINDOW_CORNER_PREFERENCE
	dwmcpRound       = 2  // DWMWCP_ROUND
	dwmaCaptionColor = 35 // DWMWA_CAPTION_COLOR (Windows 11)

	wtaNonClient       = 1 // WTA_NONCLIENT
	wtncaNoDrawCaption = 1 // WTNCA_NODRAWCAPTION
	wtncaNoDrawIcon    = 2 // WTNCA_NODRAWICON

	esMultiline   = 0x0004
	esAutoVScroll = 0x0040
	esAutoHScroll = 0x0080
	esReadonly    = 0x0800
	bsOwnerDraw   = 0x000B
	ssNoPrefix    = 0x0080

	wmDestroy     = 0x0002
	wmClose       = 0x0010
	wmCommand     = 0x0111
	wmSetFont     = 0x0030
	wmDrawItem    = 0x002B
	wmKeyDown     = 0x0100
	wmChar        = 0x0102
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmApp         = 0x8000

	enSetFocus  = 0x0100
	enKillFocus = 0x0200
	enChange    = 0x0300
	odsSelected = 0x0001

	vkReturn    = 0x0D
	gwlpWndProc = ^uintptr(3) // GWLP_WNDPROC (-4) for SetWindowLongPtr

	emReplaceSel    = 0x00C2
	wmVScroll       = 0x0115
	sbBottom        = 7
	emSetSel        = 0x00B1
	emSetCharFormat = 0x0444
	emSetParaFormat = 0x0447
	emSetBkgndColor = 0x0443
	scfSelection    = 0x0001
	scfAll          = 0x0004
	cfmBold         = 0x00000001
	cfmItalic       = 0x00000002
	cfmFace         = 0x20000000
	cfmColor        = 0x40000000
	cfmSize         = 0x80000000
	cfeBold         = 0x0001
	cfeItalic       = 0x0002
	pfmSpaceBefore  = 0x00000040
	pfmRightIndent  = 0x00000002
	pfmAlignment    = 0x00000008
	pfaLeft         = 1
	pfaCenter       = 3
	emGetMargins    = 0x00D4
	dtRight         = 0x0002
	psInsideFrame   = 6
	twipsPerPx      = 15
	chatEndOfText   = 0x7FFFFFFF // EM_SETSEL clamps it to the end of the text
	spiGetWorkArea  = 0x0030
	dtWordBreak     = 0x0010
	dtNoPrefix      = 0x0800
	dtCalcRect      = 0x0400
	chatPlaceholder = "Type a message…"

	swShow           = 5
	swHide           = 0
	swShowNA         = 8 // show in current state without activating (un-hides)
	swShowNoActivate = 4

	idHistory = 101
	idInput   = 102
	idSend    = 103
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type msgStruct struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       point
	lPrivate uint32
}

// wtaOptions is WTA_OPTIONS for SetWindowThemeAttribute.
type wtaOptions struct {
	Flags, Mask uint32
}

// drawItemStruct is DRAWITEMSTRUCT, for the owner-drawn Send button.
type drawItemStruct struct {
	CtlType, CtlID, ItemID, ItemAction, ItemState uint32
	HwndItem, HDC                                 uintptr
	RcItem                                        winRect
	ItemData                                      uintptr
}

// WM_DRAWITEM lends us a DRAWITEMSTRUCT only for the callback. Copy the
// fields into Go storage while the native structure is still valid.
func drawItemFromMessage(lparam uintptr) drawItemStruct {
	var item drawItemStruct
	procMoveMemory.Call(uintptr(unsafe.Pointer(&item)), lparam, unsafe.Sizeof(item))
	return item
}

// chatLayout holds the window's geometry in device pixels.
type chatLayout struct {
	dpi                    int
	w, h                   int
	headerH, composerTop   int
	msgs, inputBox, send   winRect
	inputEdit              winRect
	logoX, logoY, markSize int
}

func (l *chatLayout) px(v int) int { return v * l.dpi / 96 }

func newChatLayout(dpi int) chatLayout {
	l := chatLayout{dpi: dpi}
	l.w, l.h = l.px(chatClientW), l.px(chatClientH)
	l.headerH = l.px(chatHeaderH)
	l.composerTop = l.h - l.px(chatComposerH)
	pad := l.px(chatPadX)
	top := l.composerTop + (l.px(chatComposerH)-l.px(chatInputH))/2
	l.send = winRect{int32(l.w - pad - l.px(chatSendW)), int32(top), int32(l.w - pad), int32(top + l.px(chatInputH))}
	l.inputBox = winRect{int32(pad), int32(top), l.send.Left - int32(l.px(8)), int32(top + l.px(chatInputH))}
	editTop := int(l.inputBox.Top) + (l.px(chatInputH)-l.px(chatEditH))/2
	l.inputEdit = winRect{l.inputBox.Left + int32(l.px(12)), int32(editTop), l.inputBox.Right - int32(l.px(12)), int32(editTop + l.px(chatEditH))}
	l.msgs = winRect{int32(pad), int32(l.headerH + l.px(12)), int32(l.w - l.px(4)), int32(l.composerTop - l.px(8))}
	l.logoX = pad
	l.markSize = l.px(chatMarkSize)
	return l
}

// systemDPI is the DPI the sidecar (system DPI aware) draws at; 96 when the
// call is missing (before Windows 10 1607).
func systemDPI() int {
	if procGetDpiForSystem.Find() == nil {
		if d, _, _ := procGetDpiForSystem.Call(); d >= 96 && d <= 960 {
			return int(d)
		}
	}
	return 96
}

type chatWindow struct {
	self      string // how the person here is named (selfLabel)
	techLabel string // technician label ("Technician" or account username)
	logoImg   *image.NRGBA
	brandHeader
	hwnd       uintptr
	history    uintptr
	input      uintptr
	send       uintptr
	layout     chatLayout
	fontBody   uintptr
	fontStrong uintptr
	fontBrand  uintptr
	fontSmall  uintptr
	focused    bool // the input box has the keyboard focus
	onSend     func(string)
	// Only publish a handle to relay goroutines once every control exists.
	mu         sync.Mutex
	target     uintptr
	pending    []string
	retry      chan struct{}
	stop       chan struct{}
	done       chan struct{}
	textBuffer [4096]uint16 // heap-owned: Win32 callbacks can grow the Go stack

	// Message history state (window thread only).
	paras      int // paragraphs written to the history
	lastColor  uint32
	lastSender string // sender of the last message, to group a burst
	lastMinute string
}

// only one chat window exists per process; the WndProc reaches it here.
var (
	activeChat         *chatWindow
	chatWndProcCB      = syscall.NewCallback(wndProc)
	chatEditSubclassCB = syscall.NewCallback(editSubclassProc)
)

// u16 converts s to a Win32 NUL-terminated UTF-16 pointer, stripping embedded
// NULs so syscall.UTF16PtrFromString can never fail and return nil.
func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

func newChatWindow(title string, onSend func(string)) *chatWindow {
	return newChatWindowWithBranding(title, "", "", nil, onSend)
}

func newChatWindowWithBranding(title, techName, company string, logoImg *image.NRGBA, onSend func(string)) *chatWindow {
	cw := &chatWindow{
		onSend:    onSend,
		self:      selfLabel(sessionAccount()),
		techLabel: chatTechLabel(techName),
		logoImg:   logoImg,
		// The header's company name; loadBrand prepares the rest.
		brandHeader: brandHeader{company: company},
	}
	cw.start(func() bool { return cw.create(title) })
	return cw
}

// A transient failure must not disable chat for the rest of the session.
// Return after the first attempt so retries never stall the media stream.
func (cw *chatWindow) start(create func() bool) {
	cw.retry = make(chan struct{}, 1)
	cw.stop = make(chan struct{})
	cw.done = make(chan struct{})
	ready := make(chan struct{})
	signalReady := sync.OnceFunc(func() { close(ready) })
	go func() {
		runtime.LockOSThread()
		defer close(cw.done)
		defer signalReady()
		activeChat = cw
		defer func() { activeChat = nil }()
		keepChatOpen(cw.stop, cw.retry, func() bool {
			if cw.tryOpen(create) {
				return true
			}
			cw.release()
			signalReady()
			return false
		}, func() {
			cw.serve(signalReady)
		})
	}()
	<-ready
}

// serve runs an open window until it is gone. Only close() ends the chat: when
// anything else ends the window, keepChatOpen opens another.
func (cw *chatWindow) serve(opened func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("chat: window thread panicked (%T)", r)
		}
		cw.mu.Lock()
		cw.target = 0 // before release: destroying a published window posts WM_QUIT
		cw.mu.Unlock()
		cw.release()
	}()
	// A new window starts with an empty history.
	cw.paras, cw.lastSender, cw.lastMinute = 0, "", ""
	cw.focused = false
	cw.mu.Lock()
	cw.target = cw.hwnd
	cw.mu.Unlock()
	select {
	case <-cw.stop:
		return
	default:
	}
	opened()
	cw.flushMessages()
	cw.loop()
}

// Recover inside the retry loop. A panic value may contain private text.
func (cw *chatWindow) tryOpen(create func() bool) bool {
	step := "create"
	defer func() {
		r := recover()
		if dll, ok := r.(*syscall.DLLError); ok {
			log.Printf("chat: %s Win32 lookup failed: %v", step, dll)
		} else if r != nil {
			log.Printf("chat: %s panicked (%T)", step, r)
		}
	}()
	if !create() {
		return false
	}
	select {
	case <-cw.stop:
		return false
	default:
	}
	step = "show"
	if !cw.reveal() {
		return false
	}
	step = "verify"
	var rect winRect
	if ok, _, err := procGetWindowRect.Call(cw.hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
		log.Printf("chat: GetWindowRect failed: %v", err)
		return false
	}
	visible, _, _ := procIsWindowVisible.Call(cw.hwnd)
	iconic, _, _ := procIsIconic.Call(cw.hwnd)
	monitor, _, _ := procMonitorFromWindow.Call(cw.hwnd, 0)
	shown := visible != 0 && iconic == 0 && monitor != 0 && rect.Right > rect.Left && rect.Bottom > rect.Top
	status := "opened"
	if !shown {
		status = "show verification failed"
	}
	desk, _, err := procGetThreadDesktop.Call(uintptr(windows.GetCurrentThreadId()))
	if desk == 0 {
		log.Printf("chat: GetThreadDesktop failed: %v", err)
	}
	log.Printf("chat: %s visible=%t minimized=%t rect=%+v monitor=%#x defaultDesktop=%t cloaked=%#x covered=%t", status,
		visible != 0, iconic != 0, rect, monitor, desk != 0 && strings.EqualFold(desktopName(desk), "Default"),
		windowCloaked(cw.hwnd), windowCovered(cw.hwnd, rect))
	return shown
}

// windowCloaked is DWM's reason for hiding a window that IsWindowVisible still
// reports as visible, such as one on another virtual desktop. 0 is not hidden.
func windowCloaked(hwnd uintptr) uint32 {
	const dwmwaCloaked = 14
	var cloaked uint32
	if procDwmGetWindowAttribute.Find() == nil {
		procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
	}
	return cloaked
}

// windowCovered reports whether another window is over the middle of hwnd.
func windowCovered(hwnd uintptr, r winRect) bool {
	const gaRoot = 2
	x, y := (r.Left+r.Right)/2, (r.Top+r.Bottom)/2
	at, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32) // POINT by value
	root, _, _ := procGetAncestor.Call(at, gaRoot)
	return root != hwnd
}

func (cw *chatWindow) release() {
	// Destroy failed attempts before freeing resources used by their controls.
	if cw.hwnd != 0 {
		procDestroyWindow.Call(cw.hwnd)
	}
	cw.hwnd, cw.history, cw.input, cw.send = 0, 0, 0, 0
	for _, obj := range []uintptr{cw.fontBody, cw.fontStrong, cw.fontBrand, cw.fontSmall} {
		if obj != 0 {
			procDeleteObject.Call(obj)
		}
	}
	cw.fontBody, cw.fontStrong, cw.fontBrand, cw.fontSmall = 0, 0, 0, 0
	cw.freeBrand()
}

const (
	appIconID  = 1 // the icon group rsrc_windows_*.syso embeds (make winres)
	imageIcon  = 1 // IMAGE_ICON
	smCxIcon   = 11
	smCxSmIcon = 49
)

// appIcon loads the embedded OpenRMM icon at the size the shell asks for
// (title bar and taskbar use different ones). 0 — no icon in this build —
// leaves Windows' default, as before.
func appIcon(hInst uintptr, metric uintptr) uintptr {
	const lrShared = 0x8000
	size, _, _ := procGetSystemMetrics.Call(metric)
	h, _, _ := procLoadImage.Call(hInst, appIconID, imageIcon, size, size, lrShared)
	return h
}

// chatFont creates a Segoe UI font of pt points at the layout's DPI.
func chatFont(dpi, pt, weight int) uintptr {
	height := -(pt*dpi + 36) / 72
	f, _, _ := procCreateFont.Call(uintptr(height), 0, 0, 0, uintptr(weight), 0, 0, 0,
		1, 0, 0, 5, 0, // DEFAULT_CHARSET, ClearType
		uintptr(unsafe.Pointer(u16("Segoe UI"))))
	return f
}

func (cw *chatWindow) create(title string) bool {
	// The window opens before the first capture, which is where the process
	// otherwise becomes DPI aware (newCapturer). Created unaware, Windows would
	// stretch it as a bitmap at 125% and up, blurring the text and the logo.
	procSetDPIAware.Call()
	hInst, _, err := procGetModuleH.Call(0)
	if hInst == 0 {
		log.Printf("chat: GetModuleHandleW failed: %v", err)
		return false
	}
	cw.layout = newChatLayout(systemDPI())
	L := &cw.layout
	cw.fontBody = chatFont(L.dpi, 10, 400)
	cw.fontStrong = chatFont(L.dpi, 10, 600)
	cw.fontBrand = chatFont(L.dpi, 13, 600)
	cw.fontSmall = chatFont(L.dpi, 9, 400)

	// The taskbar and Alt+Tab show the big icon; the title bar shows none
	// (WS_EX_DLGMODALFRAME without a small icon).
	hIcon := cw.loadBrand(hInst, L, cw.logoImg, cw.company)
	if err := registerWindowClass("RMMChatWindow", chatWndProcCB, hInst); err != nil {
		log.Printf("chat: %v", err)
		return false
	}

	// Size the frame around the client area, and open at the bottom right of
	// the work area, where a chat is expected and covers the least.
	const exStyle = wsExTopmost | wsExDlgModalFrame
	frame := winRect{0, 0, int32(L.w), int32(L.h)}
	if ok, _, err := procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&frame)), wsChatStyle, 0, exStyle); ok == 0 {
		log.Printf("chat: AdjustWindowRectEx failed: %v", err)
		return false
	}
	outerW, outerH := frame.Right-frame.Left, frame.Bottom-frame.Top
	x, y := int32(-0x80000000), int32(0) // CW_USEDEFAULT
	var work winRect
	if ok, _, err := procSystemParametersInf.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0); ok != 0 {
		margin := int32(L.px(16))
		x, y = work.Right-outerW-margin, work.Bottom-outerH-margin
		if x < work.Left {
			x = work.Left
		}
		if y < work.Top {
			y = work.Top
		}
	} else {
		log.Printf("chat: SPI_GETWORKAREA failed, using default placement: %v", err)
	}
	hwnd, _, err := procCreateWindow.Call(
		exStyle, uintptr(unsafe.Pointer(u16("RMMChatWindow"))), uintptr(unsafe.Pointer(u16(title))),
		wsChatStyle, uintptr(x), uintptr(y), uintptr(outerW), uintptr(outerH), 0, 0, hInst, 0)
	if hwnd == 0 {
		log.Printf("chat: CreateWindowEx failed: %v", err)
		return false
	}
	cw.hwnd = hwnd
	// Only the big icon: a small one would put it back in the title bar.
	if hIcon != 0 {
		procSendMessage.Call(hwnd, 0x0080, 1, hIcon) // WM_SETICON, ICON_BIG
	}
	// Rounded corners and a white title bar that runs into the white header
	// (Windows 11; both are no-ops on older versions).
	pref := int32(dwmcpRound)
	procDwmSetWindowAttribute.Call(hwnd, dwmaCornerPref, uintptr(unsafe.Pointer(&pref)), 4)
	caption := uint32(clrChatBg)
	procDwmSetWindowAttribute.Call(hwnd, dwmaCaptionColor, uintptr(unsafe.Pointer(&caption)), 4)
	// The title bar draws neither the title nor the icon: the logo in the
	// window names it. The title stays set for the taskbar, Alt+Tab and screen
	// readers.
	if procSetWindowThemeAttribute.Find() == nil {
		opts := wtaOptions{Flags: wtncaNoDrawCaption | wtncaNoDrawIcon, Mask: wtncaNoDrawCaption | wtncaNoDrawIcon}
		procSetWindowThemeAttribute.Call(hwnd, wtaNonClient, uintptr(unsafe.Pointer(&opts)), unsafe.Sizeof(opts))
	}
	if err := chatRichEdit.Load(); err != nil {
		log.Printf("chat: RichEdit unavailable: %v", err)
		return false
	}
	// The history starts hidden: the window shows a hint until the first
	// message arrives.
	m := L.msgs
	cw.history, _, err = procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16("RICHEDIT50W"))), 0,
		wsChild|wsVScroll|esMultiline|esAutoVScroll|esReadonly,
		uintptr(m.Left), uintptr(m.Top), uintptr(m.Right-m.Left), uintptr(m.Bottom-m.Top), hwnd, idHistory, hInst, 0)
	if cw.history == 0 {
		log.Printf("chat: creating history failed: %v", err)
		return false
	}
	e := L.inputEdit
	cw.input, _, err = procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16("EDIT"))), 0,
		wsChild|wsVisible|esAutoHScroll|wsTabStop,
		uintptr(e.Left), uintptr(e.Top), uintptr(e.Right-e.Left), uintptr(e.Bottom-e.Top), hwnd, idInput, hInst, 0)
	if cw.input == 0 {
		log.Printf("chat: creating input failed: %v", err)
		return false
	}
	s := L.send
	cw.send, _, err = procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))), uintptr(unsafe.Pointer(u16("Send"))),
		wsChild|wsVisible|wsTabStop|bsOwnerDraw,
		uintptr(s.Left), uintptr(s.Top), uintptr(s.Right-s.Left), uintptr(s.Bottom-s.Top), hwnd, idSend, hInst, 0)
	if cw.send == 0 {
		log.Printf("chat: creating send failed: %v", err)
		return false
	}
	// Subclass the input box so Enter submits (a single-line EDIT ignores it by
	// default) and so it can show a placeholder while empty.
	op, _, err := procSetWindowLongPtr.Call(cw.input, gwlpWndProc, chatEditSubclassCB)
	if op == 0 {
		log.Printf("chat: subclassing input failed: %v", err)
		return false
	}
	origEditProc = op

	procSendMessage.Call(cw.input, wmSetFont, cw.fontBody, 1)
	procSendMessage.Call(cw.history, wmSetFont, cw.fontBody, 1)
	procSendMessage.Call(cw.history, emSetBkgndColor, 0, clrChatBg)
	base := chatCharFormat{Mask: cfmBold | cfmItalic | cfmColor | cfmSize | cfmFace, Color: clrChatText, Height: 200}
	base.setFace()
	procSendMessage.Call(cw.history, emSetCharFormat, scfAll, uintptr(unsafe.Pointer(&base)))
	return true
}

// reveal shows the window without taking the focus. It raises the window over
// other always-on-top ones, restores it when minimized (SW_SHOWNA would not),
// and recovers it from a disconnected display.
func (cw *chatWindow) reveal() bool {
	const hwndTopmost = ^uintptr(0)
	const swpNoSize, swpNoMove, swpNoZOrder, swpNoActivate, swpShowWindow = 1, 2, 4, 0x10, 0x40
	if ok, _, err := procSetWindowPos.Call(cw.hwnd, hwndTopmost, 0, 0, 0, 0,
		swpNoSize|swpNoMove|swpNoActivate|swpShowWindow); ok == 0 {
		log.Printf("chat: SetWindowPos(show) failed: %v", err)
		return false
	}
	visible, _, _ := procIsWindowVisible.Call(cw.hwnd)
	iconic, _, _ := procIsIconic.Call(cw.hwnd)
	if visible == 0 || iconic != 0 {
		procShowWindow.Call(cw.hwnd, swShowNoActivate)
	}
	if monitor, _, _ := procMonitorFromWindow.Call(cw.hwnd, 0); monitor == 0 {
		var work winRect
		if ok, _, err := procSystemParametersInf.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0); ok != 0 {
			if moved, _, err := procSetWindowPos.Call(cw.hwnd, 0, uintptr(work.Left), uintptr(work.Top), 0, 0, swpNoSize|swpNoActivate|swpNoZOrder); moved == 0 {
				log.Printf("chat: SetWindowPos(move) failed: %v", err)
			}
		} else {
			log.Printf("chat: SPI_GETWORKAREA failed during reveal: %v", err)
		}
	}
	return true
}

// origEditProc holds the input EDIT's original window procedure so the subclass
// can defer other messages to it.
var origEditProc uintptr

// editSubclassProc intercepts Enter in the input box and turns it into a Send
// click, and paints the placeholder over an empty box; everything else falls
// through to the stock EDIT behavior.
func editSubclassProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	if msg == wmKeyDown && wparam == vkReturn {
		if activeChat != nil {
			procSendMessage.Call(activeChat.hwnd, wmCommand, idSend, 0)
		}
		return 0
	}
	if msg == wmChar && wparam == vkReturn { // swallow the CR so the edit doesn't beep
		return 0
	}
	r, _, _ := procCallWindowProc.Call(origEditProc, hwnd, msg, wparam, lparam)
	if msg == wmPaint && activeChat != nil {
		if n, _, _ := procGetWindowTextLength.Call(hwnd); n == 0 {
			activeChat.paintPlaceholder(hwnd)
		}
	}
	return r
}

// paintPlaceholder draws the hint where typed text starts: at the top of the
// box (a single-line EDIT does not center its text) after its left margin, so
// nothing moves when typing begins. The caret is hidden meanwhile, so the
// drawing does not leave part of it behind.
func (cw *chatWindow) paintPlaceholder(edit uintptr) {
	hdc, _, _ := procGetDC.Call(edit)
	if hdc == 0 {
		return
	}
	procHideCaret.Call(edit)
	var rc winRect
	procGetClientRect.Call(edit, uintptr(unsafe.Pointer(&rc)))
	margins, _, _ := procSendMessage.Call(edit, emGetMargins, 0, 0)
	rc.Left += int32(margins & 0xffff)
	drawChatText(hdc, cw.fontBody, clrChatMuted, chatPlaceholder, rc, dtLeft|dtSingleLine|dtNoPrefix|dtEndEllipsis)
	procShowCaret.Call(edit)
	procReleaseDC.Call(edit, hdc)
}

func (cw *chatWindow) loop() {
	var m msgStruct
	for {
		r, _, err := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) < 0 {
			log.Printf("chat: GetMessage failed: %v", err)
			return
		}
		if r == 0 { // WM_QUIT
			select {
			case <-cw.stop:
			default:
				log.Print("chat: unexpected WM_QUIT")
			}
			return
		}
		procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// append never waits on the UI thread. Keep a bounded backlog while a
// desktop is unavailable and coalesce wake-ups during a burst.
func (cw *chatWindow) append(line string) {
	if cw == nil {
		return
	}
	cw.mu.Lock()
	defer cw.mu.Unlock()
	select {
	case <-cw.stop:
		return
	default:
	}
	const maxPending = 256
	if len(cw.pending) == maxPending {
		cw.pending[0] = ""
		cw.pending = cw.pending[1:]
	}
	cw.pending = append(cw.pending, line)
	if cw.target == 0 {
		select {
		case cw.retry <- struct{}{}:
		default:
		}
		return
	}
	procPostMessage.Call(cw.target, wmApp+2, 0, 0)
}

// CHARFORMATW, not CHARFORMAT2: explicit layout is identical on amd64/arm64.
type chatCharFormat struct {
	Size, Mask, Effects uint32
	Height, Offset      int32
	Color               uint32
	Charset, Pitch      byte
	Face                [32]uint16
}

func (f *chatCharFormat) setFace() {
	name, _ := syscall.UTF16FromString("Segoe UI")
	copy(f.Face[:], name)
	f.Size = uint32(unsafe.Sizeof(*f))
}

// chatParaFormat is PARAFORMAT2 (188 bytes on every Windows architecture).
type chatParaFormat struct {
	Size            uint32
	Mask            uint32
	Numbering       uint16
	Effects         uint16
	StartIndent     int32
	RightIndent     int32
	Offset          int32
	Alignment       uint16
	TabCount        int16
	Tabs            [32]int32
	SpaceBefore     int32
	SpaceAfter      int32
	LineSpacing     int32
	Style           int16
	LineSpacingRule byte
	OutlineLevel    byte
	ShadingWeight   uint16
	ShadingStyle    uint16
	NumberingStart  uint16
	NumberingStyle  uint16
	NumberingTab    uint16
	BorderSpace     uint16
	BorderWidth     uint16
	Borders         uint16
}

// chatMessage is a queued line split into who sent it and what they said. A
// line with no sender is a notice from the session itself.
type chatMessage struct {
	sender string
	color  uint32
	body   string
}

func (cw *chatWindow) parseLine(line string) chatMessage {
	switch {
	case strings.HasPrefix(line, "Tech: "):
		return chatMessage{cw.techLabel, clrChatTech, strings.TrimPrefix(line, "Tech: ")}
	case strings.HasPrefix(line, "You: "):
		return chatMessage{cw.self, clrChatYou, strings.TrimPrefix(line, "You: ")}
	case strings.HasPrefix(line, chatGuestPrefix):
		// A guest line reads "<name> (guest): <text>" (guestChatText).
		rest := strings.TrimPrefix(line, chatGuestPrefix)
		if i := guestSeparator(rest); i > 0 {
			return chatMessage{rest[:i], clrChatGuest, rest[i+2:]}
		}
		return chatMessage{"", clrChatMuted, rest}
	}
	return chatMessage{"", clrChatMuted, line}
}

// write inserts text at the end of the history in the given style.
func (cw *chatWindow) write(text string, color uint32, twips int32, effects uint32) {
	f := chatCharFormat{Mask: cfmBold | cfmItalic | cfmColor | cfmSize | cfmFace, Effects: effects, Color: color, Height: twips}
	f.setFace()
	procSendMessage.Call(cw.history, emSetSel, chatEndOfText, chatEndOfText)
	procSendMessage.Call(cw.history, emSetCharFormat, scfSelection, uintptr(unsafe.Pointer(&f)))
	// RichEdit parses an insert that starts with "{\rtf" or "{\urtf" as RTF, and
	// a guest writes some of this text. Ending each insert at a brace keeps the
	// brace and the keyword apart, so the text always shows as it was written.
	for _, part := range strings.SplitAfter(text, "{") {
		if part != "" {
			procSendMessage.Call(cw.history, emReplaceSel, 0, uintptr(unsafe.Pointer(u16(part))))
		}
	}
}

// paragraph starts a new paragraph (except for the very first) with spacePx
// of space above it and the given alignment. Every paragraph keeps a right
// margin, so wrapped text does not run up to the window's edge.
func (cw *chatWindow) paragraph(spacePx int, align uint16) {
	if cw.paras > 0 {
		cw.write("\r", clrChatText, 200, 0)
	}
	cw.paras++
	pf := chatParaFormat{
		Mask:        pfmSpaceBefore | pfmAlignment | pfmRightIndent,
		SpaceBefore: int32(spacePx * twipsPerPx),
		Alignment:   align,
		RightIndent: int32(chatPadX * twipsPerPx),
	}
	pf.Size = uint32(unsafe.Sizeof(pf))
	procSendMessage.Call(cw.history, emSetSel, chatEndOfText, chatEndOfText)
	procSendMessage.Call(cw.history, emSetParaFormat, 0, uintptr(unsafe.Pointer(&pf)))
}

func (cw *chatWindow) flushMessages() {
	cw.mu.Lock()
	lines := cw.pending
	cw.pending = nil
	cw.mu.Unlock()
	if len(lines) == 0 {
		return
	}
	if cw.paras == 0 {
		// The first message replaces the hint with the history.
		procShowWindow.Call(cw.history, swShowNA)
		procInvalidateRect.Call(cw.hwnd, 0, 1)
	}
	for _, line := range lines {
		m := cw.parseLine(line)
		minute := time.Now().Format("15:04")
		gap := 14
		if cw.paras == 0 {
			gap = 0
		}
		switch {
		case m.sender == "":
			// A notice from the session itself, such as the input lock.
			cw.paragraph(gap, pfaCenter)
			cw.write(m.body, clrChatNotice, 180, 0)
			cw.lastSender = ""
		case m.sender == cw.lastSender && m.color == cw.lastColor && minute == cw.lastMinute:
			// A burst from the same person reads as one message.
			cw.paragraph(4, pfaLeft)
			cw.write(m.body, clrChatText, 200, 0)
		default:
			cw.paragraph(gap, pfaLeft)
			cw.write(m.sender, m.color, 200, cfeBold)
			cw.write("  "+minute, clrChatMuted, 170, 0)
			cw.paragraph(2, pfaLeft)
			cw.write(m.body, clrChatText, 200, 0)
			cw.lastSender, cw.lastMinute, cw.lastColor = m.sender, minute, m.color
		}
	}
	// A read-only history without focus does not follow its own caret: scroll
	// it to the newest line, or the person has to scroll down to see it.
	procSendMessage.Call(cw.history, wmVScroll, sbBottom, 0)
	cw.reveal()
}

func (cw *chatWindow) close() {
	if cw == nil {
		return
	}
	cw.mu.Lock()
	defer cw.mu.Unlock()
	select {
	case <-cw.stop:
		return
	default:
		close(cw.stop)
	}
	if cw.target != 0 {
		procPostMessage.Call(cw.target, wmApp+1, 0, 0)
	}
}

// ---- painting ----

func fillChatRect(hdc uintptr, r winRect, color uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(color))
	if brush == 0 {
		return
	}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), brush)
	procDeleteObject.Call(brush)
}

func roundChatRect(hdc uintptr, r winRect, radius, penWidth int, border, fill uint32) {
	// Inside the frame: a wide focus border stays within the box that is repainted.
	pen, _, _ := procCreatePen.Call(psInsideFrame, uintptr(penWidth), uintptr(border))
	brush, _, _ := procCreateSolidBrush.Call(uintptr(fill))
	if pen == 0 || brush == 0 {
		procDeleteObject.Call(pen)
		procDeleteObject.Call(brush)
		return
	}
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	oldBrush, _, _ := procSelectObject.Call(hdc, brush)
	procRoundRect.Call(hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), uintptr(radius), uintptr(radius))
	procSelectObject.Call(hdc, oldPen)
	procSelectObject.Call(hdc, oldBrush)
	procDeleteObject.Call(pen)
	procDeleteObject.Call(brush)
}

func drawChatText(hdc, font uintptr, color uint32, text string, r winRect, flags uintptr) {
	old, _, _ := procSelectObject.Call(hdc, font)
	procSetBkMode.Call(hdc, bkTransparent)
	procSetTextColor.Call(hdc, uintptr(color))
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16(text))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
	procSelectObject.Call(hdc, old)
}

func (cw *chatWindow) paint(hdc uintptr) {
	L := &cw.layout
	px := L.px
	fillChatRect(hdc, winRect{0, 0, int32(L.w), int32(L.composerTop)}, clrChatBg)
	cw.paintBrand(hdc, L, cw.fontBrand, cw.fontSmall, chatHeaderTag)

	// Until the first message: what this window is for.
	if cw.paras == 0 {
		m := L.msgs
		// Centered on the window, not on the history (which reaches the right edge).
		inner := winRect{int32(px(chatPadX + 8)), m.Top, int32(L.w - px(chatPadX+8)), m.Bottom}
		mid := (m.Top + m.Bottom) / 2
		title := winRect{inner.Left, mid - int32(px(30)), inner.Right, mid - int32(px(8))}
		drawChatText(hdc, cw.fontStrong, clrChatText, chatHintTitle, title, dtCenter|dtSingleLine|dtVCenter|dtNoPrefix)
		body := winRect{inner.Left, mid - int32(px(4)), inner.Right, mid + int32(px(40))}
		drawChatText(hdc, cw.fontBody, clrChatMuted, chatHintBody, body, dtCenter|dtWordBreak|dtNoPrefix)
	}

	// Composer: a light band with the bordered input box.
	fillChatRect(hdc, winRect{0, int32(L.composerTop), int32(L.w), int32(L.h)}, clrChatComposer)
	fillChatRect(hdc, winRect{0, int32(L.composerTop), int32(L.w), int32(L.composerTop + max(1, px(1)))}, clrChatDivider)
	border, width := uint32(clrChatBorder), max(1, px(1))
	if cw.focused {
		border, width = clrChatAccent, max(2, px(2))
	}
	roundChatRect(hdc, L.inputBox, px(chatRadius), width, border, clrChatBg)
}

func (cw *chatWindow) drawSend(d drawItemStruct) {
	fillChatRect(d.HDC, d.RcItem, clrChatComposer)
	fill := uint32(clrChatAccent)
	if d.ItemState&odsSelected != 0 {
		fill = clrChatAccentDown
	}
	roundChatRect(d.HDC, d.RcItem, cw.layout.px(chatRadius), 1, fill, fill)
	drawChatText(d.HDC, cw.fontStrong, 0x00FFFFFF, "Send", d.RcItem, dtCenter|dtVCenter|dtSingleLine|dtNoPrefix)
}

func (cw *chatWindow) submit() {
	text := getWindowText(cw.input)
	if text == "" {
		return
	}
	if cw.onSend != nil {
		go cw.onSend(text) // never block the Win32 UI/relay reader
	}
	cw.append("You: " + text)
	procSendMessage.Call(cw.input, 0x000C, 0, uintptr(unsafe.Pointer(u16("")))) // WM_SETTEXT ""
}

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	cw := activeChat
	switch msg {
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && cw != nil {
			cw.paint(hdc)
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmCtlEdit, wmCtlStatic:
		// The input box: white with dark text (wparam = HDC).
		procSetBkColor.Call(wparam, clrChatBg)
		procSetTextColor.Call(wparam, clrChatText)
		return chatBackground()
	case wmDrawItem:
		if cw != nil && wparam == idSend && lparam != 0 {
			cw.drawSend(drawItemFromMessage(lparam))
			return 1
		}
	case wmLButtonDown:
		// A click anywhere in the input box (its padding too) puts the caret
		// in it.
		if cw != nil {
			x, y := int32(int16(lparam&0xffff)), int32(int16((lparam>>16)&0xffff))
			b := cw.layout.inputBox
			if x >= b.Left && x < b.Right && y >= b.Top && y < b.Bottom {
				procSetFocus.Call(cw.input)
			}
		}
		return 0
	case wmCommand:
		if cw == nil {
			return 0
		}
		id, code := wparam&0xffff, wparam>>16
		switch {
		case id == idSend && code == 0:
			cw.submit()
		case id == idInput && (code == enSetFocus || code == enKillFocus):
			cw.focused = code == enSetFocus
			b := cw.layout.inputBox
			procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(&b)), 0)
		case id == idInput && code == enChange:
			// Repaint the whole box, so the placeholder comes and goes cleanly.
			procInvalidateRect.Call(cw.input, 0, 1)
		}
		return 0
	case wmApp + 2:
		if cw != nil {
			cw.flushMessages()
		}
		return 0
	case wmClose:
		// X just hides the window; the session keeps running.
		log.Print("chat: hidden by WM_CLOSE")
		procShowWindow.Call(hwnd, swHide)
		return 0
	case wmApp + 1:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		// Partial creation also destroys the frame. A WM_QUIT left in the
		// queue would immediately stop the next successful attempt.
		if cw != nil {
			cw.mu.Lock()
			published := cw.target == hwnd
			cw.hwnd = 0
			cw.target = 0
			cw.mu.Unlock()
			if published {
				procPostQuit.Call(0)
			}
		}
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wparam, lparam)
	return r
}

func getWindowText(h uintptr) string {
	if activeChat == nil {
		return ""
	}
	buf := activeChat.textBuffer[:]
	n, _, _ := procSendMessage.Call(h, 0x000D, uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0]))) // WM_GETTEXT
	if n >= uintptr(len(buf)) {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf[:n]))
}
