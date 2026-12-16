//go:build linux

package main

import (
	"bufio"
	"image"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"github.com/p1ngu/rmm/internal/models"
)

const (
	linuxApprovalW = 420
	linuxApprovalH = 172

	evtClientMessage = 33
)

type rectBox struct{ x, y, w, h int }

func (r rectBox) contains(px, py int) bool {
	return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

var (
	linuxAllowBtn = rectBox{x: 214, y: 122, w: 90, h: 30}
	linuxDenyBtn  = rectBox{x: 314, y: 122, w: 90, h: 30}
)

type approvalLinux struct {
	conn      net.Conn
	r         *bufio.Reader
	root      uint32
	rootW      int
	rootH      int
	rootDepth  byte
	maxReqLen  int
	win        uint32
	gc, font  uint32
	xidBase   uint32
	xidMask   uint32
	xidNext   uint32
	minKey    int
	perCode   int
	keysyms   []uint32

	wmDelete  uint32
	logoScaled *image.NRGBA
	msgLines  []string
	deadline  time.Time

	mu     sync.Mutex
	closed bool
}

// approvedLinuxSess binds an approval-gated Linux desktop session to the exact
// active logind session and UID that clicked Allow so media_linux.go terminates
// the session if the user logs out or switches to another user.
var approvedLinuxSess struct {
	mu   sync.Mutex
	ok   bool
	sess linuxGraphicalSession
}

func setApprovedLinuxSession(s linuxGraphicalSession) {
	approvedLinuxSess.mu.Lock()
	approvedLinuxSess.sess = s
	approvedLinuxSess.ok = true
	approvedLinuxSess.mu.Unlock()
}

func getApprovedLinuxSession() (linuxGraphicalSession, bool) {
	approvedLinuxSess.mu.Lock()
	defer approvedLinuxSess.mu.Unlock()
	return approvedLinuxSess.sess, approvedLinuxSess.ok
}

// promptEndUserApproval shows a native X11 Allow/Deny dialog on the active
// unlocked graphical user session. If no verified user display is reachable
// (headless, greeter, locked screen, or untrusted X server peer), it fails closed.
func promptEndUserApproval(req approvalRequest) string {
	disp, auth, sess, ok := findActiveXForApproval()
	if !ok {
		log.Printf("approval: no active unlocked graphical user session found; failing closed")
		return models.RemoteConsentDenied
	}
	conn, dnum, err := dialDisplayVerified(disp, 0, sess.UID)
	if err != nil {
		log.Printf("approval: verified X11 dial %s failed (%v); failing closed", disp, err)
		return models.RemoteConsentDenied
	}
	defer conn.Close()

	name, data := authFromFile(auth, dnum)
	d := &approvalLinux{
		conn:     conn,
		msgLines: wrapLines(req.Message, 54),
		deadline: time.Now().Add(req.Timeout),
	}
	if !d.handshake(name, data) {
		return models.RemoteConsentDenied
	}
	d.loadKeymap()

	logoSrc := req.LogoImg
	if logoSrc == nil {
		logoSrc = embeddedLogoImage()
	}
	if logoSrc != nil {
		d.logoScaled = scaleNRGBA(logoSrc, 32, 32)
	}

	wmIcon := d.internAtom("_NET_WM_ICON")
	wmState := d.internAtom("_NET_WM_STATE")
	above := d.internAtom("_NET_WM_STATE_ABOVE")
	wmProtocols := d.internAtom("WM_PROTOCOLS")
	d.wmDelete = d.internAtom("WM_DELETE_WINDOW")

	d.font = d.newXID()
	d.openFont(d.font, "fixed")
	d.win = d.newXID()
	d.createWindow()
	d.gc = d.newXID()
	d.createGC()
	d.setTitle(req.Title)

	var icon []uint32
	if req.LogoImg != nil {
		icon = netWMIconScaled(req.LogoImg)
	} else {
		icon = embeddedIcon()
	}
	if wmIcon != 0 && len(icon) > 0 {
		if reqBytes := changePropCardinalsBounded(d.win, wmIcon, icon, d.maxReqLen); len(reqBytes) > 0 {
			d.write(reqBytes)
		}
	}
	if wmState != 0 && above != 0 {
		d.changeProp32(wmState, xaAtom, above)
	}
	if wmProtocols != 0 && d.wmDelete != 0 {
		d.changeProp32(wmProtocols, xaAtom, d.wmDelete)
	}

	d.mapWindow()
	d.redraw()

	decisionCh := make(chan string, 1)
	go func() {
		ev := make([]byte, 32)
		for {
			if _, err := io.ReadFull(d.r, ev); err != nil {
				select {
				case decisionCh <- models.RemoteConsentDenied:
				default:
				}
				return
			}
			synthetic := ev[0]&0x80 != 0
			switch ev[0] & 0x7f {
			case evtExpose:
				if le.Uint16(ev[16:]) == 0 {
					d.redraw()
				}
			case evtButtonPress:
				// Ignore synthetic XSendEvent button presses on the consent dialog.
				if !synthetic && ev[1] == 1 {
					px := int(int16(le.Uint16(ev[24:])))
					py := int(int16(le.Uint16(ev[26:])))
					if linuxAllowBtn.contains(px, py) {
						setApprovedLinuxSession(sess)
						select {
						case decisionCh <- models.RemoteConsentApproved:
						default:
						}
						return
					}
					if linuxDenyBtn.contains(px, py) {
						select {
						case decisionCh <- models.RemoteConsentDenied:
						default:
						}
						return
					}
				}
			case evtKeyPress:
				ks := d.keysym(int(ev[1]))
				if ks == 0xff1b { // Escape -> Deny (never auto-allow on Return)
					select {
					case decisionCh <- models.RemoteConsentDenied:
					default:
					}
					return
				}
			case evtClientMessage:
				if d.wmDelete != 0 && le.Uint32(ev[12:16]) == d.wmDelete {
					select {
					case decisionCh <- models.RemoteConsentDenied:
					default:
					}
					return
				}
			}
		}
	}()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case dec := <-decisionCh:
			d.markClosed()
			return dec
		case <-req.Cancel:
			d.markClosed()
			return "canceled"
		case <-ticker.C:
			if time.Until(d.deadline) <= 0 {
				d.markClosed()
				return models.RemoteConsentTimeout
			}
			d.redraw()
		}
	}
}

