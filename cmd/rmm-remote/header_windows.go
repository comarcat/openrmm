//go:build windows

package main

import (
	"image"
	"unsafe"

	"github.com/p1ngu/rmm/internal/models"
)

// brandHeader is the header the chat and the approval window share
// (branding.go): the company logo and name, or the OpenRMM mark and name.
type brandHeader struct {
	company   string
	logoBmp   uintptr // the company logo, blended onto the header's white
	logoW     int
	logoH     int
	fallbackI uintptr // the OpenRMM mark, with neither a logo nor a name
	customI   uintptr // the company logo as the taskbar's icon
}

// loadBrand prepares the header for the layout's DPI and returns the window's
// big icon (taskbar and Alt+Tab): the company logo, else the OpenRMM icon.
func (b *brandHeader) loadBrand(hInst uintptr, L *chatLayout, logo *image.NRGBA, company string) uintptr {
	b.company = models.CleanRemoteDisplayName(company)
	if logo != nil {
		b.customI = createIconFromNRGBA(logo, 32)
		b.logoW, b.logoH = chatLogoSize(logo, L.px(chatLogoMaxW), L.px(chatLogoMaxH))
		b.logoBmp = createBlendedDIB(logo, b.logoW, b.logoH, clrChatBg)
	}
	// A name without a logo stands alone: the OpenRMM mark next to it would
	// read as the company's.
	if b.logoBmp == 0 && b.company == "" {
		b.fallbackI = appIcon(hInst, smCxIcon)
	}
	if b.customI != 0 {
		return b.customI
	}
	return appIcon(hInst, smCxIcon)
}

// paintBrand draws the header over the window's background: the logo, then
// the company name over tag, or tag at the right edge when there is no name.
func (b *brandHeader) paintBrand(hdc uintptr, L *chatLayout, brand, small uintptr, tag string) {
	px := L.px
	fillChatRect(hdc, winRect{0, int32(L.headerH), int32(L.w), int32(L.headerH + max(1, px(1)))}, clrChatDivider)
	x := L.logoX
	right := int32(L.w - px(chatPadX))
	if b.logoBmp != 0 {
		blitBitmap(hdc, b.logoBmp, x, (L.headerH-b.logoH)/2, b.logoW, b.logoH)
		x += b.logoW + px(brandGap)
	}
	switch {
	case b.company != "":
		nameH, tagH := textLineHeight(hdc, brand), textLineHeight(hdc, small)
		top := (L.headerH - nameH - px(brandNameGap) - tagH) / 2
		name := winRect{int32(x), int32(top), right, int32(top + nameH)}
		drawChatText(hdc, brand, clrChatText, b.company, name, dtLeft|dtSingleLine|dtNoPrefix|dtEndEllipsis)
		under := winRect{int32(x), name.Bottom + int32(px(brandNameGap)), right, name.Bottom + int32(px(brandNameGap)+tagH)}
		drawChatText(hdc, small, clrChatMuted, tag, under, dtLeft|dtSingleLine|dtNoPrefix|dtEndEllipsis)
		return
	case b.logoBmp == 0:
		size := L.markSize
		if b.fallbackI != 0 {
			procDrawIconEx.Call(hdc, uintptr(x), uintptr((L.headerH-size)/2), b.fallbackI, uintptr(size), uintptr(size), 0, 0, diNormal)
		}
		name := winRect{int32(x + size + px(10)), 0, right, int32(L.headerH)}
		drawChatText(hdc, brand, clrChatText, chatFallbackName, name, dtLeft|dtVCenter|dtSingleLine|dtNoPrefix)
	}
	// What the window is, for someone who did not open it.
	drawChatText(hdc, small, clrChatMuted, tag, winRect{0, 0, right, int32(L.headerH)}, dtRight|dtVCenter|dtSingleLine|dtNoPrefix)
}

// freeBrand releases the header's GDI objects.
func (b *brandHeader) freeBrand() {
	if b.logoBmp != 0 {
		procDeleteObject.Call(b.logoBmp)
		b.logoBmp = 0
	}
	if b.customI != 0 {
		procDestroyIcon.Call(b.customI)
		b.customI = 0
	}
}

// textLineHeight is the height of one line of text in font.
func textLineHeight(hdc, font uintptr) int {
	old, _, _ := procSelectObject.Call(hdc, font)
	var r winRect
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16("Ag"))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), dtCalcRect|dtSingleLine|dtNoPrefix)
	procSelectObject.Call(hdc, old)
	return int(r.Bottom - r.Top)
}
