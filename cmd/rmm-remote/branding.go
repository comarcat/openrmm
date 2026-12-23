package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"time"

	"github.com/p1ngu/rmm/internal/models"
)

const (
	// sessionBannerText is shown in the subtle top-center dark pill on the
	// endpoint screen while a desktop session is active.
	sessionBannerText = "Remote session active"
	// sessionEndText is the pill's button in a session the user approved.
	sessionEndText = "End session"

	maxCustomLogoBytes = 32 << 10
	chatLogoMaxW       = models.RemoteLogoHeaderWidth
	chatLogoMaxH       = models.RemoteLogoHeaderHeight
)

// decodeCustomLogo validates and decodes a base64-encoded normalized PNG logo
// supplied by the agent. Invalid or oversized payloads return (nil, nil) so
// callers cleanly fall back to the default OpenRMM branding.
func decodeCustomLogo(b64 string) ([]byte, *image.NRGBA) {
	if b64 == "" {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 || len(raw) > maxCustomLogoBytes {
		return nil, nil
	}
	// Up to twice the header box (the server stores logos for high-DPI
	// screens); logos saved by earlier builds are smaller.
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > models.RemoteLogoMaxWidth || cfg.Height > models.RemoteLogoMaxHeight {
		return nil, nil
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil
	}
	b := img.Bounds()
	n := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(n, n.Bounds(), img, b.Min, draw.Src)
	return raw, n
}

// chatTechLabel returns the technician's display name for chat lines
// ("Technician" when technician-name display is disabled or unavailable).
func chatTechLabel(techName string) string {
	clean := models.CleanRemoteDisplayName(techName)
	if clean == "" {
		return "Technician"
	}
	return clean
}

// chatWindowTitle is the chat window's title (the taskbar's and Alt+Tab's
// name for it). A company that set a logo or a name gets no OpenRMM prefix;
// its name, when set, takes the prefix's place.
func chatWindowTitle(techName, company string, hasCustomLogo bool) string {
	clean := models.CleanRemoteDisplayName(techName)
	target := "technician"
	if clean != "" {
		target = clean
	}
	return brandTitlePrefix(company, hasCustomLogo) + "Chat with " + target
}

func approvalDialogTitle(company string, hasCustomLogo bool) string {
	return brandTitlePrefix(company, hasCustomLogo) + "Remote access request"
}

func brandTitlePrefix(company string, hasCustomLogo bool) string {
	if company = models.CleanRemoteDisplayName(company); company != "" {
		return company + " — "
	}
	if hasCustomLogo {
		return ""
	}
	return chatFallbackName + " — "
}

// The chat and the approval window share one header. The company logo sits at
// its left, up to chatLogoMaxW x chatLogoMaxH; the company name, when set, to
// the logo's right, over a line saying what the window is (headerTag). With a
// logo and no name, that line moves to the header's right edge, and with
// neither, the OpenRMM mark and name take the logo's place.
const (
	brandHeaderH  = 64 // fits the logo with 8 px above and below
	brandGap      = 12 // between the logo and the name
	brandNameGap  = 2  // between the name and the line under it
	brandMarkSize = 32 // the OpenRMM mark, at its native size
)

// approvalHeaderTag says what the approval window is, at the right of its
// header, as the chat's says "Remote support" (chatHeaderTag).
const approvalHeaderTag = "Remote access request"

func approvalMessage(requesterName string) string {
	clean := models.CleanRemoteDisplayName(requesterName)
	if clean == "" {
		return "A technician is requesting remote desktop access to this computer."
	}
	return clean + " is requesting remote desktop access to this computer."
}

func formatCountdown(rem time.Duration) string {
	if rem < 0 {
		rem = 0
	}
	total := int(math.Ceil(rem.Seconds()))
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// chatLogoSize is the size the chat window header draws a logo at: as tall as
// maxH, keeping its aspect ratio, and never wider than maxW, so a wide
// wordmark reads as well as a square icon. 0, 0 for a missing image.
func chatLogoSize(img *image.NRGBA, maxW, maxH int) (int, int) {
	if img == nil || maxW <= 0 || maxH <= 0 {
		return 0, 0
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	scale := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	fw := max(1, int(math.Round(float64(w)*scale)))
	fh := max(1, int(math.Round(float64(h)*scale)))
	return fw, fh
}

// scaleNRGBA scales src to fit centered inside a dstW x dstH transparent canvas
// preserving aspect ratio (bilinear interpolation with premultiplied alpha).
func scaleNRGBA(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return nil
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}
	// Preserve aspect ratio within dstW x dstH.
	scale := math.Min(float64(dstW)/float64(sw), float64(dstH)/float64(sh))
	fw := int(math.Round(float64(sw) * scale))
	fh := int(math.Round(float64(sh) * scale))
	if fw < 1 {
		fw = 1
	}
	if fh < 1 {
		fh = 1
	}
	ox := (dstW - fw) / 2
	oy := (dstH - fh) / 2

	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < fh; y++ {
		sy := (float64(y)+0.5)*float64(sh)/float64(fh) - 0.5
		if sy < 0 {
			sy = 0
		}
		if sy > float64(sh-1) {
			sy = float64(sh - 1)
		}
		y0 := int(math.Floor(sy))
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		fy := sy - float64(y0)
		for x := 0; x < fw; x++ {
			sx := (float64(x)+0.5)*float64(sw)/float64(fw) - 0.5
			if sx < 0 {
				sx = 0
			}
			if sx > float64(sw-1) {
				sx = float64(sw - 1)
			}
			x0 := int(math.Floor(sx))
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			fx := sx - float64(x0)

			c00 := src.NRGBAAt(x0, y0)
			c10 := src.NRGBAAt(x1, y0)
			c01 := src.NRGBAAt(x0, y1)
			c11 := src.NRGBAAt(x1, y1)

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			aSum := w00*float64(c00.A) + w10*float64(c10.A) + w01*float64(c01.A) + w11*float64(c11.A)
			if aSum <= 0.5 {
				continue
			}
			rSum := w00*float64(c00.R)*float64(c00.A) + w10*float64(c10.R)*float64(c10.A) + w01*float64(c01.R)*float64(c01.A) + w11*float64(c11.R)*float64(c11.A)
			gSum := w00*float64(c00.G)*float64(c00.A) + w10*float64(c10.G)*float64(c10.A) + w01*float64(c01.G)*float64(c01.A) + w11*float64(c11.G)*float64(c11.A)
			bSum := w00*float64(c00.B)*float64(c00.A) + w10*float64(c10.B)*float64(c10.A) + w01*float64(c01.B)*float64(c01.A) + w11*float64(c11.B)*float64(c11.A)

			dst.SetNRGBA(ox+x, oy+y, color.NRGBA{
				R: clampByte(rSum / aSum),
				G: clampByte(gSum / aSum),
				B: clampByte(bSum / aSum),
				A: clampByte(aSum),
			})
		}
	}
	return dst
}

func clampByte(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}
