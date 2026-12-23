//go:build linux

package main

import (
	"image"
	"image/color"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// The chat and approval dialog share the same typography. Each window owns
// its faces, since an OpenType face reuses buffers when measuring and drawing.
// On displays without 32-bit ZPixmap storage, keep the core X fixed font.
type chatFontX struct {
	face            font.Face
	ascent, descent int
}

type windowFonts struct{ body, bold, brand, small chatFontX }

func newWindowFonts(depth byte) windowFonts {
	fallback := chatFontX{ascent: 10, descent: 3}
	fonts := windowFonts{fallback, fallback, fallback, fallback}
	if depth != 24 && depth != 32 {
		return fonts
	}
	regular, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return fonts
	}
	bold, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return fonts
	}
	return windowFonts{newChatFont(regular, 14), newChatFont(bold, 14), newChatFont(bold, 17), newChatFont(regular, 12)}
}

func newChatFont(tt *opentype.Font, size float64) chatFontX {
	face, err := opentype.NewFace(tt, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return chatFontX{ascent: 10, descent: 3}
	}
	m := face.Metrics()
	return chatFontX{face, m.Ascent.Ceil(), m.Descent.Ceil()}
}

// ParseCollection accepts both individual fonts and TrueType collections.
func systemApprovalFont(path string) chatFontX {
	data, err := os.ReadFile(path)
	if err != nil {
		return chatFontX{}
	}
	fonts, err := opentype.ParseCollection(data)
	if err != nil {
		return chatFontX{}
	}
	tt, err := fonts.Font(0)
	if err != nil {
		return chatFontX{}
	}
	return newChatFont(tt, 13)
}

func (f chatFontX) width(s string) int {
	if f.face == nil {
		return 6 * len(latin1(s))
	}
	return font.MeasureString(f.face, s).Ceil()
}

// drawText sends only the pixels of this run. Limit each request to the
// server's advertised maximum, even on X servers with small request buffers.
func (f chatFontX) drawText(win, gc uint32, depth byte, limit, x, y int, s string, fg, bg uint32, write func([]byte)) {
	if f.face == nil {
		bs := latin1(s)
		if len(bs) > 255 {
			bs = bs[:255]
		}
		req := make([]byte, 16+len(bs)+pad4(len(bs)))
		req[0], req[1] = opImageText8, byte(len(bs))
		le.PutUint16(req[2:], uint16(len(req)/4))
		le.PutUint32(req[4:], win)
		le.PutUint32(req[8:], gc)
		le.PutUint16(req[12:], uint16(x))
		le.PutUint16(req[14:], uint16(y))
		copy(req[16:], bs)
		write(req)
		return
	}
	w, h := f.width(s), f.ascent+f.descent
	if w <= 0 {
		return
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	drawer := font.Drawer{Dst: img, Src: image.NewUniform(color.NRGBA{R: byte(fg >> 16), G: byte(fg >> 8), B: byte(fg), A: 255}), Face: f.face, Dot: fixed.P(0, f.ascent)}
	drawer.DrawString(s)
	rows := max(1, (limit-6)/w)
	for top := 0; top < h; top += rows {
		strip := img.SubImage(image.Rect(0, top, w, min(top+rows, h))).(*image.NRGBA)
		write(putImageNRGBA(win, gc, depth, x, y-f.ascent+top, strip, bg))
	}
}

// wrap breaks at word boundaries, splitting unbroken strings at rune boundaries.
func (f chatFontX) wrap(s string, width int) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			if line != "" {
				if f.width(line+" "+word) <= width {
					line += " " + word
					continue
				}
				lines = append(lines, line)
				line = ""
			}
			if f.width(word) <= width {
				line = word
				continue
			}
			start := 0
			for i := range word {
				_, size := utf8.DecodeRuneInString(word[i:])
				if i > start && f.width(word[start:i+size]) > width {
					lines = append(lines, word[start:i])
					start = i
				}
			}
			line = word[start:]
		}
		lines = append(lines, line)
	}
	return lines
}

func (f chatFontX) ellipsize(s string, width int) string {
	if f.width(s) <= width {
		return s
	}
	end := 0
	for i := range s {
		if f.width(s[:i]+"...") > width {
			break
		}
		end = i
	}
	return s[:end] + "..."
}
