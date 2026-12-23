//go:build linux

package main

import (
	"bufio"
	"io"
	"net"
	"sync"
	"time"
)

const (
	linuxBannerW      = 176
	linuxBannerH      = 24
	linuxBannerMargin = 6
	// With the "End session" button.
	linuxBannerEndW = 262
	linuxBannerEndH = 30

	opPolyRectangle     = 67
	opPolyFillRectangle = 70
)

var linuxBannerEndBtn = rectBox{x: 172, y: 5, w: 84, h: 20}

// bannerLinux shows the subtle top-center dark pill "Remote session active" on
// the active X11 display using core X11 + XShape input passthrough (CGO-free).
// It remains visible to both the local user and screen capture.
//
// In a session the user approved, end is set: the pill then has an "End
// session" button and takes clicks.
type bannerLinux struct {
	end      func()
	w, h     int
	conn     net.Conn
	r        *bufio.Reader
	root     uint32
	rootW    int
	win      uint32
	gc, font uint32
	xidBase  uint32
	xidMask  uint32
	xidNext  uint32
	mu       sync.Mutex
	closed   bool
}

func newBannerLinux(display, authPath string, end func()) *bannerLinux {
	return newBannerLinuxServer(xServer{display: display, auth: authPath}, allowedXServerUIDs(), end)
}

func newBannerLinuxServer(s xServer, allowedUIDs []uint32, end func()) *bannerLinux {
	conn, dnum, err := dialXServer(s, allowedUIDs...)
	if err != nil {
		return nil
	}
	name, data := authFromFileVerified(s.auth, dnum, s.uid, s.uid != 0)
	b := &bannerLinux{conn: conn, end: end, w: linuxBannerW, h: linuxBannerH}
	if end != nil {
		b.w, b.h = linuxBannerEndW, linuxBannerEndH
	}
	_ = conn.SetDeadline(time.Now().Add(x11SetupTimeout))
	if !b.handshake(name, data) {
		conn.Close()
		return nil
	}
	userTime := b.internAtom("_NET_WM_USER_TIME")
	winType := b.internAtom("_NET_WM_WINDOW_TYPE")
	dock := b.internAtom("_NET_WM_WINDOW_TYPE_DOCK")
	wmState := b.internAtom("_NET_WM_STATE")
	above := b.internAtom("_NET_WM_STATE_ABOVE")
	shapeOp := b.queryExtension("SHAPE")
	_ = conn.SetDeadline(time.Time{})

	b.font = b.newXID()
	b.openFont(b.font, "fixed")
	b.win = b.newXID()
	b.createWindow()
	b.gc = b.newXID()
	b.createGC()

	if userTime != 0 {
		b.changeProp32(userTime, xaCardinal, 0)
	}
	if winType != 0 && dock != 0 {
		b.changeProp32(winType, xaAtom, dock)
	}
	if wmState != 0 && above != 0 {
		b.changeProp32(wmState, xaAtom, above)
	}
	if shapeOp != 0 && end == nil {
		// Empty ShapeInput region makes the pill 100% click-through.
		req := make([]byte, 16)
		req[0] = shapeOp
		req[1] = 1 // X_ShapeRectangles
		le.PutUint16(req[2:], 4)
		req[4] = 0 // ShapeSet
		req[5] = 2 // ShapeInput
		req[6] = 0 // Unsorted
		le.PutUint32(req[8:], b.win)
		b.write(req)
	}
	b.mapWindow()
	b.redraw()
	go b.eventLoop()
	return b
}

func (b *bannerLinux) newXID() uint32 {
	id := b.xidBase | (b.xidNext & b.xidMask)
	b.xidNext++
	return id
}

