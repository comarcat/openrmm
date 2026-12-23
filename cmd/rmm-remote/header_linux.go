//go:build linux

package main

import (
	"image"

	"github.com/p1ngu/rmm/internal/models"
)

// linuxBrand is the header the chat and the approval window share
// (branding.go): the company logo and name, or the OpenRMM mark and name.
type linuxBrand struct {
	logo    *image.NRGBA // at its header size: the company's, or the OpenRMM mark
	custom  bool         // logo is the company's
	company string
}

func newLinuxBrand(logo *image.NRGBA, company string) linuxBrand {
	b := linuxBrand{custom: logo != nil, company: models.CleanRemoteDisplayName(company)}
	src, maxW, maxH := logo, chatLogoMaxW, chatLogoMaxH
	if src == nil {
		// A name without a logo stands alone: the OpenRMM mark next to it
		// would read as the company's.
		if b.company != "" {
			return b
		}
		src, maxW, maxH = embeddedLogoImage(), chatMarkSize, chatMarkSize
	}
	if w, h := chatLogoSize(src, maxW, maxH); w > 0 {
		b.logo = scaleNRGBA(src, w, h)
	}
	return b
}

// xHeaderPainter is what drawing the header needs from a window.
type xHeaderPainter interface {
	fillRect(r rectBox, color uint32)
	textIn(f chatFontX, x, y int, s string, fg, bg uint32)
	putImage(x, y int, img *image.NRGBA)
}

// draw paints the header of a window w wide over its background: the logo,
// then the company name over tag, or tag at the right edge when there is no
// name.
func (b linuxBrand) draw(p xHeaderPainter, f windowFonts, w int, tag string) {
	p.fillRect(rectBox{0, brandHeaderH, w, 1}, chatDividerRGB)
	mid := func(font chatFontX) int { return brandHeaderH/2 + (font.ascent-font.descent)/2 }
	x := chatPad
	if b.logo != nil {
		p.putImage(x, (brandHeaderH-b.logo.Bounds().Dy())/2, b.logo)
		x += b.logo.Bounds().Dx()
		if b.custom {
			x += brandGap
		} else {
			x += 10
		}
	}
	switch {
	case b.company != "":
		nameH, tagH := f.brand.ascent+f.brand.descent, f.small.ascent+f.small.descent
		top := (brandHeaderH - nameH - brandNameGap - tagH) / 2
		avail := w - chatPad - x
		p.textIn(f.brand, x, top+f.brand.ascent, f.brand.ellipsize(b.company, avail), chatTextRGB, chatBgRGB)
		p.textIn(f.small, x, top+nameH+brandNameGap+f.small.ascent, f.small.ellipsize(tag, avail), chatMutedRGB, chatBgRGB)
		return
	case !b.custom:
		p.textIn(f.brand, x, mid(f.brand), chatFallbackName, chatTextRGB, chatBgRGB)
	}
	// What the window is, for someone who did not open it.
	p.textIn(f.small, w-chatPad-f.small.width(tag), mid(f.small), tag, chatMutedRGB, chatBgRGB)
}
