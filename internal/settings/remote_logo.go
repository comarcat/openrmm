package settings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"

	"github.com/p1ngu/rmm/internal/models"
	"github.com/p1ngu/rmm/internal/store"
)

const (
	// MaxRemoteLogoUploadBytes caps the raw uploaded image file size (512 KiB).
	MaxRemoteLogoUploadBytes = 512 << 10
	// MaxRemoteLogoInputDim caps width/height before pixel allocation (decompression-bomb defense).
	MaxRemoteLogoInputDim = 2048
	// MaxRemoteLogoInputPixels caps total decoded pixel count (4 MP).
	MaxRemoteLogoInputPixels = 4 * 1024 * 1024
	// MaxRemoteLogoOutputBytes caps the normalized PNG payload size (32 KiB).
	MaxRemoteLogoOutputBytes = 32 << 10
)

var (
	ErrRemoteLogoEmpty             = errors.New("logo image is empty")
	ErrRemoteLogoTooLarge          = errors.New("logo image exceeds the 512 KB limit")
	ErrRemoteLogoInvalidFormat     = errors.New("unsupported logo format: upload a PNG or JPEG image")
	ErrRemoteLogoInvalidDimensions = errors.New("logo image dimensions exceed the 2048x2048 limit")
	ErrRemoteLogoOutputTooLarge    = errors.New("normalized logo PNG exceeds the 32 KB limit")
)

// NormalizeRemoteLogo validates raw uploaded image bytes (PNG or JPEG only),
// checks image dimensions before pixel allocation to defend against
// decompression bombs, preserves the aspect ratio of icons and wide logos,
// and re-encodes as pure PNG to strip metadata/chunks/polyglots.
func NormalizeRemoteLogo(raw []byte) (pngBytes []byte, shaHex string, width, height int, err error) {
	if len(raw) == 0 {
		return nil, "", 0, 0, ErrRemoteLogoEmpty
	}
	if len(raw) > MaxRemoteLogoUploadBytes {
		return nil, "", 0, 0, ErrRemoteLogoTooLarge
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, ErrRemoteLogoInvalidFormat
	}
	if format != "png" && format != "jpeg" {
		return nil, "", 0, 0, ErrRemoteLogoInvalidFormat
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxRemoteLogoInputDim || cfg.Height > MaxRemoteLogoInputDim ||
		int64(cfg.Width)*int64(cfg.Height) > MaxRemoteLogoInputPixels {
		return nil, "", 0, 0, ErrRemoteLogoInvalidDimensions
	}

	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", 0, 0, ErrRemoteLogoInvalidFormat
	}

	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	if srcW <= 0 || srcH <= 0 || srcW > MaxRemoteLogoInputDim || srcH > MaxRemoteLogoInputDim {
		return nil, "", 0, 0, ErrRemoteLogoInvalidDimensions
	}

	// Twice the header box first, for high-DPI screens, then smaller until
	// the PNG fits the budget (a photo-like logo). The last step always fits:
	// 150x36 RGBA is 21,600 bytes even uncompressed.
	for _, scale := range []float64{models.RemoteLogoStoreScale, 1.5, 1, 0.75} {
		outW, outH := remoteLogoSize(srcW, srcH, scale)
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestCompression}
		if err := enc.Encode(&buf, resizeNRGBA(src, outW, outH)); err != nil {
			return nil, "", 0, 0, fmt.Errorf("encode normalized logo png: %w", err)
		}
		if buf.Len() <= MaxRemoteLogoOutputBytes {
			pngBytes, width, height = buf.Bytes(), outW, outH
			break
		}
	}
	if pngBytes == nil {
		return nil, "", 0, 0, ErrRemoteLogoOutputTooLarge
	}
	sum := sha256.Sum256(pngBytes)
	return pngBytes, hex.EncodeToString(sum[:]), width, height, nil
}

// remoteLogoSize fits (w, h) in scale times the header box, keeping the aspect
// ratio and never enlarging a small upload.
func remoteLogoSize(w, h int, scale float64) (int, int) {
	fit := min(models.RemoteLogoHeaderWidth*scale/float64(w), models.RemoteLogoHeaderHeight*scale/float64(h))
	fit = min(1.0, fit)
	return max(1, int(math.Round(float64(w)*fit))), max(1, int(math.Round(float64(h)*fit)))
}

