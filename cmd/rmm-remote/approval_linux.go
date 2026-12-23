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

// The approval window looks like the chat (chat_linux.go): the same header,
// the request, and a footer band with the buttons.
const (
	linuxApprovalW       = 420
	linuxApprovalH       = 252
	linuxApprovalFooterH = 56

	evtClientMessage = 33
)

type rectBox struct{ x, y, w, h int }

func (r rectBox) contains(px, py int) bool {
	return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

var (
	linuxDenyBtn  = rectBox{x: linuxApprovalW - chatPad - 88, y: linuxApprovalH - linuxApprovalFooterH + 12, w: 88, h: 32}
	linuxAllowBtn = rectBox{x: linuxDenyBtn.x - 8 - 88, y: linuxDenyBtn.y, w: 88, h: 32}
)

type approvalLinux struct {
	conn      net.Conn
	r         *bufio.Reader
	root      uint32
	rootW     int
	rootH     int
	rootDepth byte
	maxReqLen int
	win       uint32
	gc, font  uint32
	xidBase   uint32
	xidMask   uint32
	xidNext   uint32
	minKey    int
	perCode   int
	keysyms   []uint32

	wmDelete uint32
	header   linuxBrand // the header (header_linux.go)
	msgLines []string
	msgFont  chatFontX
	deadline time.Time

	windowFonts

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
	setApproverAccount(accountName(s.Name))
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
	pick, sess, ok := findActiveXServerForApproval()
	if !ok {
		log.Printf("approval: no active unlocked graphical user session found; failing closed")
		return models.RemoteConsentDenied
	}
	conn, dnum, err := dialXServer(pick, 0, sess.UID)
	if err != nil {
		log.Printf("approval: verified X11 dial %s failed (%v); failing closed", pick.display, err)
		return models.RemoteConsentDenied
	}
	defer conn.Close()

	name, data := authFromFileVerified(pick.auth, dnum, pick.uid, pick.uid != 0)
	return runApprovalDialogLinuxWithCheck(conn, name, data, sess, req, func() (linuxGraphicalSession, bool) {
		return activeGraphicalLogindSession(runLoginctl)
	})
}

// runApprovalDialogLinux shows the dialog on an X connection already verified
// to belong to sess, and returns the decision.
func runApprovalDialogLinux(conn net.Conn, name, data []byte, sess linuxGraphicalSession, req approvalRequest) string {
	return runApprovalDialogLinuxWithCheck(conn, name, data, sess, req, func() (linuxGraphicalSession, bool) {
		return activeGraphicalLogindSession(runLoginctl)
	})
}

func runApprovalDialogLinuxWithCheck(conn net.Conn, name, data []byte, sess linuxGraphicalSession, req approvalRequest, currentSession func() (linuxGraphicalSession, bool)) string {
	sameSession := func() bool {
		if currentSession == nil {
			return true
		}
		cur, ok := currentSession()
		return ok && cur.ID == sess.ID && cur.UID == sess.UID
	}
	d := &approvalLinux{
		conn:     conn,
		deadline: time.Now().Add(req.Timeout),
	}
	_ = conn.SetDeadline(time.Now().Add(x11SetupTimeout))
	if !d.handshake(name, data) {
		return models.RemoteConsentDenied
	}
	d.loadKeymap()

	d.header = newLinuxBrand(req.LogoImg, req.CompanyName)

	wmIcon := d.internAtom("_NET_WM_ICON")
	wmState := d.internAtom("_NET_WM_STATE")
	above := d.internAtom("_NET_WM_STATE_ABOVE")
	wmProtocols := d.internAtom("WM_PROTOCOLS")
	d.wmDelete = d.internAtom("WM_DELETE_WINDOW")
	_ = conn.SetDeadline(time.Time{})

	d.font = d.newXID()
	d.openFont(d.font, "fixed")
	d.windowFonts = newWindowFonts(d.rootDepth)
	d.msgFont, d.msgLines = d.windowFonts.approvalText(req.Message)
	d.win = d.newXID()
	d.createWindow()
	d.gc = d.newXID()
	d.createGC()
	// No title in the window manager's title bar: the header names the window.
	d.setTitle("")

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
						dec := models.RemoteConsentDenied
						if sameSession() {
							setApprovedLinuxSession(sess)
							dec = models.RemoteConsentApproved
						}
						select {
						case decisionCh <- dec:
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
			if !sameSession() {
				d.markClosed()
				return models.RemoteConsentDenied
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
	words := uint64(le.Uint32(h[4:8]))
	if words*4 > maxX11ControlReplyBytes {
		return
	}
	n := int(words * 4)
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
	le.PutUint32(req[32:], chatBgRGB)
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
	le.PutUint32(req[16:], chatTextRGB)
	le.PutUint32(req[20:], chatBgRGB)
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

// An approval prompt must not turn an unfamiliar name into question marks
// or missing-glyph boxes. Keep the embedded font whenever it covers the full
// message. Only try fixed system paths, never fonts from a user's home.
func (fonts windowFonts) approvalText(message string) (chatFontX, []string) {
	if lines := fonts.approvalLines(fonts.bold, message); lines != nil {
		return fonts.bold, lines
	}
	if fonts.bold.face != nil {
		for _, path := range []string{
			"/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
			"/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc",
			"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
		} {
			f := systemApprovalFont(path)
			if f.face == nil {
				continue
			}
			if lines := fonts.approvalLines(f, message); lines != nil {
				return f, lines
			}
			f.face.Close()
		}
	}
	warning := approvalMessage("") + "\nName unavailable. Verify the technician's identity before allowing access."
	return fonts.bold, fonts.bold.wrap(warning, linuxApprovalW-2*chatPad)
}

// Reject a partial rendering, including text that would obscure the countdown.
func (fonts windowFonts) approvalLines(f chatFontX, message string) []string {
	for _, r := range message {
		if f.face == nil {
			if r > 255 {
				return nil
			}
		} else if _, ok := f.face.GlyphAdvance(r); !ok {
			return nil
		}
	}
	lines := f.wrap(message, linuxApprovalW-2*chatPad)
	bottom := chatHeaderH + 16 + f.ascent + len(lines)*(f.ascent+f.descent+3) + 4 + fonts.body.descent
	if bottom > linuxApprovalH-linuxApprovalFooterH {
		return nil
	}
	return lines
}

func (d *approvalLinux) redraw() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	footerTop := linuxApprovalH - linuxApprovalFooterH
	mid := func(f chatFontX, top, h int) int { return top + h/2 + (f.ascent-f.descent)/2 }

	// Header, as the chat's, saying what the window is.
	d.fillRect(rectBox{0, 0, linuxApprovalW, footerTop}, chatBgRGB)
	d.header.draw(d, d.windowFonts, linuxApprovalW, approvalHeaderTag)

	// The request and the countdown.
	lineH := d.msgFont.ascent + d.msgFont.descent + 3
	y := chatHeaderH + 16 + d.msgFont.ascent
	for _, line := range d.msgLines {
		d.textIn(d.msgFont, chatPad, y, line, chatTextRGB, chatBgRGB)
		y += lineH
	}
	d.textIn(d.body, chatPad, y+4, "Auto-denies in "+formatCountdown(time.Until(d.deadline)), chatNoticeRGB, chatBgRGB)

	// Footer band with Allow (accent) and Deny (outlined).
	d.fillRect(rectBox{0, footerTop, linuxApprovalW, linuxApprovalFooterH}, chatComposerRGB)
	d.fillRect(rectBox{0, footerTop, linuxApprovalW, 1}, chatDividerRGB)
	d.fillRect(linuxAllowBtn, chatAccentRGB)
	d.textIn(d.bold, linuxAllowBtn.x+(linuxAllowBtn.w-d.bold.width("Allow"))/2, mid(d.bold, linuxAllowBtn.y, linuxAllowBtn.h), "Allow", 0xFFFFFF, chatAccentRGB)
	d.fillRect(linuxDenyBtn, chatBgRGB)
	d.strokeRect(linuxDenyBtn, chatBorderRGB)
	d.textIn(d.bold, linuxDenyBtn.x+(linuxDenyBtn.w-d.bold.width("Deny"))/2, mid(d.bold, linuxDenyBtn.y, linuxDenyBtn.h), "Deny", chatTextRGB, chatBgRGB)
}

func (d *approvalLinux) putImage(x, y int, img *image.NRGBA) {
	if req := putImageNRGBA(d.win, d.gc, d.rootDepth, x, y, img, chatBgRGB); len(req) > 0 {
		d.write(req)
	}
}

func (d *approvalLinux) textIn(f chatFontX, x, y int, s string, fg, bg uint32) {
	if f.face == nil {
		d.setColors(fg, bg)
	}
	f.drawText(d.win, d.gc, d.rootDepth, d.maxReqLen, x, y, s, fg, bg, d.write)
}

func (d *approvalLinux) write(b []byte) {
	if d.conn != nil {
		_, _ = d.conn.Write(b)
	}
}
