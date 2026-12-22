package thumbs

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxSide   = 480
	maxPixels = 25_000_000
	quality   = 80
)

var ErrTooLarge = errors.New("image has too many pixels for a thumbnail")

type Thumbnail struct {
	JPEG   []byte
	Width  int
	Height int
}

func Make(src []byte) (Thumbnail, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return Thumbnail{}, fmt.Errorf("read image header: %w", err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return Thumbnail{}, ErrTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return Thumbnail{}, fmt.Errorf("decode image: %w", err)
	}
	o := orientationOf(src)
	small := orient(scale(img, o.swapsAxes()), o)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, small, &jpeg.Options{Quality: quality}); err != nil {
		return Thumbnail{}, fmt.Errorf("encode thumbnail: %w", err)
	}
	w, h := cfg.Width, cfg.Height
	if o.swapsAxes() {
		w, h = h, w
	}
	return Thumbnail{JPEG: out.Bytes(), Width: w, Height: h}, nil
}

func scale(img image.Image, swapped bool) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if swapped {
		h, w = fit(h, w)
	} else {
		w, h = fit(w, h)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}

func fit(w, h int) (int, int) {
	longest := max(w, h)
	if longest <= maxSide {
		return w, h
	}
	return max(1, w*maxSide/longest), max(1, h*maxSide/longest)
}
