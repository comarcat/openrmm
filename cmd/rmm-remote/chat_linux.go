//go:build linux

package main

// Native in-session chat window for the Linux host — the X11 analogue of the
// Win32 chat window (chat_windows.go). It opens its OWN X11 connection (separate
// from the capture connection, which is busy with GetImage and gets swapped on
// seat changes), draws a simple message log + input line with core-X requests
// (no toolkit or CGO), and reads KeyPress/Expose events. Because it
// talks raw X11 it works on any X server the sidecar can reach — including the
// display-manager greeter — exactly like the capture path.
//
// Wire parity with Windows: the viewer sends {t:"chat",from:"tech",text}; we
// show it and let the host user type a reply, which we hand back via onSend as
// {t:"chat",from:"user",text}.

import (
	"bufio"
	"image"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// X core request opcodes used here.
const (
	opCreateWindow    = 1
	opMapWindow       = 8
	opConfigureWindow = 12
	opInternAtom      = 16
	opChangeProperty  = 18
	opOpenFont        = 45
	opCreateGC        = 55
	opClearArea       = 61
	opImageText8      = 76

	xaWMName         = 39 // predefined atom WM_NAME
	xaString         = 31 // predefined atom STRING
	xaAtom           = 4  // predefined atom ATOM
	xaCardinal       = 6  // predefined atom CARDINAL
	evtKeyPress      = 2
	evtButtonPress   = 4
	evtButtonRelease = 5
	evtMotionNotify  = 6
	evtFocusIn       = 9
	evtFocusOut      = 10
	evtExpose        = 12

	// The layout matches the Windows chat (chat_windows.go): a white header
	// with the logo, the messages, and a light composer band with a bordered
	// input and a Send button.
	chatW, chatH  = 380, 520
	chatHeaderH   = brandHeaderH
	chatComposerH = 68
	chatPad       = 16
	chatMarkSize  = 32 // the OpenRMM mark when no company logo is set (its native size)
	chatInputH    = 36
	chatSendW     = 76
	chatMaxMsgs   = 200

	// Colors as 0xRRGGBB pixels (24-bit TrueColor, like the rest of this file).
	chatBgRGB       = 0xFFFFFF
	chatComposerRGB = 0xF7F7F7
	chatDividerRGB  = 0xE5E5E5
	chatTextRGB     = 0x1F1F1F
	chatMutedRGB    = 0x707070
	chatNoticeRGB   = 0x5F5F5F
	chatBorderRGB   = 0xC8C8C8
	chatAccentRGB   = 0x0F6CBD
	chatTechRGB     = 0x7135A8
	chatYouRGB      = 0x146B38
	chatGuestRGB    = 0xA15C00 // amber: a guest, neither the technician nor the person here

	// Core X text is Latin-1, so the placeholder has no ellipsis character.
	chatLinuxPlaceholder = "Type a message..."
)

var (
	chatHistoryBox = rectBox{x: chatPad, y: chatHeaderH + 12, w: chatW - 2*chatPad, h: chatH - chatComposerH - 8 - (chatHeaderH + 12)}
	chatSendBox    = rectBox{x: chatW - chatPad - chatSendW, y: chatH - chatComposerH + (chatComposerH-chatInputH)/2, w: chatSendW, h: chatInputH}
	chatInputBox   = rectBox{x: chatPad, y: chatSendBox.y, w: chatSendBox.x - 8 - chatPad, h: chatInputH}
)

type chatLinuxOpts struct {
	TechLabel   string
	CompanyName string // shown next to the logo; "" for none
	LogoPNG     []byte
	LogoImg     *image.NRGBA
}

// chatEntry is one message as the window shows it. An entry with no sender is
// a notice from the session itself.
type chatEntry struct {
	sender string
	color  uint32
	body   string
	minute string
	lines  []string
	group  bool // continues the previous message from the same sender
}

type chatLinux struct {
	self      string     // how the person here is named (selfLabel)
	techLabel string     // technician label ("Technician" or username)
	header    linuxBrand // the header (header_linux.go)
	rootDepth byte
	maxReqLen int
	conn      net.Conn
	r         *bufio.Reader

	white, black uint32
	root, win    uint32
	rootW, rootH int // the screen's size, to place the window
	gc, font     uint32
	xidBase      uint32
	xidMask      uint32
	xidNext      uint32

	windowFonts

	// keycode → keysym table (col 0 unshifted, col 1 shifted).
	minKey  int
	perCode int
	keysyms []uint32

	mu      sync.Mutex
	msgs    []chatEntry
	input   []rune
	focused bool
	closed  bool
	onSend  func(string)

	// Drag state: click-and-drag on the window moves it (many WMs give this
	// utility window no title bar, so there's no other way to reposition it).
	dragging bool
	dragX    int16 // pointer offset within the window at grab time
	dragY    int16
}

// newChatWindowLinux opens and maps a chat window on the given display/auth.
// Returns nil (no error surfaced) if anything in the X handshake fails — chat is
// best-effort and must never break the remote session.
func newChatWindowLinux(display, authPath string, opts chatLinuxOpts, onSend func(string)) *chatLinux {
	return newChatWindowLinuxServer(xServer{display: display, auth: authPath}, allowedXServerUIDs(), opts, onSend)
}

func newChatWindowLinuxServer(s xServer, allowedUIDs []uint32, opts chatLinuxOpts, onSend func(string)) *chatLinux {
	conn, dnum, err := dialXServer(s, allowedUIDs...)
	if err != nil {
		return nil
	}
	name, data := authFromFileVerified(s.auth, dnum, s.uid, s.uid != 0)
	c := &chatLinux{
		conn:      conn,
		onSend:    onSend,
		self:      selfLabel(desktopAccount(s.auth)),
		techLabel: chatTechLabel(opts.TechLabel),
		header:    newLinuxBrand(opts.LogoImg, opts.CompanyName),
	}
	_ = conn.SetDeadline(time.Now().Add(x11SetupTimeout))
	if !c.handshake(name, data) {
		conn.Close()
		return nil
	}
	c.loadKeymap()
	// Resolve the EWMH atoms we use to avoid stealing focus (reply-bearing
	// requests — do them before the no-reply window setup below).
	userTime := c.internAtom("_NET_WM_USER_TIME")
	winType := c.internAtom("_NET_WM_WINDOW_TYPE")
	utility := c.internAtom("_NET_WM_WINDOW_TYPE_UTILITY")
	wmIcon := c.internAtom("_NET_WM_ICON")
	_ = conn.SetDeadline(time.Time{})

	c.font = c.newXID()
	c.openFont(c.font, "fixed")
	c.windowFonts = newWindowFonts(c.rootDepth)
	c.win = c.newXID()
	c.createWindow()
	c.gc = c.newXID()
	c.createGC()
	// No title in the window manager's title bar: the logo in the window
	// names it.
	c.setTitle("")
	var icon []uint32
	if opts.LogoImg != nil {
		icon = netWMIconScaled(opts.LogoImg)
	} else {
		icon = embeddedIcon()
	}
	if wmIcon != 0 && len(icon) > 0 {
		if req := changePropCardinalsBounded(c.win, wmIcon, icon, c.maxReqLen); len(req) > 0 {
			c.write(req)
		}
	}
	// Don't grab keyboard focus when the window maps: the technician injects
	// input into whatever host window is focused, so a chat window that stole
	// focus would swallow their keystrokes until they clicked back on the
	// desktop. _NET_WM_USER_TIME=0 tells the WM "do not focus me on map"; the
	// UTILITY type marks it auxiliary. The host user can still click to type.
	if userTime != 0 {
		c.changeProp32(userTime, xaCardinal, 0)
	}
	if winType != 0 && utility != 0 {
		c.changeProp32(winType, xaAtom, utility)
	}
	c.mapWindow()
	go c.eventLoop()
	c.redraw()
	return c
}

func (c *chatLinux) newXID() uint32 {
	id := c.xidBase | (c.xidNext & c.xidMask)
	c.xidNext++
	return id
}

// handshake performs the X11 setup and keeps the few screen fields we need
// (root window, white/black pixel) plus the resource-id allocator range.
func (c *chatLinux) handshake(name, data []byte) bool {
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
	if _, err := c.conn.Write(req); err != nil {
		return false
	}
	c.r = bufio.NewReaderSize(c.conn, 1<<15)
	hdr := make([]byte, 8)
	if _, err := io.ReadFull(c.r, hdr); err != nil {
		return false
	}
	b := make([]byte, int(le.Uint16(hdr[6:8]))*4)
	if _, err := io.ReadFull(c.r, b); err != nil || hdr[0] != 1 {
		return false
	}
	if len(b) < 40 {
		return false
	}
	p := 0
	u32 := func() uint32 { v := le.Uint32(b[p:]); p += 4; return v }
	u16 := func() uint16 { v := le.Uint16(b[p:]); p += 2; return v }
	u8 := func() byte { v := b[p]; p++; return v }
	_ = u32()                // release number
	c.xidBase = u32()        // resource-id base
	c.xidMask = u32()        // resource-id mask
	_ = u32()                // motion buffer size
	vlen := int(u16())       // vendor length
	c.maxReqLen = int(u16()) // max request length
	_ = u8()                 // number of screens
	nfmt := int(u8())        // number of pixmap formats
	_ = u8()                 // image byte order
	_ = u8()                 // bitmap bit order
	_ = u8()                 // scanline unit
	_ = u8()                 // scanline pad
	c.minKey = int(u8())
	_ = u8() // max keycode
	p += 4   // unused
	p += vlen + pad4(vlen)
	p += 8 * nfmt
	if p+40 > len(b) {
		return false
	}
	screen := p // the first SCREEN: root, colormap, white, black, masks, size, ...
	c.root = u32()
	_ = u32() // default colormap
	c.white = u32()
	c.black = u32()
	_ = u32() // current input masks
	c.rootW = int(u16())
	c.rootH = int(u16())
	c.rootDepth = b[screen+38]
	return true
}

func (c *chatLinux) loadKeymap() {
	if c.minKey == 0 {
		return
	}
	// Ask for a generous range; the server reports keysyms-per-keycode.
	count := 256 - c.minKey
	if count > 248 {
		count = 248
	}
	req := make([]byte, 8)
	req[0] = opGetKeyboardMapping
	le.PutUint16(req[2:], 2)
	req[4] = byte(c.minKey)
	req[5] = byte(count)
	if _, err := c.conn.Write(req); err != nil {
		return
	}
	h := make([]byte, 32)
	if _, err := io.ReadFull(c.r, h); err != nil || h[0] != 1 {
		return
	}
	c.perCode = int(h[1])
	words := uint64(le.Uint32(h[4:8]))
	if words*4 > maxX11ControlReplyBytes {
		return
	}
	n := int(words * 4)
	buf := make([]byte, n)
	if _, err := io.ReadFull(c.r, buf); err != nil {
		return
	}
	c.keysyms = make([]uint32, n/4)
	for i := range c.keysyms {
		c.keysyms[i] = le.Uint32(buf[i*4:])
	}
}

// keysym resolves a keycode + shift state to an X keysym via the loaded table.
func (c *chatLinux) keysym(keycode int, shift bool) uint32 {
	if c.perCode == 0 || keycode < c.minKey {
		return 0
	}
	base := (keycode - c.minKey) * c.perCode
	col := 0
	if shift && c.perCode > 1 {
		col = 1
	}
	if base+col >= len(c.keysyms) {
		return 0
	}
	ks := c.keysyms[base+col]
	if ks == 0 && col == 1 {
		ks = c.keysyms[base] // no shifted form → fall back to base
	}
	return ks
}

// ---- X requests ----

func (c *chatLinux) createWindow() {
	// Exposure | KeyPress | ButtonPress | ButtonRelease | Button1Motion |
	// FocusChange — the button/motion bits let us implement drag-to-move and
	// the Send button (see eventLoop); focus changes color the input box.
	const eventMask = 0x8000 | 0x0001 | 0x0004 | 0x0008 | 0x0100 | 0x200000
	req := make([]byte, 40)
	req[0] = opCreateWindow
	req[1] = 0 // depth = CopyFromParent
	le.PutUint16(req[2:], 10)
	le.PutUint32(req[4:], c.win)
	le.PutUint32(req[8:], c.root)
	// Bottom right of the screen, where a chat is expected (the WM may place
	// it elsewhere); w,h; border 0; class InputOutput(1); visual CopyFromParent(0)
	x, y := 60, 60
	if c.rootW > chatW+24 && c.rootH > chatH+64 {
		x, y = c.rootW-chatW-24, c.rootH-chatH-64
	}
	le.PutUint16(req[12:], uint16(int16(x)))
	le.PutUint16(req[14:], uint16(int16(y)))
	le.PutUint16(req[16:], chatW)
	le.PutUint16(req[18:], chatH)
	le.PutUint16(req[20:], 0)
	le.PutUint16(req[22:], 1)
	le.PutUint32(req[24:], 0)
	le.PutUint32(req[28:], 0x0002|0x0800) // BackPixel | EventMask
	le.PutUint32(req[32:], c.white)       // background pixel
	le.PutUint32(req[36:], eventMask)
	c.write(req)
}

// moveWindow repositions the window to root coordinates (x,y) via ConfigureWindow.
func (c *chatLinux) moveWindow(x, y int16) {
	req := make([]byte, 20)
	req[0] = opConfigureWindow
	le.PutUint16(req[2:], 5) // request length in 4-byte units
	le.PutUint32(req[4:], c.win)
	le.PutUint16(req[8:], 0x0003) // value-mask: X | Y
	le.PutUint32(req[12:], uint32(int32(x)))
	le.PutUint32(req[16:], uint32(int32(y)))
	c.write(req)
}

func (c *chatLinux) createGC() {
	req := make([]byte, 28)
	req[0] = opCreateGC
	le.PutUint16(req[2:], 7)
	le.PutUint32(req[4:], c.gc)
	le.PutUint32(req[8:], c.win)
	le.PutUint32(req[12:], 0x0004|0x0008|0x4000) // Foreground | Background | Font
	le.PutUint32(req[16:], c.black)
	le.PutUint32(req[20:], c.white)
	le.PutUint32(req[24:], c.font)
	c.write(req)
}

func (c *chatLinux) openFont(fid uint32, fname string) {
	nb := []byte(fname)
	body := 12 + len(nb) + pad4(len(nb))
	req := make([]byte, body)
	req[0] = opOpenFont
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], fid)
	le.PutUint16(req[8:], uint16(len(nb)))
	copy(req[12:], nb)
	c.write(req)
}

