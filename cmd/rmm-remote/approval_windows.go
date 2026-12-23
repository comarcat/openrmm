//go:build windows

package main

import (
	"log"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/p1ngu/rmm/internal/models"
)

var (
	procSetTimer            = user32.NewProc("SetTimer")
	procKillTimer           = user32.NewProc("KillTimer")
	procSetFocus            = user32.NewProc("SetFocus")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procSetWindowTextW      = user32.NewProc("SetWindowTextW")
)

const (
	wmTimer  = 0x0113
	vkEscape = 0x1B

	idApprovalAllow     = 201
	idApprovalDeny      = 202
	idApprovalCountdown = 203
	idApprovalMessage   = 204
	idApprovalTimer     = 1

	odsFocus = 0x0010

	// Layout in 96-DPI units, scaled like the chat's (chatLayout): the same
	// header as the chat, the request, and a footer band with the buttons.
	approvalClientW = 420
	approvalHeaderH = brandHeaderH
	approvalFooterH = 56
	approvalClientH = 216
	approvalBtnW    = 88
	approvalBtnH    = 32
)

// approvalLayout is the approval window's geometry in device pixels.
type approvalLayout struct {
	chatLayout // dpi and px()
	footerTop  int
	message    winRect
	countdown  winRect
	allow      winRect
	deny       winRect
}

func newApprovalLayout(dpi int) approvalLayout {
	l := approvalLayout{chatLayout: chatLayout{dpi: dpi}}
	px := l.px
	l.w, l.h = px(approvalClientW), px(approvalClientH)
	l.headerH = px(approvalHeaderH)
	l.footerTop = l.h - px(approvalFooterH)
	pad := px(chatPadX)
	l.message = winRect{int32(pad), int32(l.headerH + px(12)), int32(l.w - pad), int32(l.headerH + px(12+54))}
	l.countdown = winRect{int32(pad), l.message.Bottom + int32(px(4)), int32(l.w - pad), l.message.Bottom + int32(px(24))}
	top := int32(l.footerTop + (px(approvalFooterH)-px(approvalBtnH))/2)
	l.deny = winRect{int32(l.w - pad - px(approvalBtnW)), top, int32(l.w - pad), top + int32(px(approvalBtnH))}
	l.allow = winRect{l.deny.Left - int32(px(8+approvalBtnW)), top, l.deny.Left - int32(px(8)), top + int32(px(approvalBtnH))}
	l.logoX = pad
	l.markSize = px(chatMarkSize)
	return l
}

type approvalDialogState struct {
	hwnd      uintptr
	countdown uintptr
	denyBtn   uintptr
	brandHeader
	layout     approvalLayout
	fontBody   uintptr
	fontStrong uintptr
	fontBrand  uintptr
	fontSmall  uintptr
	deadline   time.Time
	result     string
	decided    bool
	mu         sync.Mutex
}

var (
	activeApproval   *approvalDialogState
	approvalWndProcP = syscall.NewCallback(approvalWndProc)
)

func (s *approvalDialogState) finish(decision string) {
	s.mu.Lock()
	if s.decided {
		s.mu.Unlock()
		return
	}
	s.decided = true
	s.result = decision
	hwnd := s.hwnd
	s.mu.Unlock()
	if hwnd != 0 {
		procDestroyWindow.Call(hwnd)
	}
}