func (b *bannerLinux) handshake(name, data []byte) bool {
	req := make([]byte, 0, 64)
	req = append(req, 'l', 0)
	req = le.AppendUint16(req, 11)
	req = le.AppendUint16(req, 0)
	req = le.AppendUint16(req, uint16(len(name)))
	req = le.AppendUint16(req, uint16(len(data)))
	req = le.AppendUint16(req, 0)
	req = append(req, name...)
	req = append(req, make([]byte, pad4(len(name)))...)
	req = append(req, data...)
	req = append(req, make([]byte, pad4(len(data)))...)
	if _, err := b.conn.Write(req); err != nil {
		return false
	}
	b.r = bufio.NewReaderSize(b.conn, 4096)
	hdr := make([]byte, 8)
	if _, err := io.ReadFull(b.r, hdr); err != nil || hdr[0] != 1 {
		return false
	}
	buf := make([]byte, int(le.Uint16(hdr[6:8]))*4)
	if _, err := io.ReadFull(b.r, buf); err != nil || len(buf) < 40 {
		return false
	}
	p := 0
	u32 := func() uint32 { v := le.Uint32(buf[p:]); p += 4; return v }
	u16 := func() uint16 { v := le.Uint16(buf[p:]); p += 2; return v }
	u8 := func() byte { v := buf[p]; p++; return v }
	_ = u32()
	b.xidBase = u32()
	b.xidMask = u32()
	_ = u32()
	vlen := int(u16())
	_ = u16()
	_ = u8()
	nfmt := int(u8())
	p += 6
	p += 4
	p += vlen + pad4(vlen)
	p += 8 * nfmt
	if p+40 > len(buf) {
		return false
	}
	b.root = le.Uint32(buf[p:])
	b.rootW = int(le.Uint16(buf[p+20:]))
	if b.rootW <= 0 {
		b.rootW = 1280
	}
	return true
}

func (b *bannerLinux) internAtom(name string) uint32 {
	nb := []byte(name)
	body := 8 + len(nb) + pad4(len(nb))
	req := make([]byte, body)
	req[0] = opInternAtom
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint16(req[4:], uint16(len(nb)))
	copy(req[8:], nb)
	if _, err := b.conn.Write(req); err != nil {
		return 0
	}
	h := make([]byte, 32)
	if _, err := io.ReadFull(b.r, h); err != nil || h[0] != 1 {
		return 0
	}
	return le.Uint32(h[8:])
}

func (b *bannerLinux) queryExtension(name string) byte {
	nb := []byte(name)
	body := 8 + len(nb) + pad4(len(nb))
	req := make([]byte, body)
	req[0] = opQueryExtension
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint16(req[4:], uint16(len(nb)))
	copy(req[8:], nb)
	if _, err := b.conn.Write(req); err != nil {
		return 0
	}
	h := make([]byte, 32)
	if _, err := io.ReadFull(b.r, h); err != nil || h[0] != 1 || h[8] == 0 {
		return 0
	}
	return h[9]
}

func (b *bannerLinux) createWindow() {
	x := (b.rootW - b.w) / 2
	if x < 0 {
		x = 0
	}
	req := make([]byte, 48)
	req[0] = opCreateWindow
	req[1] = 0 // CopyFromParent
	le.PutUint16(req[2:], 12)
	le.PutUint32(req[4:], b.win)
	le.PutUint32(req[8:], b.root)
	le.PutUint16(req[12:], uint16(int16(x)))
	le.PutUint16(req[14:], uint16(int16(linuxBannerMargin)))
	le.PutUint16(req[16:], uint16(b.w))
	le.PutUint16(req[18:], uint16(b.h))
	le.PutUint16(req[20:], 1) // 1px subtle border
	le.PutUint16(req[22:], 1) // InputOutput
	le.PutUint32(req[24:], 0)
	// BackPixel (0x0002) | BorderPixel (0x0008) | OverrideRedirect (0x0200) | EventMask (0x0800)
	le.PutUint32(req[28:], 0x0002|0x0008|0x0200|0x0800)
	le.PutUint32(req[32:], 0x18181A) // BackPixel
	le.PutUint32(req[36:], 0x3A3A3F) // BorderPixel
	le.PutUint32(req[40:], 1)        // OverrideRedirect = true
	events := uint32(0x8000)         // Exposure
	if b.end != nil {
		events |= 0x0004 // ButtonPress
	}
	le.PutUint32(req[44:], events)
	b.write(req)
}