// internAtom resolves an atom name to its id (reply-bearing; call during setup
// before the event loop). Returns 0 on failure — callers skip the property.
func (c *chatLinux) internAtom(name string) uint32 {
	nb := []byte(name)
	body := 8 + len(nb) + pad4(len(nb))
	req := make([]byte, body)
	req[0] = opInternAtom
	req[1] = 0 // only-if-exists = false (create)
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint16(req[4:], uint16(len(nb)))
	copy(req[8:], nb)
	if _, err := c.conn.Write(req); err != nil {
		return 0
	}
	h := make([]byte, 32)
	if _, err := io.ReadFull(c.r, h); err != nil || h[0] != 1 {
		return 0
	}
	return le.Uint32(h[8:])
}

// changeProp32 replaces a single 32-bit window property.
func (c *chatLinux) changeProp32(prop, typ, val uint32) {
	req := make([]byte, 28)
	req[0] = opChangeProperty
	req[1] = 0 // Replace
	le.PutUint16(req[2:], 7)
	le.PutUint32(req[4:], c.win)
	le.PutUint32(req[8:], prop)
	le.PutUint32(req[12:], typ)
	req[16] = 32 // format
	le.PutUint32(req[20:], 1)
	le.PutUint32(req[24:], val)
	c.write(req)
}

