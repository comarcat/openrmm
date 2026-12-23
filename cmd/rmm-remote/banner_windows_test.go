//go:build windows

package main

import (
	"testing"
	"time"
)

// The pill lets clicks through unless the session was approved; then only a
// press and release on its button ends the session.
func TestBannerWindowsEndButton(t *testing.T) {
	exStyle := func(b *sessionBanner) uintptr {
		t.Helper()
		if b.hwnd == 0 {
			t.Fatal("the pill was not created")
		}
		const gwlExStyle = ^uintptr(19) // -20
		style, _, _ := user32.NewProc("GetWindowLongW").Call(b.hwnd, gwlExStyle)
		return style
	}
	plain := openSessionBanner(nil)
	if exStyle(plain)&wsExTransparent == 0 {
		t.Error("the pill without a button takes clicks")
	}
	plain.close()
	waitChat(t, "the first pill to close", func() bool { v, _, _ := procIsWindowVisible.Call(plain.hwnd); return v == 0 })

	ended := make(chan struct{}, 8)
	b := openSessionBanner(func() { ended <- struct{}{} })
	defer b.close()
	if exStyle(b)&wsExTransparent != 0 {
		t.Error("the pill with a button lets clicks through")
	}
	if b.button.Left <= 0 || b.button.Top <= 0 || int(b.button.Right) >= b.w || int(b.button.Bottom) >= b.h {
		t.Fatalf("the button leaves the pill: %+v in %dx%d", b.button, b.w, b.h)
	}
	send := func(msg uintptr, x, y int32) {
		procSendMessage.Call(b.hwnd, msg, 0, uintptr(uint16(x))|uintptr(uint16(y))<<16)
	}
	x, y := (b.button.Left+b.button.Right)/2, (b.button.Top+b.button.Bottom)/2
	send(wmLButtonDown, 5, y) // on the text
	send(wmLButtonUp, 5, y)
	send(wmLButtonDown, x, y) // pressed, then released elsewhere
	send(wmLButtonUp, 5, y)
	send(wmLButtonUp, x, y) // released without a press
	if len(ended) != 0 {
		t.Fatal("something other than a click on the button ended the session")
	}
	send(wmLButtonDown, x, y)
	send(wmLButtonUp, x, y)
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("a click on the button did not end the session")
	}
}