func (b *bannerLinux) openFont(fid uint32, fname string) {
	nb := []byte(fname)
	body := 12 + len(nb) + pad4(len(nb))
	req := make([]byte, body)
	req[0] = opOpenFont
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], fid)
	le.PutUint16(req[8:], uint16(len(nb)))
	copy(req[12:], nb)
	b.write(req)
}

func (b *bannerLinux) createGC() {
	req := make([]byte, 28)
	req[0] = opCreateGC
	le.PutUint16(req[2:], 7)
	le.PutUint32(req[4:], b.gc)
	le.PutUint32(req[8:], b.win)
	le.PutUint32(req[12:], 0x0004|0x0008|0x4000)
	le.PutUint32(req[16:], 0xEAEAEA) // Foreground
	le.PutUint32(req[20:], 0x18181A) // Background
	le.PutUint32(req[24:], b.font)
	b.write(req)
}

func (b *bannerLinux) changeProp32(prop, typ, val uint32) {
	req := make([]byte, 28)
	req[0] = opChangeProperty
	le.PutUint16(req[2:], 7)
	le.PutUint32(req[4:], b.win)
	le.PutUint32(req[8:], prop)
	le.PutUint32(req[12:], typ)
	req[16] = 32
	le.PutUint32(req[20:], 1)
	le.PutUint32(req[24:], val)
	b.write(req)
}

func (b *bannerLinux) mapWindow() {
	req := make([]byte, 8)
	req[0] = opMapWindow
	le.PutUint16(req[2:], 2)
	le.PutUint32(req[4:], b.win)
	b.write(req)
}

func (b *bannerLinux) redraw() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	// Clear background
	clr := make([]byte, 16)
	clr[0] = opClearArea
	le.PutUint16(clr[2:], 4)
	le.PutUint32(clr[4:], b.win)
	b.write(clr)

	if b.end == nil {
		b.text(sessionBannerText, rectBox{w: b.w, h: b.h})
		return
	}
	btn := linuxBannerEndBtn
	b.text(sessionBannerText, rectBox{w: btn.x, h: b.h})
	box := make([]byte, 20)
	box[0] = opPolyRectangle
	le.PutUint16(box[2:], 5)
	le.PutUint32(box[4:], b.win)
	le.PutUint32(box[8:], b.gc)
	le.PutUint16(box[12:], uint16(btn.x))
	le.PutUint16(box[14:], uint16(btn.y))
	le.PutUint16(box[16:], uint16(btn.w-1))
	le.PutUint16(box[18:], uint16(btn.h-1))
	b.write(box)
	b.text(sessionEndText, btn)
}

// text centers one line in r; the "fixed" font is ~6px per character. b.mu is
// held.
func (b *bannerLinux) text(s string, r rectBox) {
	bs := latin1(s)
	tx := r.x + max(6, (r.w-len(bs)*6)/2)
	body := 16 + len(bs) + pad4(len(bs))
	req := make([]byte, body)
	req[0] = opImageText8
	req[1] = byte(len(bs))
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], b.win)
	le.PutUint32(req[8:], b.gc)
	le.PutUint16(req[12:], uint16(int16(tx)))
	le.PutUint16(req[14:], uint16(int16(r.y+r.h/2+4)))
	copy(req[16:], bs)
	b.write(req)
}

func (b *bannerLinux) write(p []byte) {
	if b.conn != nil {
		_, _ = b.conn.Write(p)
	}
}

func (b *bannerLinux) eventLoop() {
	ev := make([]byte, 32)
	for {
		if _, err := io.ReadFull(b.r, ev); err != nil {
			b.mu.Lock()
			b.closed = true
			b.mu.Unlock()
			return
		}
		switch ev[0] & 0x7f {
		case evtExpose:
			if le.Uint16(ev[16:]) == 0 {
				b.redraw()
			}
		case evtButtonPress:
			// Left button only, and nothing another program made up (XSendEvent).
			x, y := int(int16(le.Uint16(ev[24:]))), int(int16(le.Uint16(ev[26:])))
			if b.end != nil && ev[0]&0x80 == 0 && ev[1] == 1 && linuxBannerEndBtn.contains(x, y) {
				b.end()
			}
		}
	}
}

func (b *bannerLinux) close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.closed = true
	conn := b.conn
	b.conn = nil
	b.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}