func (c *chatLinux) mapWindow() {
	req := make([]byte, 8)
	req[0] = opMapWindow
	le.PutUint16(req[2:], 2)
	le.PutUint32(req[4:], c.win)
	c.write(req)
}

func (c *chatLinux) setTitle(title string) {
	tb := latin1(title)
	body := 24 + len(tb) + pad4(len(tb))
	req := make([]byte, body)
	req[0] = opChangeProperty
	req[1] = 0 // Replace
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], c.win)
	le.PutUint32(req[8:], xaWMName)
	le.PutUint32(req[12:], xaString)
	req[16] = 8 // format
	le.PutUint32(req[20:], uint32(len(tb)))
	copy(req[24:], tb)
	c.write(req)
}

func (c *chatLinux) clearArea() {
	req := make([]byte, 16)
	req[0] = opClearArea
	le.PutUint16(req[2:], 4)
	le.PutUint32(req[4:], c.win)
	// x,y,w,h all zero-origin/full → whole window (w=h=0 means "to window edge")
	c.write(req)
}

func (c *chatLinux) write(b []byte) {
	if c.conn != nil {
		_, _ = c.conn.Write(b)
	}
}

// ---- drawing & events ----

func (c *chatLinux) putImage(x, y int, img *image.NRGBA) {
	if req := putImageNRGBA(c.win, c.gc, c.rootDepth, x, y, img, chatBgRGB); len(req) > 0 {
		c.write(req)
	}
}

