//go:build linux

package main

// The chat window's icon. Windows reads the icon from the executable
// (rsrc_windows_*.syso); an X11 window has none unless it says so, and without
// _NET_WM_ICON the window manager shows a generic one in the title bar, the
// panel and the Alt+Tab list — the host user sees a nameless window asking
// them to talk to somebody.
//
// The PNGs are the product logo cut down by `make icons`. Decoding them needs
// only the standard library, which keeps the sidecar free of CGO.

import (
	"bytes"
	"embed"
	"image"
	"image/draw"
	"image/png"
	"log"
)

//go:embed icon/openrmm-16.png icon/openrmm-32.png icon/openrmm-48.png
var iconFS embed.FS

var iconFiles = []string{"icon/openrmm-16.png", "icon/openrmm-32.png", "icon/openrmm-48.png"}

// netWMIcon returns the _NET_WM_ICON value: for each size, width, height and
// then width*height pixels as ARGB, not premultiplied, row by row. Sizes that
// fail to decode are skipped; nil means no icon at all.
func netWMIcon(pngs [][]byte) []uint32 {
	var out []uint32
	for _, b := range pngs {
		img, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			log.Printf("chat: icon: %v", err)
			continue
		}
		bounds := img.Bounds()
		// NRGBA is straight (non-premultiplied) alpha, which is what EWMH wants.
		n := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
		draw.Draw(n, n.Bounds(), img, bounds.Min, draw.Src)
		w, h := n.Bounds().Dx(), n.Bounds().Dy()
		out = append(out, uint32(w), uint32(h))
		for i := 0; i < len(n.Pix); i += 4 {
			r, g, b, a := uint32(n.Pix[i]), uint32(n.Pix[i+1]), uint32(n.Pix[i+2]), uint32(n.Pix[i+3])
			out = append(out, a<<24|r<<16|g<<8|b)
		}
	}
	return out
}

func embeddedIcon() []uint32 {
	var pngs [][]byte
	for _, name := range iconFiles {
		if b, err := iconFS.ReadFile(name); err == nil {
			pngs = append(pngs, b)
		}
	}
	return netWMIcon(pngs)
}

func embeddedLogoImage() *image.NRGBA {
	b, err := iconFS.ReadFile("icon/openrmm-32.png")
	if err != nil {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	bounds := img.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(n, n.Bounds(), img, bounds.Min, draw.Src)
	return n
}

// putImageNRGBA builds a core X11 PutImage (ZPixmap) request rendering img
// alpha-composited onto bgRGB (0x00RRGGBB) at (x, y). Only supports 24/32-bit
// true-color root depths (standard on every modern X11 desktop).
func putImageNRGBA(win, gc uint32, depth byte, x, y int, img *image.NRGBA, bgRGB uint32) []byte {
	if img == nil || (depth != 24 && depth != 32) {
		return nil
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	body := 24 + 4*w*h
	if body/4 > 65535 {
		return nil
	}
	bgR := uint32((bgRGB >> 16) & 0xFF)
	bgG := uint32((bgRGB >> 8) & 0xFF)
	bgB := uint32(bgRGB & 0xFF)

	req := make([]byte, body)
	req[0] = 72 // opPutImage
	req[1] = 2  // ZPixmap
	le.PutUint16(req[2:], uint16(body/4))
	le.PutUint32(req[4:], win)
	le.PutUint32(req[8:], gc)
	le.PutUint16(req[12:], uint16(w))
	le.PutUint16(req[14:], uint16(h))
	le.PutUint16(req[16:], uint16(int16(x)))
	le.PutUint16(req[18:], uint16(int16(y)))
	req[20] = 0 // left-pad
	req[21] = depth
	off := 24
	for i := 0; i < w*h; i++ {
		sr := uint32(img.Pix[i*4+0])
		sg := uint32(img.Pix[i*4+1])
		sb := uint32(img.Pix[i*4+2])
		sa := uint32(img.Pix[i*4+3])
		inv := 255 - sa
		req[off+0] = byte((sb*sa + bgB*inv + 127) / 255)
		req[off+1] = byte((sg*sa + bgG*inv + 127) / 255)
		req[off+2] = byte((sr*sa + bgR*inv + 127) / 255)
		req[off+3] = 0xFF
		off += 4
	}
	return req
}

// netWMIconScaled builds a _NET_WM_ICON CARDINAL[] payload scaled to at most
// 48x48 pixels so the resulting ChangeProperty request stays under 2,312 4-byte
// units (well within the X11 core protocol minimum max-request-length of 4,096).
func netWMIconScaled(img *image.NRGBA) []uint32 {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	if w > 48 || h > 48 {
		dstW, dstH := 48, 48
		if w >= h {
			dstH = max(1, h*48/w)
		} else {
			dstW = max(1, w*48/h)
		}
		img = scaleNRGBA(img, dstW, dstH)
		if img == nil {
			return nil
		}
		b = img.Bounds()
		w, h = b.Dx(), b.Dy()
	}
	out := make([]uint32, 0, 2+w*h)
	out = append(out, uint32(w), uint32(h))
	for i := 0; i < w*h; i++ {
		r := uint32(img.Pix[i*4+0])
		g := uint32(img.Pix[i*4+1])
		bl := uint32(img.Pix[i*4+2])
		a := uint32(img.Pix[i*4+3])
		out = append(out, a<<24|r<<16|g<<8|bl)
	}
	return out
}

// changePropCardinals replaces a window property with a CARDINAL[] value.
func changePropCardinals(win, prop uint32, vals []uint32) []byte {
	return changePropCardinalsBounded(win, prop, vals, 0)
}

// changePropCardinalsBounded builds a ChangeProperty CARDINAL[] request when it
// fits within both X11's uint16 length field (65535 units) and the server's
// advertised maxReqLen (when > 0). Returns nil if the payload would exceed limits.
func changePropCardinalsBounded(win, prop uint32, vals []uint32, maxReqLen int) []byte {
	body := 24 + 4*len(vals)
	units := body / 4
	if units > 65535 || (maxReqLen > 0 && units > maxReqLen) {
		return nil
	}
	req := make([]byte, body)
	req[0] = opChangeProperty
	req[1] = 0 // Replace
	le.PutUint16(req[2:], uint16(units))
	le.PutUint32(req[4:], win)
	le.PutUint32(req[8:], prop)
	le.PutUint32(req[12:], xaCardinal)
	req[16] = 32 // format
	le.PutUint32(req[20:], uint32(len(vals)))
	for i, v := range vals {
		le.PutUint32(req[24+4*i:], v)
	}
	return req
}
