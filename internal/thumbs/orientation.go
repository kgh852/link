package thumbs

import (
	"bytes"
	"encoding/binary"
	"image"
)

type orientation uint16

const (
	exifOrientationTag = 0x0112
	exifShort          = 3
)

func (o orientation) swapsAxes() bool {
	return o >= 5 && o <= 8
}

func orient(src *image.RGBA, o orientation) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o.swapsAxes() {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			dx, dy := target(o, x, y, w, h)
			dst.SetRGBA(dx, dy, src.RGBAAt(x, y))
		}
	}
	return dst
}

func target(o orientation, x, y, w, h int) (int, int) {
	switch o {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return h - 1 - y, x
	case 7:
		return h - 1 - y, w - 1 - x
	default:
		return y, w - 1 - x
	}
}

func orientationOf(src []byte) orientation {
	tiff := exifPayload(src)
	if tiff == nil {
		return 1
	}
	return orientationIn(tiff)
}

func exifPayload(src []byte) []byte {
	if len(src) < 4 || src[0] != 0xFF || src[1] != 0xD8 {
		return nil
	}
	for i := 2; i+4 <= len(src) && src[i] == 0xFF; {
		marker := src[i+1]
		size := int(binary.BigEndian.Uint16(src[i+2:]))
		end := i + 2 + size
		if marker == 0xDA || size < 2 || end > len(src) {
			return nil
		}
		body := src[i+4 : end]
		if marker == 0xE1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) {
			return body[6:]
		}
		i = end
	}
	return nil
}

func orientationIn(tiff []byte) orientation {
	if len(tiff) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	count := int(order.Uint16(tiff[ifd:]))
	for i := range count {
		entry := ifd + 2 + i*12
		if entry+12 > len(tiff) {
			return 1
		}
		if order.Uint16(tiff[entry:]) == exifOrientationTag && order.Uint16(tiff[entry+2:]) == exifShort {
			return orientation(order.Uint16(tiff[entry+8:]))
		}
	}
	return 1
}