func (c *chatLinux) fillRect(r rectBox, color uint32) {
	c.foreground(color)
	req := make([]byte, 20)
	req[0] = opPolyFillRectangle
	le.PutUint16(req[2:], 5)
	le.PutUint32(req[4:], c.win)
	le.PutUint32(req[8:], c.gc)
	le.PutUint16(req[12:], uint16(int16(r.x)))
	le.PutUint16(req[14:], uint16(int16(r.y)))
	le.PutUint16(req[16:], uint16(r.w))
	le.PutUint16(req[18:], uint16(r.h))
	c.write(req)
}

// strokeRect draws a rectangle's outline, width pixels thick.
func (c *chatLinux) strokeRect(r rectBox, color uint32, width int) {
	for i := 0; i < width; i++ {
		c.foreground(color)
		req := make([]byte, 20)
		req[0] = opPolyRectangle
		le.PutUint16(req[2:], 5)
		le.PutUint32(req[4:], c.win)
		le.PutUint32(req[8:], c.gc)
		le.PutUint16(req[12:], uint16(int16(r.x+i)))
		le.PutUint16(req[14:], uint16(int16(r.y+i)))
		le.PutUint16(req[16:], uint16(r.w-1-2*i))
		le.PutUint16(req[18:], uint16(r.h-1-2*i))
		c.write(req)
	}
}