func (d *approvalLinux) markClosed() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
}

func (d *approvalLinux) newXID() uint32 {
	id := d.xidBase | (d.xidNext & d.xidMask)
	d.xidNext++
	return id
}

func (d *approvalLinux) handshake(name, data []byte) bool {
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
	if _, err := d.conn.Write(req); err != nil {
		return false
	}
	d.r = bufio.NewReaderSize(d.conn, 1<<14)
	hdr := make([]byte, 8)
	if _, err := io.ReadFull(d.r, hdr); err != nil || hdr[0] != 1 {
		return false
	}
	buf := make([]byte, int(le.Uint16(hdr[6:8]))*4)
	if _, err := io.ReadFull(d.r, buf); err != nil || len(buf) < 40 {
		return false
	}
	p := 0
	u32 := func() uint32 { v := le.Uint32(buf[p:]); p += 4; return v }
	u16 := func() uint16 { v := le.Uint16(buf[p:]); p += 2; return v }
	u8 := func() byte { v := buf[p]; p++; return v }
	_ = u32()
	d.xidBase = u32()
	d.xidMask = u32()
	_ = u32()
	vlen := int(u16())
	d.maxReqLen = int(u16())
	_ = u8()
	nfmt := int(u8())
	p += 4
	d.minKey = int(u8())
	_ = u8()
	p += 4
	p += vlen + pad4(vlen)
	p += 8 * nfmt
	if p+40 > len(buf) {
		return false
	}
	d.root = le.Uint32(buf[p:])
	d.rootW = int(le.Uint16(buf[p+20:]))
	d.rootH = int(le.Uint16(buf[p+22:]))
	d.rootDepth = buf[p+38]
	if d.rootW <= 0 {
		d.rootW = 1280
	}
	if d.rootH <= 0 {
		d.rootH = 720
	}
	return true
}