// resizeNRGBA copies or area-averages src into a clean NRGBA image of size
// (outW, outH). Premultiplied alpha accumulation prevents dark fringing on
// anti-aliased transparent logo edges.
func resizeNRGBA(src image.Image, outW, outH int) *image.NRGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	if srcW == outW && srcH == outH {
		for y := 0; y < outH; y++ {
			for x := 0; x < outW; x++ {
				dst.SetNRGBA(x, y, color.NRGBAModel.Convert(src.At(sb.Min.X+x, sb.Min.Y+y)).(color.NRGBA))
			}
		}
		return dst
	}

	rgba64Src, hasFastRGBA64 := src.(image.RGBA64Image)
	scaleX := float64(srcW) / float64(outW)
	scaleY := float64(srcH) / float64(outH)
	for dy := 0; dy < outH; dy++ {
		sy0 := float64(dy) * scaleY
		sy1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(sy0))
		iy1 := int(math.Ceil(sy1))
		if iy1 > srcH {
			iy1 = srcH
		}
		for dx := 0; dx < outW; dx++ {
			sx0 := float64(dx) * scaleX
			sx1 := float64(dx+1) * scaleX
			ix0 := int(math.Floor(sx0))
			ix1 := int(math.Ceil(sx1))
			if ix1 > srcW {
				ix1 = srcW
			}
			var rSum, gSum, bSum, aSum, wSum float64
			for sy := iy0; sy < iy1; sy++ {
				wy := math.Min(float64(sy+1), sy1) - math.Max(float64(sy), sy0)
				if wy <= 0 {
					continue
				}
				for sx := ix0; sx < ix1; sx++ {
					wx := math.Min(float64(sx+1), sx1) - math.Max(float64(sx), sx0)
					if wx <= 0 {
						continue
					}
					w := wx * wy
					// RGBA()/RGBA64At() return 16-bit alpha-premultiplied channels.
					var r, g, b, a uint32
					if hasFastRGBA64 {
						c := rgba64Src.RGBA64At(sb.Min.X+sx, sb.Min.Y+sy)
						r, g, b, a = uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
					} else {
						r, g, b, a = src.At(sb.Min.X+sx, sb.Min.Y+sy).RGBA()
					}
					rSum += float64(r) * w
					gSum += float64(g) * w
					bSum += float64(b) * w
					aSum += float64(a) * w
					wSum += w
				}
			}
			if wSum <= 0 || aSum <= 0 {
				dst.SetNRGBA(dx, dy, color.NRGBA{})
				continue
			}
			aAvg := aSum / wSum
			a8 := clampU8(aAvg / 257.0)
			if a8 == 0 {
				dst.SetNRGBA(dx, dy, color.NRGBA{})
				continue
			}
			// Un-premultiply back to straight NRGBA.
			r8 := clampU8((rSum / aSum) * 255.0)
			g8 := clampU8((gSum / aSum) * 255.0)
			b8 := clampU8((bSum / aSum) * 255.0)
			dst.SetNRGBA(dx, dy, color.NRGBA{R: r8, G: g8, B: b8, A: a8})
		}
	}
	return dst
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// SaveRemoteLogo validates, normalizes, and persists the custom remote session
// chat logo atomically in app_settings.
func SaveRemoteLogo(ctx context.Context, st *store.Store, raw []byte) (shaHex string, width, height, sizeBytes int, err error) {
	pngBytes, shaHex, width, height, err := NormalizeRemoteLogo(raw)
	if err != nil {
		return "", 0, 0, 0, err
	}
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	if err := st.UpsertAppSettings(ctx, []store.AppSetting{
		{Key: KeyRemoteChatLogoPNG, Value: b64, IsSecret: false},
		{Key: KeyRemoteChatLogoSHA256, Value: shaHex, IsSecret: false},
	}); err != nil {
		return "", 0, 0, 0, err
	}
	return shaHex, width, height, len(pngBytes), nil
}

// DeleteRemoteLogo clears the custom remote session chat logo, restoring the
// default OpenRMM branding.
func DeleteRemoteLogo(ctx context.Context, st *store.Store) error {
	return st.DeleteAppSettings(ctx, KeyRemoteChatLogoPNG, KeyRemoteChatLogoSHA256)
}

// LoadRemoteLogo returns the stored normalized PNG bytes and SHA-256 hex digest,
// or (nil, "", nil) when no valid custom logo is configured.
func LoadRemoteLogo(ctx context.Context, st *store.Store) ([]byte, string, error) {
	rows, err := st.ListAppSettings(ctx)
	if err != nil {
		return nil, "", err
	}
	pngRow, okPNG := rows[KeyRemoteChatLogoPNG]
	shaRow, okSHA := rows[KeyRemoteChatLogoSHA256]
	if !okPNG || !okSHA || pngRow.Value == "" || shaRow.Value == "" {
		return nil, "", nil
	}
	pngBytes, err := base64.StdEncoding.DecodeString(pngRow.Value)
	if err != nil || len(pngBytes) == 0 || len(pngBytes) > MaxRemoteLogoOutputBytes {
		return nil, "", nil
	}
	sum := sha256.Sum256(pngBytes)
	if hex.EncodeToString(sum[:]) != shaRow.Value {
		return nil, "", nil
	}
	return pngBytes, shaRow.Value, nil
}
