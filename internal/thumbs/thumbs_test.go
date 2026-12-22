package thumbs_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/kgh852/link/internal/thumbs"
)

var (
	red  = color.RGBA{R: 255, A: 255}
	blue = color.RGBA{B: 255, A: 255}
)

func halves(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.Set(x, y, red)
			} else {
				img.Set(x, y, blue)
			}
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func withOrientation(src []byte, orientation uint16, order binary.ByteOrder) []byte {
	tiff := &bytes.Buffer{}
	if order == binary.BigEndian {
		tiff.WriteString("MM")
	} else {
		tiff.WriteString("II")
	}
	_ = binary.Write(tiff, order, uint16(42))
	_ = binary.Write(tiff, order, uint32(8))
	_ = binary.Write(tiff, order, uint16(1))
	_ = binary.Write(tiff, order, uint16(0x0112))
	_ = binary.Write(tiff, order, uint16(3))
	_ = binary.Write(tiff, order, uint32(1))
	_ = binary.Write(tiff, order, orientation)
	_ = binary.Write(tiff, order, uint16(0))
	_ = binary.Write(tiff, order, uint32(0))
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	segment := []byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	out := append([]byte{}, src[:2]...)
	out = append(out, segment...)
	out = append(out, payload...)
	return append(out, src[2:]...)
}

func decodeThumb(t *testing.T, th thumbs.Thumbnail) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(th.JPEG))
	if err != nil {
		t.Fatalf("thumbnail is not a JPEG: %v", err)
	}
	return img
}

func isRed(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r > 0xC000 && g < 0x4000 && b < 0x4000
}

func TestScalesLongestSideTo480(t *testing.T) {
	th, err := thumbs.Make(encodePNG(t, halves(1000, 500)))
	if err != nil {
		t.Fatal(err)
	}
	img := decodeThumb(t, th)
	if img.Bounds().Dx() != 480 || img.Bounds().Dy() != 240 {
		t.Errorf("thumbnail %v, want 480x240", img.Bounds())
	}
	if th.Width != 1000 || th.Height != 500 {
		t.Errorf("original size %dx%d, want 1000x500", th.Width, th.Height)
	}
}

func TestDoesNotUpscale(t *testing.T) {
	th, err := thumbs.Make(encodePNG(t, halves(100, 50)))
	if err != nil {
		t.Fatal(err)
	}
	if b := decodeThumb(t, th).Bounds(); b.Dx() != 100 || b.Dy() != 50 {
		t.Errorf("thumbnail %v, want 100x50", b)
	}
}

func TestDecodesGIFAndWebP(t *testing.T) {
	var g bytes.Buffer
	if err := gif.Encode(&g, halves(20, 10), nil); err != nil {
		t.Fatal(err)
	}
	webp, _ := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	for name, src := range map[string][]byte{"gif": g.Bytes(), "webp": webp} {
		if _, err := thumbs.Make(src); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func redCorner(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 && y < h/2 {
				img.Set(x, y, red)
			} else {
				img.Set(x, y, blue)
			}
		}
	}
	return img
}

func TestAppliesEveryEXIFOrientation(t *testing.T) {
	src := encodeJPEG(t, redCorner(200, 100))
	landscape := map[string]image.Point{"TL": image.Pt(50, 25), "TR": image.Pt(150, 25), "BL": image.Pt(50, 75), "BR": image.Pt(150, 75)}
	portrait := map[string]image.Point{"TL": image.Pt(25, 50), "TR": image.Pt(75, 50), "BL": image.Pt(25, 150), "BR": image.Pt(75, 150)}
	cases := []struct {
		orientation uint16
		order       binary.ByteOrder
		redCorner   string
	}{
		{1, binary.BigEndian, "TL"},
		{2, binary.LittleEndian, "TR"},
		{3, binary.BigEndian, "BR"},
		{4, binary.LittleEndian, "BL"},
		{5, binary.BigEndian, "TL"},
		{6, binary.LittleEndian, "TR"},
		{6, binary.BigEndian, "TR"},
		{7, binary.BigEndian, "BR"},
		{8, binary.LittleEndian, "BL"},
	}
	for _, tc := range cases {
		th, err := thumbs.Make(withOrientation(src, tc.orientation, tc.order))
		if err != nil {
			t.Fatalf("orientation %d: %v", tc.orientation, err)
		}
		img := decodeThumb(t, th)
		corners, w, h := landscape, 200, 100
		if tc.orientation >= 5 {
			corners, w, h = portrait, 100, 200
		}
		if th.Width != w || th.Height != h || img.Bounds().Dx() != w || img.Bounds().Dy() != h {
			t.Errorf("orientation %d: size %dx%d thumb %v, want %dx%d", tc.orientation, th.Width, th.Height, img.Bounds(), w, h)
			continue
		}
		for name, p := range corners {
			if got := isRed(img.At(p.X, p.Y)); got != (name == tc.redCorner) {
				t.Errorf("orientation %d %v: corner %s red=%v, want the red corner at %s", tc.orientation, tc.order, name, got, tc.redCorner)
			}
		}
	}
}

func TestRefusesImagesOverThePixelLimitWithoutDecoding(t *testing.T) {
	header := encodePNG(t, image.NewGray(image.Rect(0, 0, 1, 1)))
	binary.BigEndian.PutUint32(header[16:], 60000)
	binary.BigEndian.PutUint32(header[20:], 60000)
	binary.BigEndian.PutUint32(header[29:], crc32.ChecksumIEEE(header[12:29]))

	_, err := thumbs.Make(header)

	if !errors.Is(err, thumbs.ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
}

func TestRejectsNonImages(t *testing.T) {
	if _, err := thumbs.Make([]byte("%PDF-1.7 not an image")); err == nil {
		t.Error("PDF accepted")
	}
}

func TestBrokenEXIFIsIgnored(t *testing.T) {
	src := encodeJPEG(t, halves(40, 20))
	broken := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x08}, append([]byte("Exif\x00\x00"), src[2:]...)...)
	th, err := thumbs.Make(broken)
	if err != nil {
		t.Fatal(err)
	}
	if th.Width != 40 || th.Height != 20 {
		t.Errorf("size %dx%d", th.Width, th.Height)
	}
}

func TestMalformedSegmentLengthsDoNotPanic(t *testing.T) {
	for _, size := range []byte{0, 1} {
		src := []byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, size, 'E', 'x', 'i', 'f', 0, 0}
		if got := thumbs.OrientationOf(src); got != 1 {
			t.Errorf("segment length %d: orientation %d, want 1", size, got)
		}
	}
}