func (d *approvalLinux) loadKeymap() {
	if d.minKey == 0 {
		return
	}
	count := 256 - d.minKey
	if count > 248 {
		count = 248
	}
	req := make([]byte, 8)
	req[0] = opGetKeyboardMapping
	le.PutUint16(req[2:], 2)
	req[4] = byte(d.minKey)
	req[5] = byte(count)
	if _, err := d.conn.Write(req); err != nil {
		return
	}
	h := make([]byte, 32)
	if _, err := io.ReadFull(d.r, h); err != nil || h[0] != 1 {
		return
	}
	d.perCode = int(h[1])
	n := int(le.Uint32(h[4:8])) * 4
	buf := make([]byte, n)
	if _, err := io.ReadFull(d.r, buf); err != nil {
		return
	}
	d.keysyms = make([]uint32, n/4)
	for i := range d.keysyms {
		d.keysyms[i] = le.Uint32(buf[i*4:])
	}
}

func (d *approvalLinux) keysym(keycode int) uint32 {
	if d.perCode == 0 || keycode < d.minKey {
		return 0
	}
	idx := (keycode - d.minKey) * d.perCode
	if idx >= len(d.keysyms) {
		return 0
	}
	return d.keysyms[idx]
}

func (d *approvalLinux) internAtom(name string) uint32 {
	nb := []byte(name)
	body := 8 + len(nb) + pad4(len(nb))
	req := make([]byte, body)
	req[0] = opInternAtom
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint16(req[4:], uint16(len(nb)))
	copy(req[8:], nb)
	if _, err := d.conn.Write(req); err != nil {
		return 0
	}
	h := make([]byte, 32)
	if _, err := io.ReadFull(d.r, h); err != nil || h[0] != 1 {
		return 0
	}
	return le.Uint32(h[8:])
}

func (d *approvalLinux) createWindow() {
	x := (d.rootW - linuxApprovalW) / 2
	y := (d.rootH - linuxApprovalH) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	const eventMask = 0x8000 | 0x0001 | 0x0004 // Exposure | KeyPress | ButtonPress
	req := make([]byte, 40)
	req[0] = opCreateWindow
	le.PutUint16(req[2:], 10)
	le.PutUint32(req[4:], d.win)
	le.PutUint32(req[8:], d.root)
	le.PutUint16(req[12:], uint16(int16(x)))
	le.PutUint16(req[14:], uint16(int16(y)))
	le.PutUint16(req[16:], linuxApprovalW)
	le.PutUint16(req[18:], linuxApprovalH)
	le.PutUint16(req[22:], 1) // InputOutput
	le.PutUint32(req[28:], 0x0002|0x0800)
	le.PutUint32(req[32:], 0x18181A)
	le.PutUint32(req[36:], eventMask)
	d.write(req)
}

func (d *approvalLinux) openFont(fid uint32, fname string) {
	nb := []byte(fname)
	body := 12 + len(nb) + pad4(len(nb))
	req := make([]byte, body)
	req[0] = opOpenFont
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], fid)
	le.PutUint16(req[8:], uint16(len(nb)))
	copy(req[12:], nb)
	d.write(req)
}

func (d *approvalLinux) createGC() {
	req := make([]byte, 28)
	req[0] = opCreateGC
	le.PutUint16(req[2:], 7)
	le.PutUint32(req[4:], d.gc)
	le.PutUint32(req[8:], d.win)
	le.PutUint32(req[12:], 0x0004|0x0008|0x4000)
	le.PutUint32(req[16:], 0xEAEAEA)
	le.PutUint32(req[20:], 0x18181A)
	le.PutUint32(req[24:], d.font)
	d.write(req)
}

func (d *approvalLinux) setColors(fg, bg uint32) {
	req := make([]byte, 20)
	req[0] = 56 // ChangeGC
	le.PutUint16(req[2:], 5)
	le.PutUint32(req[4:], d.gc)
	le.PutUint32(req[8:], 0x0004|0x0008)
	le.PutUint32(req[12:], fg)
	le.PutUint32(req[16:], bg)
	d.write(req)
}

func (d *approvalLinux) setTitle(title string) {
	tb := latin1(title)
	body := 24 + len(tb) + pad4(len(tb))
	req := make([]byte, body)
	req[0] = opChangeProperty
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], d.win)
	le.PutUint32(req[8:], xaWMName)
	le.PutUint32(req[12:], xaString)
	req[16] = 8
	le.PutUint32(req[20:], uint32(len(tb)))
	copy(req[24:], tb)
	d.write(req)
}

