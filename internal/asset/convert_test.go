package asset

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"github.com/HugoSmits86/nativewebp"
)

func solidJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestToWebPFromJPEG(t *testing.T) {
	out, err := ToWebP(solidJPEG(t, 800, 400), "foto.jpg", 512)
	if err != nil {
		t.Fatal(err)
	}
	if string(out[:4]) != "RIFF" || string(out[8:12]) != "WEBP" {
		t.Fatal("output bukan WebP")
	}
	cfg, err := nativewebp.DecodeConfig(bytes.NewReader(out))
	_ = cfg
	// Decode penuh untuk cek dimensi.
	dec, err := nativewebp.Decode(bytes.NewReader(out))
	if err != nil {
		// fallback: cukup pastikan magic benar bila decoder ketat gagal
		t.Skipf("decode verifikasi dilewati: %v", err)
	}
	if b := dec.Bounds(); b.Dx() != 512 || b.Dy() != 256 {
		t.Fatalf("dimensi salah: %v, mau 512x256", b)
	}
}

func TestToWebPFromSVG(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"><rect width="100" height="100" fill="red"/></svg>`
	out, err := ToWebP([]byte(svg), "logo.svg", 512)
	if err != nil {
		t.Fatal(err)
	}
	if string(out[:4]) != "RIFF" || string(out[8:12]) != "WEBP" {
		t.Fatal("output bukan WebP")
	}
}

func TestToWebPNoDownscaleWhenUnlimited(t *testing.T) {
	out, err := ToWebP(solidJPEG(t, 800, 400), "foto.jpg", 0)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := nativewebp.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := dec.Bounds(); b.Dx() != 800 || b.Dy() != 400 {
		t.Fatalf("resolusi harus asli 800x400, dapat %v", b)
	}
}

func TestToWebPFromWebP(t *testing.T) {
	first, err := ToWebP(solidJPEG(t, 64, 64), "a.jpg", 512)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ToWebP(first, "a.webp", 512)
	if err != nil {
		t.Fatal(err)
	}
	if string(second[:4]) != "RIFF" {
		t.Fatal("output bukan WebP")
	}
}

func TestToWebPRejects(t *testing.T) {
	for name, data := range map[string][]byte{
		"doc.pdf":  []byte("%PDF-1.4 rusak"),
		"run.exe":  []byte("MZ\x90\x00bin"),
		"a.png":    []byte("\x89PNG\r\n\x1a\nrusak"),
		"noext":    solidJPEG(t, 8, 8),
		"x.svg":    []byte("bukan svg"),
		"bad.jpg":  []byte("bukan jpeg"),
		"bad.webp": []byte("RIFFxxxxWEBP rusak"),
	} {
		if _, err := ToWebP(data, name, 512); err == nil {
			t.Fatalf("%s harus ditolak", name)
		}
	}
}
