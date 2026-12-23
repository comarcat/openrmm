package settings

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"
)

func makeTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNormalizeRemoteLogoPNGAndResize(t *testing.T) {
	raw := makeTestPNG(t, 256, 128, color.NRGBA{R: 30, G: 120, B: 220, A: 200})
	out, sha, w, h, err := NormalizeRemoteLogo(raw)
	if err != nil {
		t.Fatalf("NormalizeRemoteLogo: %v", err)
	}
	if w != 192 || h != 96 {
		t.Fatalf("resized dimensions = %dx%d, want 192x96", w, h)
	}
	sum := sha256.Sum256(out)
	if sha != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha mismatch: got %s", sha)
	}
	dec, format, err := image.Decode(bytes.NewReader(out))
	if err != nil || format != "png" {
		t.Fatalf("re-decoded format=%q err=%v", format, err)
	}
	if dec.Bounds().Dx() != 192 || dec.Bounds().Dy() != 96 {
		t.Fatalf("decoded bounds = %v", dec.Bounds())
	}
	px := color.NRGBAModel.Convert(dec.At(96, 48)).(color.NRGBA)
	if px.R < 28 || px.R > 32 || px.G < 118 || px.G > 122 || px.B < 218 || px.B > 222 || px.A < 198 || px.A > 202 {
		t.Fatalf("unexpected pixel after premultiplied downscale: %+v", px)
	}
}

func TestNormalizeRemoteLogoJPEGReencodedToPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 50, B: 50, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	out, _, w, h, err := NormalizeRemoteLogo(buf.Bytes())
	if err != nil {
		t.Fatalf("NormalizeRemoteLogo JPEG: %v", err)
	}
	if w != 96 || h != 96 {
		t.Fatalf("got %dx%d, want 96x96", w, h)
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "png" {
		t.Fatalf("expected pure png output, got format=%q err=%v", format, err)
	}
}

func TestNormalizeRemoteLogoRejectsUnsafeInputs(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want error
	}{
		{"empty", nil, ErrRemoteLogoEmpty},
		{"too large", make([]byte, MaxRemoteLogoUploadBytes+1), ErrRemoteLogoTooLarge},
		{"svg script", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ErrRemoteLogoInvalidFormat},
		{"html", []byte(`<html><body>hi</body></html>`), ErrRemoteLogoInvalidFormat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, _, err := NormalizeRemoteLogo(tc.raw)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestNormalizeRemoteLogoStripsTrailingPolyglotBytes(t *testing.T) {
	raw := append(makeTestPNG(t, 32, 32, color.NRGBA{R: 10, G: 20, B: 30, A: 255}), []byte("<script>evil()</script>")...)
	out, _, w, h, err := NormalizeRemoteLogo(raw)
	if err != nil {
		t.Fatalf("NormalizeRemoteLogo: %v", err)
	}
	if w != 32 || h != 32 {
		t.Fatalf("got %dx%d, want 32x32", w, h)
	}
	if bytes.Contains(out, []byte("script")) || bytes.Contains(out, []byte("evil")) {
		t.Fatal("re-encoded PNG retained trailing payload bytes")
	}
}

func TestNormalizeWideRemoteLogo(t *testing.T) {
	for _, tc := range []struct{ w, h, wantW, wantH int }{
		{420, 96, 400, 91}, {1600, 80, 400, 20}, {120, 20, 120, 20}, {64, 16, 64, 16}, {64, 256, 24, 96}, {1024, 1024, 96, 96},
	} {
		raw := makeTestPNG(t, tc.w, tc.h, color.NRGBA{A: 255})
		_, _, w, h, err := NormalizeRemoteLogo(raw)
		if err != nil || w != tc.wantW || h != tc.wantH {
			t.Errorf("%dx%d got %dx%d, %v, want %dx%d", tc.w, tc.h, w, h, err, tc.wantW, tc.wantH)
		}
	}
}

// A logo that does not compress (photo-like noise) is stored smaller rather
// than refused, down to a size that always fits the PNG budget.
func TestNormalizeRemoteLogoStepsDownToFit(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 400, 96))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Uint32())
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if buf.Len() > MaxRemoteLogoUploadBytes {
		t.Fatalf("test image is %d bytes, over the upload limit", buf.Len())
	}
	out, _, w, h, err := NormalizeRemoteLogo(buf.Bytes())
	if err != nil {
		t.Fatalf("NormalizeRemoteLogo: %v", err)
	}
	if len(out) > MaxRemoteLogoOutputBytes || w >= 400 || w*h == 0 || w*96 != h*400 {
		t.Fatalf("got %dx%d in %d bytes", w, h, len(out))
	}
}