func (c *chatLinux) text(x, y int, s string, fg, bg uint32) {
	c.textIn(c.body, x, y, s, fg, bg)
}

func (c *chatLinux) textIn(f chatFontX, x, y int, s string, fg, bg uint32) {
	if f.face == nil {
		c.setColors(fg, bg)
	}
	f.drawText(c.win, c.gc, c.rootDepth, c.maxReqLen, x, y, s, fg, bg, c.write)
}

func (c *chatLinux) lineH() int { return c.body.ascent + c.body.descent + 3 }

// chatLinuxLine is one drawn line of the history: text runs left to right.
type chatLinuxLine struct {
	runs   []chatLinuxRun
	gap    int  // space above the line
	center bool // a session notice
}

type chatLinuxRun struct {
	text  string
	color uint32
	bold  bool
}

// historyLines lays the messages out as lines, oldest first.
func (c *chatLinux) historyLines() []chatLinuxLine {
	width := chatHistoryBox.w
	var lines []chatLinuxLine
	for i, m := range c.msgs {
		gap := 12
		if i == 0 {
			gap = 0
		}
		switch {
		case m.sender == "":
			for k, l := range m.lines {
				g := 2
				if k == 0 {
					g = gap
				}
				lines = append(lines, chatLinuxLine{runs: []chatLinuxRun{{l, chatNoticeRGB, false}}, gap: g, center: true})
			}
			continue
		case !m.group || i == 0:
			name := c.bold.ellipsize(m.sender, width-c.body.width("  "+m.minute))
			lines = append(lines, chatLinuxLine{runs: []chatLinuxRun{{name, m.color, true}, {"  " + m.minute, chatMutedRGB, false}}, gap: gap})
			gap = 2
		default:
			gap = 4
		}
		for k, l := range m.lines {
			g := 0
			if k == 0 {
				g = gap
			}
			lines = append(lines, chatLinuxLine{runs: []chatLinuxRun{{l, chatTextRGB, false}}, gap: g})
		}
	}
	return lines
}