func showApprovalPrompt(req approvalRequest) string {
	done := make(chan string, 1)
	go func() {
		runtime.LockOSThread()
		result := models.RemoteConsentDenied
		defer func() {
			if r := recover(); r != nil {
				log.Printf("approval: dialog crashed: %v", r)
				result = models.RemoteConsentDenied
			}
			// Finish cleanup before another dialog can use activeApproval.
			done <- result
		}()

		st := &approvalDialogState{
			deadline: time.Now().Add(req.Timeout),
			result:   models.RemoteConsentDenied,
		}
		activeApproval = st
		defer func() {
			activeApproval = nil
		}()

		// DPI aware before the window exists, as the chat (chat_windows.go):
		// otherwise Windows stretches it at 125% and up.
		procSetDPIAware.Call()
		hInst, _, _ := procGetModuleH.Call(0)
		st.layout = newApprovalLayout(systemDPI())
		L := &st.layout
		st.fontBody = chatFont(L.dpi, 10, 400)
		st.fontStrong = chatFont(L.dpi, 10, 600)
		st.fontBrand = chatFont(L.dpi, 13, 600)
		st.fontSmall = chatFont(L.dpi, 9, 400)

		// The header shows the company logo and name, or the OpenRMM mark and
		// name; the title bar shows neither (no small icon,
		// WS_EX_DLGMODALFRAME). The big icon is for the taskbar and Alt+Tab.
		hIcon := st.loadBrand(hInst, &L.chatLayout, req.LogoImg, req.CompanyName)
		defer func() {
			for _, obj := range []uintptr{st.fontBody, st.fontStrong, st.fontBrand, st.fontSmall} {
				if obj != 0 {
					procDeleteObject.Call(obj)
				}
			}
			st.freeBrand()
		}()

		if err := registerWindowClass("RMMApprovalDialog", approvalWndProcP, hInst); err != nil {
			log.Printf("approval: %v", err)
			return
		}

		const style = wsCaption | wsSysMenu | wsClipChildren
		const exStyle = wsExTopmost | wsExDlgModalFrame
		frame := winRect{0, 0, int32(L.w), int32(L.h)}
		procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&frame)), style, 0, exStyle)
		outerW, outerH := int(frame.Right-frame.Left), int(frame.Bottom-frame.Top)
		mx, my, mw := primaryMonitorOrigin()
		sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
		if sh == 0 {
			sh = 720
		}
		x := int(mx) + (int(mw)-outerW)/2
		y := int(my) + (int(sh)-outerH)/2

		hwnd, _, _ := procCreateWindow.Call(
			exStyle, uintptr(unsafe.Pointer(u16("RMMApprovalDialog"))), uintptr(unsafe.Pointer(u16(req.Title))),
			style, uintptr(x), uintptr(y), uintptr(outerW), uintptr(outerH), 0, 0, hInst, 0)
		if hwnd == 0 {
			log.Printf("approval: CreateWindowEx failed")
			return
		}
		st.hwnd = hwnd
		if hIcon != 0 {
			procSendMessage.Call(hwnd, 0x0080, 1, hIcon) // WM_SETICON, ICON_BIG only
		}

		// Light, like the chat: rounded corners, a white title bar running into
		// the white header, and no title or icon drawn in it (the title stays
		// set for the taskbar, Alt+Tab and screen readers).
		pref := int32(dwmcpRound)
		procDwmSetWindowAttribute.Call(hwnd, dwmaCornerPref, uintptr(unsafe.Pointer(&pref)), 4)
		caption := uint32(clrChatBg)
		procDwmSetWindowAttribute.Call(hwnd, dwmaCaptionColor, uintptr(unsafe.Pointer(&caption)), 4)
		if procSetWindowThemeAttribute.Find() == nil {
			opts := wtaOptions{Flags: wtncaNoDrawCaption | wtncaNoDrawIcon, Mask: wtncaNoDrawCaption | wtncaNoDrawIcon}
			procSetWindowThemeAttribute.Call(hwnd, wtaNonClient, uintptr(unsafe.Pointer(&opts)), unsafe.Sizeof(opts))
		}

		// The request and the countdown stay STATIC controls, so screen readers
		// read them; the buttons are owner drawn but keep their text.
		child := func(class, text string, style uintptr, r winRect, id uintptr) uintptr {
			h, _, _ := procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16(class))), uintptr(unsafe.Pointer(u16(text))),
				wsChild|wsVisible|style, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
				hwnd, id, hInst, 0)
			return h
		}
		// Without ssNoPrefix, a "&" in the technician's name would not show.
		msgLbl := child("STATIC", req.Message, ssNoPrefix, L.message, idApprovalMessage)
		st.countdown = child("STATIC", "Auto-denies in "+formatCountdown(req.Timeout), 0, L.countdown, idApprovalCountdown)
		allowBtn := child("BUTTON", "Allow", wsTabStop|bsOwnerDraw, L.allow, idApprovalAllow)
		st.denyBtn = child("BUTTON", "Deny", wsTabStop|bsOwnerDraw, L.deny, idApprovalDeny)
		procSendMessage.Call(msgLbl, wmSetFont, st.fontStrong, 1)
		procSendMessage.Call(st.countdown, wmSetFont, st.fontBody, 1)
		procSendMessage.Call(allowBtn, wmSetFont, st.fontStrong, 1)
		procSendMessage.Call(st.denyBtn, wmSetFont, st.fontStrong, 1)

		procSetTimer.Call(hwnd, idApprovalTimer, 1000, 0)
		procShowWindow.Call(hwnd, swShow)
		procSetForegroundWindow.Call(hwnd)
		procSetFocus.Call(st.denyBtn)

		// Cancel listener: if the technician disconnects or cancels, dismiss immediately.
		cancelStop := make(chan struct{})
		go func() {
			select {
			case <-req.Cancel:
				st.mu.Lock()
				target := uintptr(0)
				if !st.decided {
					target = st.hwnd
				}
				st.mu.Unlock()
				if target != 0 {
					procPostMessage.Call(target, wmApp+3, 0, 0)
				}
			case <-cancelStop:
			}
		}()

		var m msgStruct
		for {
			r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if r == 0 || r == ^uintptr(0) {
				break
			}
			if m.message == wmKeyDown && m.wParam == vkEscape {
				st.finish(models.RemoteConsentDenied)
				continue
			}
			procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
		}
		close(cancelStop)
		result = st.result
	}()

	return <-done
}

func approvalWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	st := activeApproval
	switch msg {
	case wmCtlStatic:
		if st != nil {
			color := uintptr(clrChatText)
			if lparam == st.countdown {
				color = clrChatNotice
			}
			procSetBkColor.Call(wparam, clrChatBg)
			procSetTextColor.Call(wparam, color)
			return chatBackground()
		}
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && st != nil {
			st.paint(hdc)
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmDrawItem:
		if st != nil && lparam != 0 && (wparam == idApprovalAllow || wparam == idApprovalDeny) {
			st.drawButton(drawItemFromMessage(lparam))
			return 1
		}
	case wmTimer:
		if st != nil && wparam == idApprovalTimer {
			rem := time.Until(st.deadline)
			if rem <= 0 {
				procKillTimer.Call(hwnd, idApprovalTimer)
				st.finish(models.RemoteConsentTimeout)
				return 0
			}
			procSetWindowTextW.Call(st.countdown, uintptr(unsafe.Pointer(u16("Auto-denies in "+formatCountdown(rem)))))
		}
		return 0
	case wmCommand:
		if st != nil && wparam>>16 == 0 {
			switch wparam & 0xffff {
			case idApprovalAllow:
				procKillTimer.Call(hwnd, idApprovalTimer)
				st.finish(models.RemoteConsentApproved)
			case idApprovalDeny:
				procKillTimer.Call(hwnd, idApprovalTimer)
				st.finish(models.RemoteConsentDenied)
			}
		}
		return 0
	case wmApp + 3:
		if st != nil {
			procKillTimer.Call(hwnd, idApprovalTimer)
			st.finish("canceled")
		}
		return 0
	case wmClose:
		if st != nil {
			procKillTimer.Call(hwnd, idApprovalTimer)
			st.finish(models.RemoteConsentDenied)
		}
		return 0
	case wmDestroy:
		procPostQuit.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wparam, lparam)
	return r
}

// paint draws the header (the chat's, saying what the window is for) and the
// footer band behind the buttons.
func (st *approvalDialogState) paint(hdc uintptr) {
	L := &st.layout
	px := L.px
	fillChatRect(hdc, winRect{0, 0, int32(L.w), int32(L.footerTop)}, clrChatBg)
	st.paintBrand(hdc, &L.chatLayout, st.fontBrand, st.fontSmall, approvalHeaderTag)

	fillChatRect(hdc, winRect{0, int32(L.footerTop), int32(L.w), int32(L.h)}, clrChatComposer)
	fillChatRect(hdc, winRect{0, int32(L.footerTop), int32(L.w), int32(L.footerTop + max(1, px(1)))}, clrChatDivider)
}

// drawButton draws Allow in the accent color and Deny as an outlined button.
// The one with the keyboard focus (Deny, at first) gets an inner focus ring.
func (st *approvalDialogState) drawButton(d drawItemStruct) {
	px := st.layout.px
	fillChatRect(d.HDC, d.RcItem, clrChatComposer)
	pressed := d.ItemState&odsSelected != 0
	var fill, border, text uint32
	if d.CtlID == idApprovalAllow {
		fill, border, text = clrChatAccent, clrChatAccent, 0x00FFFFFF
		if pressed {
			fill, border = clrChatAccentDown, clrChatAccentDown
		}
	} else {
		fill, border, text = clrChatBg, clrChatBorder, clrChatText
		if pressed {
			fill = clrChatDivider
		}
	}
	roundChatRect(d.HDC, d.RcItem, px(chatRadius), max(1, px(1)), border, fill)
	if d.ItemState&odsFocus != 0 {
		ring := d.RcItem
		inset := int32(px(2))
		if d.CtlID != idApprovalAllow {
			inset = 0 // the ring replaces the grey outline
		}
		ring.Left, ring.Top, ring.Right, ring.Bottom = ring.Left+inset, ring.Top+inset, ring.Right-inset, ring.Bottom-inset
		ringColor := uint32(clrChatAccent)
		if d.CtlID == idApprovalAllow {
			ringColor = 0x00FFFFFF
		}
		roundChatRect(d.HDC, ring, px(chatRadius), max(2, px(2)), ringColor, fill)
	}
	label := "Deny"
	if d.CtlID == idApprovalAllow {
		label = "Allow"
	}
	drawChatText(d.HDC, st.fontStrong, text, label, d.RcItem, dtCenter|dtVCenter|dtSingleLine|dtNoPrefix)
}
