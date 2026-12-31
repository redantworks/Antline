package asset

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"strings"

	"github.com/HugoSmits86/nativewebp"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"

	"github.com/redantworks/antline/internal/domain"
)

// ToWebP converts jpg/webp/svg to WebP (longest side at most maxDim px).
// SVG is rasterized first; large images are downscaled keeping aspect ratio.
func ToWebP(data []byte, filename string, maxDim int) ([]byte, error) {
	img, err := decode(data, filename)
	if err != nil {
		return nil, err
	}
	img = fit(img, maxDim)

	var out bytes.Buffer
	if err := nativewebp.Encode(&out, img, &nativewebp.Options{
		CompressionLevel: nativewebp.DefaultCompression,
	}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func decode(data []byte, filename string) (image.Image, error) {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".jpg") || strings.HasSuffix(lower, ".jpeg"):
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%w: corrupt jpeg", domain.ErrUnsupportedMedia)
		}
		return img, nil
	case strings.HasSuffix(lower, ".webp"):
		img, err := webp.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%w: corrupt webp", domain.ErrUnsupportedMedia)
		}
		return img, nil
	case strings.HasSuffix(lower, ".svg"):
		if len(data) > domain.MaxSVGBytes {
			return nil, domain.ErrAssetTooLarge
		}
		return rasterizeSVG(data)
	default:
		return nil, domain.ErrUnsupportedMedia
	}
}

// rasterizeSVG renders an SVG to RGBA (capped at 1024 px); the caller's fit
// handles the final downscale to maxDim.
func rasterizeSVG(data []byte) (image.Image, error) {
	trimmed := bytes.TrimSpace(data)
	if !bytes.HasPrefix(trimmed, []byte("<")) {
		return nil, fmt.Errorf("%w: not an svg", domain.ErrUnsupportedMedia)
	}
	icon, err := oksvg.ReadIconStream(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: corrupt svg", domain.ErrUnsupportedMedia)
	}
	w, h := icon.ViewBox.W, icon.ViewBox.H
	if w <= 0 || h <= 0 {
		w, h = 512, 512
	}
	scale := 1.0
	if m := max(w, h); m > 1024 {
		scale = 1024 / m
	}
	w, h = w*scale, h*scale
	icon.SetTarget(0, 0, w, h)

	rgba := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	scanner := rasterx.NewScannerGV(int(w), int(h), rgba, rgba.Bounds())
	raster := rasterx.NewDasher(int(w), int(h), scanner)
	icon.Draw(raster, 1)
	return rgba, nil
}

// fit shrinks the image if its longest side exceeds maxDim.
// maxDim <= 0 means no limit: the image is returned unchanged.
func fit(img image.Image, maxDim int) image.Image {
	if maxDim <= 0 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	m := max(w, h)
	if m <= maxDim || m <= 0 {
		return img
	}
	scale := float64(maxDim) / float64(m)
	nw, nh := int(float64(w)*scale), int(float64(h)*scale)
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}