// redraw repaints the whole window: header, messages (or the hint), and the
// composer. Every area is filled, so nothing needs clearing first.
func (c *chatLinux) redraw() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	composerTop := chatH - chatComposerH

	c.fillRect(rectBox{0, 0, chatW, composerTop}, chatBgRGB)
	c.header.draw(c, c.windowFonts, chatW, chatHeaderTag)

	// Messages, newest at the bottom; the oldest scroll off the top.
	box := chatHistoryBox
	if len(c.msgs) == 0 {
		mid := box.y + box.h/2
		title := chatHintTitle
		c.textIn(c.bold, box.x+(box.w-c.bold.width(title))/2, mid-c.lineH(), title, chatTextRGB, chatBgRGB)
		for k, l := range c.body.wrap(chatHintBody, box.w-32) {
			c.text(box.x+(box.w-c.body.width(l))/2, mid+8+k*c.lineH(), l, chatMutedRGB, chatBgRGB)
		}
	} else {
		// From the top while it fits; once it does not, the newest line sits
		// at the bottom and the oldest scroll off the top.
		lines := c.historyLines()
		first, used := len(lines), 0
		for first > 0 {
			need := c.lineH() + lines[first-1].gap
			if used+need > box.h {
				break
			}
			used += need
			first--
		}
		y := box.y
		if first > 0 {
			y = box.y + box.h - used
		}
		for _, l := range lines[first:] {
			y += l.gap
			x := box.x
			if l.center {
				n := 0
				for _, run := range l.runs {
					n += c.body.width(run.text)
				}
				x = box.x + (box.w-n)/2
			}
			for _, run := range l.runs {
				f := c.body
				if run.bold {
					f = c.bold
				}
				c.textIn(f, x, y+c.body.ascent, run.text, run.color, chatBgRGB)
				x += f.width(run.text)
			}
			y += c.lineH()
		}
	}

	// Composer: a light band with the bordered input box and Send.
	c.fillRect(rectBox{0, composerTop, chatW, chatComposerH}, chatComposerRGB)
	c.fillRect(rectBox{0, composerTop, chatW, 1}, chatDividerRGB)
	c.fillRect(chatInputBox, chatBgRGB)
	if c.focused {
		c.strokeRect(chatInputBox, chatAccentRGB, 2)
	} else {
		c.strokeRect(chatInputBox, chatBorderRGB, 1)
	}
	baseline := chatInputBox.y + chatInputBox.h/2 + (c.body.ascent-c.body.descent)/2
	textX := chatInputBox.x + 12

	if len(c.input) == 0 {
		c.text(textX, baseline, chatLinuxPlaceholder, chatMutedRGB, chatBgRGB)
		if c.focused {
			c.fillRect(rectBox{textX, baseline - c.body.ascent, 1, c.body.ascent + c.body.descent}, chatTextRGB)
		}
	} else {
		shown := c.input[len(c.input):]
		for i := len(c.input) - 1; i >= 0; i-- {
			if c.body.width(string(c.input[i:])) > chatInputBox.w-26 {
				break
			}
			shown = c.input[i:]
		}
		c.text(textX, baseline, string(shown), chatTextRGB, chatBgRGB)
		caretX := textX + c.body.width(string(shown)) + 1
		c.fillRect(rectBox{caretX, baseline - c.body.ascent, 1, c.body.ascent + c.body.descent}, chatTextRGB)
	}
	c.fillRect(chatSendBox, chatAccentRGB)
	label := "Send"
	c.textIn(c.bold, chatSendBox.x+(chatSendBox.w-c.bold.width(label))/2, chatSendBox.y+chatSendBox.h/2+(c.body.ascent-c.body.descent)/2, label, chatBgRGB, chatAccentRGB)
}

