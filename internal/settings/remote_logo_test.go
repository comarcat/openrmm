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
	if w != 64 || h != 32 {
		t.Fatalf("resized dimensions = %dx%d, want 64x32", w, h)
	}
	sum := sha256.Sum256(out)
	if sha != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha mismatch: got %s", sha)
	}
	dec, format, err := image.Decode(bytes.NewReader(out))
	if err != nil || format != "png" {
		t.Fatalf("re-decoded format=%q err=%v", format, err)
	}
	if dec.Bounds().Dx() != 64 || dec.Bounds().Dy() != 32 {
		t.Fatalf("decoded bounds = %v", dec.Bounds())
	}
	px := color.NRGBAModel.Convert(dec.At(32, 16)).(color.NRGBA)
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
	if w != 64 || h != 64 {
		t.Fatalf("got %dx%d, want 64x64", w, h)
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
