//go:build windows

package main

import (
	"image"
	"unsafe"
)

var (
	procCreateBitmap       = gdi32.NewProc("CreateBitmap")
	procCreateIconIndirect = user32.NewProc("CreateIconIndirect")
	procDestroyIcon        = user32.NewProc("DestroyIcon")
	procBeginPaint         = user32.NewProc("BeginPaint")
	procEndPaint           = user32.NewProc("EndPaint")
	procSetBkMode          = gdi32.NewProc("SetBkMode")
	procDrawTextW          = user32.NewProc("DrawTextW")
	procCreatePen          = gdi32.NewProc("CreatePen")
	procRoundRect          = gdi32.NewProc("RoundRect")
	procFillRect           = user32.NewProc("FillRect")
)

const (
	wmPaint       = 0x000F
	bkTransparent = 1
	dtCenter      = 0x0001
	dtVCenter     = 0x0004
	dtSingleLine  = 0x0020
	dtLeft        = 0x0000
	dtEndEllipsis = 0x8000
	psSolid       = 0
)

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     winRect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

// createIconFromNRGBA builds a Win32 HICON (size x size, 32-bit BGRA with
// alpha channel) from an NRGBA image without CGO. Caller owns the HICON and
// releases it with procDestroyIcon.
func createIconFromNRGBA(src *image.NRGBA, size int) uintptr {
	if src == nil || size <= 0 {
		return 0
	}
	scaled := scaleNRGBA(src, size, size)
	if scaled == nil {
		return 0
	}
	bi := bitmapInfo{Header: bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(size),
		Height:      -int32(size), // top-down DIB
		Planes:      1,
		BitCount:    32,
		Compression: dibRGB,
	}}
	var bits unsafe.Pointer
	hColor, _, _ := procCreateDIB.Call(0, uintptr(unsafe.Pointer(&bi)), dibRGB, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hColor == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(hColor)

	pix := unsafe.Slice((*byte)(bits), size*size*4)
	for i := 0; i < size*size; i++ {
		r := scaled.Pix[i*4+0]
		g := scaled.Pix[i*4+1]
		b := scaled.Pix[i*4+2]
		a := scaled.Pix[i*4+3]
		// Win32 32bpp icon DIB expects BGRA.
		pix[i*4+0] = b
		pix[i*4+1] = g
		pix[i*4+2] = r
		pix[i*4+3] = a
	}

	// Zeroed 1bpp AND mask (word-aligned rows) so CreateBitmap never reads
	// uninitialized GDI memory for icon mask bits.
	maskStride := ((size + 15) / 16) * 2
	maskBits := make([]byte, maskStride*size)
	hMask, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))
	if hMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hMask)

	ii := iconInfo{
		fIcon:    1,
		hbmMask:  hMask,
		hbmColor: hColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}

// createBlendedDIB creates an opaque 32-bit top-down BGRA HBITMAP sized
// (dstW x dstH) with src alpha-composited over bgColorRef (0x00BBGGRR) so it
// can be blitted directly in WM_PAINT via BitBlt without AlphaBlend dependencies.
func createBlendedDIB(src *image.NRGBA, dstW, dstH int, bgColorRef uint32) uintptr {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return 0
	}
	scaled := scaleNRGBA(src, dstW, dstH)
	if scaled == nil {
		return 0
	}
	bgR := uint32(bgColorRef & 0xFF)
	bgG := uint32((bgColorRef >> 8) & 0xFF)
	bgB := uint32((bgColorRef >> 16) & 0xFF)

	bi := bitmapInfo{Header: bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(dstW),
		Height:      -int32(dstH),
		Planes:      1,
		BitCount:    32,
		Compression: dibRGB,
	}}
	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIB.Call(0, uintptr(unsafe.Pointer(&bi)), dibRGB, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBmp == 0 || bits == nil {
		return 0
	}
	pix := unsafe.Slice((*byte)(bits), dstW*dstH*4)
	for i := 0; i < dstW*dstH; i++ {
		sr := uint32(scaled.Pix[i*4+0])
		sg := uint32(scaled.Pix[i*4+1])
		sb := uint32(scaled.Pix[i*4+2])
		sa := uint32(scaled.Pix[i*4+3])
		inv := 255 - sa
		pix[i*4+0] = byte((sb*sa + bgB*inv + 127) / 255)
		pix[i*4+1] = byte((sg*sa + bgG*inv + 127) / 255)
		pix[i*4+2] = byte((sr*sa + bgR*inv + 127) / 255)
		pix[i*4+3] = 255
	}
	return hBmp
}

func blitBitmap(hdc, hBmp uintptr, x, y, w, h int) {
	if hBmp == 0 {
		return
	}
	memDC, _, _ := procCreateDC.Call(hdc)
	if memDC == 0 {
		return
	}
	old, _, _ := procSelectObject.Call(memDC, hBmp)
	procBitBlt.Call(hdc, uintptr(x), uintptr(y), uintptr(w), uintptr(h), memDC, 0, 0, srcCopy)
	procSelectObject.Call(memDC, old)
	procDeleteDC.Call(memDC)
}