func (c *chatLinux) setColors(fg, bg uint32) {
	req := make([]byte, 20)
	req[0] = 56 // ChangeGC
	le.PutUint16(req[2:], 5)
	le.PutUint32(req[4:], c.gc)
	le.PutUint32(req[8:], 0x0004|0x0008)
	le.PutUint32(req[12:], fg)
	le.PutUint32(req[16:], bg)
	c.write(req)
}

func (c *chatLinux) foreground(color uint32) {
	req := make([]byte, 16)
	req[0] = 56 // ChangeGC
	le.PutUint16(req[2:], 4)
	le.PutUint32(req[4:], c.gc)
	le.PutUint32(req[8:], 0x0004) // GCForeground
	le.PutUint32(req[12:], color)
	c.write(req)
}

// latin1 maps a UTF-8 string to ISO-8859-1 bytes, which is what core-X text
// requests (ImageText8 / WM_NAME STRING) expect. Typographic quotes, dashes and
// the ellipsis, common in pasted text, become their ASCII forms; other code
// points beyond Latin-1 (emoji, most scripts) become '?' instead of multi-byte
// garbage glyphs.
func latin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r <= 0xff:
			out = append(out, byte(r))
		case r == '‘' || r == '’' || r == '′':
			out = append(out, '\'')
		case r == '“' || r == '”' || r == '″':
			out = append(out, '"')
		case r == '–' || r == '—' || r == '−':
			out = append(out, '-')
		case r == '…':
			out = append(out, "..."...)
		default:
			out = append(out, '?')
		}
	}
	return out
}

// parseEntry splits a queued line into sender and text (see chat.go).
func (c *chatLinux) parseEntry(line string) chatEntry {
	switch {
	case strings.HasPrefix(line, "Tech: "):
		return chatEntry{sender: c.techLabel, color: chatTechRGB, body: strings.TrimPrefix(line, "Tech: ")}
	case strings.HasPrefix(line, "You: "):
		return chatEntry{sender: c.self, color: chatYouRGB, body: strings.TrimPrefix(line, "You: ")}
	case strings.HasPrefix(line, chatGuestPrefix):
		// A guest line reads "<name> (guest): <text>" (guestChatText).
		rest := strings.TrimPrefix(line, chatGuestPrefix)
		if i := guestSeparator(rest); i > 0 {
			return chatEntry{sender: rest[:i], color: chatGuestRGB, body: rest[i+2:]}
		}
		return chatEntry{body: rest}
	}
	// A session notice may start with a symbol (inputlock_*.go) that core X
	// fonts cannot draw.
	return chatEntry{body: strings.TrimLeft(line, "⚠✓ ")}
}

