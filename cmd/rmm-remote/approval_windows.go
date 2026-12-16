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
	idApprovalTimer     = 1

	approvalWinW = 432
	approvalWinH = 196
)

type approvalDialogState struct {
	hwnd      uintptr
	countdown uintptr
	denyBtn   uintptr
	logoBmp   uintptr
	fallbackI uintptr
	customI   uintptr
	customISm uintptr
	bgBrush   uintptr
	font      uintptr
	boldFont  uintptr
	deadline  time.Time
	result    string
	decided   bool
	mu        sync.Mutex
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

func promptEndUserApproval(req approvalRequest) string {
	done := make(chan string, 1)
	go func() {
		runtime.LockOSThread()
		defer func() {
			if r := recover(); r != nil {
				log.Printf("approval: dialog crashed: %v", r)
				select {
				case done <- models.RemoteConsentDenied:
				default:
				}
			}
		}()

		st := &approvalDialogState{
			deadline: time.Now().Add(req.Timeout),
			result:   models.RemoteConsentDenied,
		}
		activeApproval = st
		defer func() {
			activeApproval = nil
		}()

		hInst, _, _ := procGetModuleH.Call(0)
		st.bgBrush, _, _ = procCreateSolidBrush.Call(clrWinBg)
		defer procDeleteObject.Call(st.bgBrush)

		var hIcon, hIconSm uintptr
		if req.LogoImg != nil {
			st.customI = createIconFromNRGBA(req.LogoImg, 32)
			st.customISm = createIconFromNRGBA(req.LogoImg, 16)
			st.logoBmp = createBlendedDIB(req.LogoImg, 36, 36, clrWinBg)
			hIcon, hIconSm = st.customI, st.customISm
		} else {
			hIcon = appIcon(hInst, smCxIcon)
			hIconSm = appIcon(hInst, smCxSmIcon)
			st.fallbackI = hIcon
		}
		defer func() {
			if st.customI != 0 {
				procDestroyIcon.Call(st.customI)
			}
			if st.customISm != 0 {
				procDestroyIcon.Call(st.customISm)
			}
			if st.logoBmp != 0 {
				procDeleteObject.Call(st.logoBmp)
			}
		}()

		className := u16("RMMApprovalDialog")
		wc := wndClassExW{
			lpfnWndProc:   approvalWndProcP,
			hInstance:     hInst,
			hIcon:         hIcon,
			hIconSm:       hIconSm,
			hbrBackground: st.bgBrush,
			lpszClassName: className,
		}
		wc.cbSize = uint32(unsafe.Sizeof(wc))
		if atom, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 && err != syscall.Errno(1410) {
			log.Printf("approval: RegisterClassEx failed: %v", err)
			done <- models.RemoteConsentDenied
			return
		}

		mx, my, mw := primaryMonitorOrigin()
		sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
		if sh == 0 {
			sh = 720
		}
		x := int(mx) + (int(mw)-approvalWinW)/2
		y := int(my) + (int(sh)-approvalWinH)/2

		hwnd, _, _ := procCreateWindow.Call(
			wsExTopmost, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(u16(req.Title))),
			wsCaption|wsSysMenu|wsVisible, uintptr(x), uintptr(y), approvalWinW, approvalWinH, 0, 0, hInst, 0)
		if hwnd == 0 {
			log.Printf("approval: CreateWindowEx failed")
			done <- models.RemoteConsentDenied
			return
		}
		st.hwnd = hwnd

		pref := int32(dwmcpRound)
		procDwmSetWindowAttribute.Call(hwnd, dwmaCornerPref, uintptr(unsafe.Pointer(&pref)), 4)
		dark := int32(1)
		procDwmSetWindowAttribute.Call(hwnd, dwmaDarkMode, uintptr(unsafe.Pointer(&dark)), 4)

		st.font, _, _ = procCreateFont.Call(
			^uintptr(0)-13, 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
			uintptr(unsafe.Pointer(u16("Segoe UI"))))
		st.boldFont, _, _ = procCreateFont.Call(
			^uintptr(0)-13, 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0,
			uintptr(unsafe.Pointer(u16("Segoe UI"))))
		defer func() {
			if st.font != 0 {
				procDeleteObject.Call(st.font)
			}
			if st.boldFont != 0 {
				procDeleteObject.Call(st.boldFont)
			}
		}()

		msgLbl, _, _ := procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))), uintptr(unsafe.Pointer(u16(req.Message))),
			wsChild|wsVisible, 68, 22, 336, 48, hwnd, 0, hInst, 0)
		st.countdown, _, _ = procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16("STATIC"))),
			uintptr(unsafe.Pointer(u16("Auto-denies in "+formatCountdown(req.Timeout)))),
			wsChild|wsVisible, 68, 76, 336, 22, hwnd, idApprovalCountdown, hInst, 0)
		allowBtn, _, _ := procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))), uintptr(unsafe.Pointer(u16("Allow"))),
			wsChild|wsVisible, 214, 114, 90, 30, hwnd, idApprovalAllow, hInst, 0)
		st.denyBtn, _, _ = procCreateWindow.Call(0, uintptr(unsafe.Pointer(u16("BUTTON"))), uintptr(unsafe.Pointer(u16("Deny"))),
			wsChild|wsVisible, 314, 114, 90, 30, hwnd, idApprovalDeny, hInst, 0)

		procSendMessage.Call(msgLbl, wmSetFont, st.boldFont, 1)
		for _, h := range []uintptr{st.countdown, allowBtn, st.denyBtn} {
			procSendMessage.Call(h, wmSetFont, st.font, 1)
		}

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
		done <- st.result
	}()

	return <-done
}

func approvalWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	st := activeApproval
	switch msg {
	case wmCtlStatic:
		if st != nil {
			procSetBkColor.Call(wparam, clrWinBg)
			procSetTextColor.Call(wparam, clrText)
			return st.bgBrush
		}
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 && st != nil {
			if st.logoBmp != 0 {
				blitBitmap(hdc, st.logoBmp, 18, 22, 36, 36)
			} else if st.fallbackI != 0 {
				procDrawIconEx.Call(hdc, 18, 22, st.fallbackI, 36, 36, 0, 0, diNormal)
			}
		}
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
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