func (d *approvalLinux) changeProp32(prop, typ, val uint32) {
	req := make([]byte, 28)
	req[0] = opChangeProperty
	le.PutUint16(req[2:], 7)
	le.PutUint32(req[4:], d.win)
	le.PutUint32(req[8:], prop)
	le.PutUint32(req[12:], typ)
	req[16] = 32
	le.PutUint32(req[20:], 1)
	le.PutUint32(req[24:], val)
	d.write(req)
}

func (d *approvalLinux) mapWindow() {
	req := make([]byte, 8)
	req[0] = opMapWindow
	le.PutUint16(req[2:], 2)
	le.PutUint32(req[4:], d.win)
	d.write(req)
}

func (d *approvalLinux) fillRect(r rectBox, color uint32) {
	d.setColors(color, color)
	req := make([]byte, 20)
	req[0] = opPolyFillRectangle
	le.PutUint16(req[2:], 5)
	le.PutUint32(req[4:], d.win)
	le.PutUint32(req[8:], d.gc)
	le.PutUint16(req[12:], uint16(int16(r.x)))
	le.PutUint16(req[14:], uint16(int16(r.y)))
	le.PutUint16(req[16:], uint16(r.w))
	le.PutUint16(req[18:], uint16(r.h))
	d.write(req)
}

func (d *approvalLinux) strokeRect(r rectBox, color uint32) {
	d.setColors(color, 0x18181A)
	req := make([]byte, 20)
	req[0] = opPolyRectangle
	le.PutUint16(req[2:], 5)
	le.PutUint32(req[4:], d.win)
	le.PutUint32(req[8:], d.gc)
	le.PutUint16(req[12:], uint16(int16(r.x)))
	le.PutUint16(req[14:], uint16(int16(r.y)))
	le.PutUint16(req[16:], uint16(r.w-1))
	le.PutUint16(req[18:], uint16(r.h-1))
	d.write(req)
}

func (d *approvalLinux) imageText(x, y int, s string) {
	bs := latin1(s)
	if len(bs) > 255 {
		bs = bs[:255]
	}
	body := 16 + len(bs) + pad4(len(bs))
	req := make([]byte, body)
	req[0] = opImageText8
	req[1] = byte(len(bs))
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], d.win)
	le.PutUint32(req[8:], d.gc)
	le.PutUint16(req[12:], uint16(int16(x)))
	le.PutUint16(req[14:], uint16(int16(y)))
	copy(req[16:], bs)
	d.write(req)
}

func (d *approvalLinux) redraw() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	clr := make([]byte, 16)
	clr[0] = opClearArea
	le.PutUint16(clr[2:], 4)
	le.PutUint32(clr[4:], d.win)
	d.write(clr)

	if d.logoScaled != nil {
		if req := putImageNRGBA(d.win, d.gc, d.rootDepth, 18, 22, d.logoScaled, 0x18181A); len(req) > 0 {
			d.write(req)
		}
	}

	d.setColors(0xEAEAEA, 0x18181A)
	y := 34
	for i, line := range d.msgLines {
		if i >= 3 {
			break
		}
		d.imageText(64, y, line)
		y += 18
	}

	d.setColors(0xA8A8B2, 0x18181A)
	d.imageText(64, 96, "Auto-denies in "+formatCountdown(time.Until(d.deadline)))

	// Allow button
	d.fillRect(linuxAllowBtn, 0x1F6F43)
	d.strokeRect(linuxAllowBtn, 0x2E9B5E)
	d.setColors(0xFFFFFF, 0x1F6F43)
	d.imageText(linuxAllowBtn.x+(linuxAllowBtn.w-5*6)/2, linuxAllowBtn.y+19, "Allow")

	// Deny button (default)
	d.fillRect(linuxDenyBtn, 0x2D2D32)
	d.strokeRect(linuxDenyBtn, 0x6A6A74)
	d.setColors(0xEAEAEA, 0x2D2D32)
	d.imageText(linuxDenyBtn.x+(linuxDenyBtn.w-4*6)/2, linuxDenyBtn.y+19, "Deny")
}

func (d *approvalLinux) write(b []byte) {
	if d.conn != nil {
		_, _ = d.conn.Write(b)
	}
}