// addLocked records a message; c.mu is held. A burst from the same person in
// the same minute reads as one message.
func (c *chatLinux) addLocked(line string) {
	line = boundChatText(line)
	e := c.parseEntry(line)
	e.lines = c.body.wrap(e.body, chatHistoryBox.w)
	e.minute = time.Now().Format("15:04")
	if n := len(c.msgs); n > 0 && e.sender != "" {
		prev := c.msgs[n-1]
		e.group = prev.sender == e.sender && prev.color == e.color && prev.minute == e.minute
	}
	c.msgs = append(c.msgs, e)
	if len(c.msgs) > chatMaxMsgs {
		c.msgs = c.msgs[len(c.msgs)-chatMaxMsgs:]
	}
}

// append adds a line and repaints. Safe to call from the capture goroutine.
func (c *chatLinux) append(line string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.addLocked(line)
	c.mu.Unlock()
	c.redraw()
}

func (c *chatLinux) eventLoop() {
	ev := make([]byte, 32)
	for {
		if _, err := io.ReadFull(c.r, ev); err != nil {
			c.mu.Lock()
			c.closed = true
			c.mu.Unlock()
			return
		}
		switch ev[0] & 0x7f {
		case evtExpose:
			// Redraw once per expose burst (count==0 is the last rectangle).
			if le.Uint16(ev[16:]) == 0 {
				c.redraw()
			}
		case evtKeyPress:
			c.onKey(int(ev[1]), le.Uint16(ev[28:])&0x01 != 0)
		case evtFocusIn, evtFocusOut:
			c.mu.Lock()
			c.focused = ev[0]&0x7f == evtFocusIn
			c.mu.Unlock()
			c.redraw()
		case evtButtonPress:
			if ev[1] != 1 { // button 1 only
				break
			}
			x, y := int(int16(le.Uint16(ev[24:]))), int(int16(le.Uint16(ev[26:])))
			if chatSendBox.contains(x, y) {
				c.submit()
				break
			}
			// Anywhere else starts a drag: remember where inside the window
			// we grabbed (event-x/y).
			c.dragging = true
			c.dragX, c.dragY = int16(x), int16(y)
		case evtButtonRelease:
			c.dragging = false
		case evtMotionNotify:
			// Move the window so the grab point stays under the pointer
			// (root-x/y minus the in-window offset).
			if c.dragging {
				c.moveWindow(int16(le.Uint16(ev[20:]))-c.dragX, int16(le.Uint16(ev[22:]))-c.dragY)
			}
		}
	}
}

// submit sends the input line through onSend and shows it as the person's.
func (c *chatLinux) submit() {
	c.mu.Lock()
	text := strings.TrimSpace(string(c.input))
	c.input = nil
	if text != "" {
		c.addLocked("You: " + text)
	}
	send := c.onSend
	c.mu.Unlock()
	if text != "" && send != nil {
		send(text)
	}
	c.redraw()
}

// onKey edits the input line; Return submits it via onSend.
func (c *chatLinux) onKey(keycode int, shift bool) {
	ks := c.keysym(keycode, shift)
	switch {
	case ks == 0xff0d || ks == 0xff8d: // Return / KP_Enter
		c.submit()
	case ks == 0xff08: // BackSpace
		c.mu.Lock()
		if n := len(c.input); n > 0 {
			c.input = c.input[:n-1]
		}
		c.mu.Unlock()
		c.redraw()
	case ks == 0x20 || (ks >= 0x21 && ks <= 0x7e) || (ks >= 0xa0 && ks <= 0xff):
		c.mu.Lock()
		if len(c.input) < maxChatInputRunes {
			c.input = append(c.input, rune(ks))
		}
		c.mu.Unlock()
		c.redraw()
	}
}

func (c *chatLinux) close() {
	c.mu.Lock()
	c.closed = true
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()
	if conn != nil {
		conn.Close()
	}
}

// isClosed reports whether the window is gone — closed by us or by the user
// clicking the WM close button (which kills the client and ends eventLoop).
func (c *chatLinux) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}
