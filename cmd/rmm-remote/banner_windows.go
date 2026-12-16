//go:build windows

package main

import (
	"log"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var (
	procCreateRoundRectRgn    = gdi32.NewProc("CreateRoundRectRgn")
	procSetWindowRgn          = user32.NewProc("SetWindowRgn")
	procSetLayeredWindowAttrs = user32.NewProc("SetLayeredWindowAttributes")
)

const (
	wsPopup         = 0x80000000
	wsExTransparent = 0x00000020
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000
	lwaAlpha        = 0x00000002

	bannerW      = 176
	bannerH      = 24
	bannerMargin = 6

	// Subtle dark pill background (#18181A), border (#3A3A3F), text (#E6E6EA).
	clrBannerBg     = 0x001A1818
	clrBannerBorder = 0x003F3A3A
	clrBannerText   = 0x00EAE6E6
)

// sessionBanner displays the subtle top-center rounded dark pill
// "Remote session active" without stealing focus or intercepting clicks.
// It intentionally remains visible to both the local user and screen capture.
type sessionBanner struct {
	hwnd  uintptr
	font  uintptr
	brush uintptr
	pen   uintptr
}

var (
	activeBanner   *sessionBanner
	bannerWndProcP = syscall.NewCallback(bannerWndProc)
)

func openSessionBanner() *sessionBanner {
	b := &sessionBanner{}
	activeBanner = b
	ready := make(chan struct{})
	go func() {
		var once sync.Once
		defer once.Do(func() { close(ready) })
		defer func() {
			if r := recover(); r != nil {
				log.Printf("banner: window crashed: %v", r)
			}
		}()
		runtime.LockOSThread()
		b.create()
		once.Do(func() { close(ready) })
		b.loop()
	}()
	<-ready
	return b
}

func primaryMonitorOrigin() (x, y, w int32) {
	mons := listMonitors()
	for _, m := range mons {
		if m.Primary && m.W > 0 {
			return m.X, m.Y, m.W
		}
	}
	if len(mons) > 0 && mons[0].W > 0 {
		return mons[0].X, mons[0].Y, mons[0].W
	}
	sw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	if sw == 0 {
		sw = 1280
	}
	return 0, 0, int32(sw)
}

func (b *sessionBanner) create() {
	hInst, _, _ := procGetModuleH.Call(0)
	b.brush, _, _ = procCreateSolidBrush.Call(clrBannerBg)
	b.pen, _, _ = procCreatePen.Call(psSolid, 1, clrBannerBorder)
	b.font, _, _ = procCreateFont.Call(
		^uintptr(0)-11, 0, 0, 0, 500, 0, 0, 0, 1, 0, 0, 5, 0, // ~12px medium ClearType
		uintptr(unsafe.Pointer(u16("Segoe UI"))))

	className := u16("RMMSessionBanner")
	wc := wndClassExW{
		lpfnWndProc:   bannerWndProcP,
		hInstance:     hInst,
		hbrBackground: b.brush,
		lpszClassName: className,
	}
	wc.cbSize = uint32(unsafe.Sizeof(wc))
	if atom, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 && err != syscall.Errno(1410) {
		log.Printf("banner: RegisterClassEx failed: %v", err)
		b.cleanupGDI()
		return
	}

	mx, my, mw := primaryMonitorOrigin()
	x := int(mx) + (int(mw)-bannerW)/2
	y := int(my) + bannerMargin

	exStyle := uintptr(wsExTopmost | wsExToolwindow | wsExNoActivate | wsExTransparent | wsExLayered)
	hwnd, _, _ := procCreateWindow.Call(
		exStyle, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(u16(sessionBannerText))),
		wsPopup, uintptr(x), uintptr(y), bannerW, bannerH, 0, 0, hInst, 0)
	if hwnd == 0 {
		log.Printf("banner: CreateWindowEx failed")
		b.cleanupGDI()
		return
	}
	b.hwnd = hwnd
	// Subtle ~82% translucency; stays visible in both local display and capture.
	procSetLayeredWindowAttrs.Call(hwnd, 0, 210, lwaAlpha)
	if rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, bannerW+1, bannerH+1, 12, 12); rgn != 0 {
		if ok, _, _ := procSetWindowRgn.Call(hwnd, rgn, 1); ok == 0 {
			procDeleteObject.Call(rgn)
		}
	}
	procShowWindow.Call(hwnd, swShowNA)
}

func (b *sessionBanner) cleanupGDI() {
	if b.brush != 0 {
		procDeleteObject.Call(b.brush)
		b.brush = 0
	}
	if b.pen != 0 {
		procDeleteObject.Call(b.pen)
		b.pen = 0
	}
	if b.font != 0 {
		procDeleteObject.Call(b.font)
		b.font = 0
	}
}

func (b *sessionBanner) loop() {
	if b.hwnd == 0 {
		return
	}
	var m msgStruct
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || r == ^uintptr(0) {
			return
		}
		procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (b *sessionBanner) close() {
	if b == nil || b.hwnd == 0 {
		return
	}
	procPostMessage.Call(b.hwnd, wmApp+1, 0, 0)
}

func bannerWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	b := activeBanner
	switch msg {
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && b != nil {
			oldPen, _, _ := procSelectObject.Call(hdc, b.pen)
			oldBrush, _, _ := procSelectObject.Call(hdc, b.brush)
			procRoundRect.Call(hdc, 0, 0, bannerW, bannerH, 12, 12)
			procSelectObject.Call(hdc, oldBrush)
			procSelectObject.Call(hdc, oldPen)

			oldFont, _, _ := procSelectObject.Call(hdc, b.font)
			procSetBkMode.Call(hdc, bkTransparent)
			procSetTextColor.Call(hdc, clrBannerText)
			rc := winRect{Left: 0, Top: 0, Right: bannerW, Bottom: bannerH}
			txt := u16(sessionBannerText)
			procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(txt)), ^uintptr(0), uintptr(unsafe.Pointer(&rc)), dtCenter|dtVCenter|dtSingleLine)
			procSelectObject.Call(hdc, oldFont)
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmApp + 1:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		if b != nil {
			if b.font != 0 {
				procDeleteObject.Call(b.font)
			}
			if b.pen != 0 {
				procDeleteObject.Call(b.pen)
			}
			if b.brush != 0 {
				procDeleteObject.Call(b.brush)
			}
		}
		procPostQuit.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wparam, lparam)
	return r
}
