package app

import (
	"bytes"
	"encoding/binary"
	"image"
	"io"
	"os"
	"strings"
	"time"
)

// exifMeta holds parsed orientation (1-8) and original capture timestamp.
type exifMeta struct {
	Orientation int
	Taken       time.Time
}

// parseEXIF reads JPEG APP1 EXIF metadata (Orientation and DateTimeOriginal)
// from an in-memory byte slice without external dependencies.
func parseEXIF(data []byte) exifMeta {
	// JPEG starts with SOI (0xFF, 0xD8).
	if len(data) < 12 || data[0] != 0xFF || data[1] != 0xD8 {
		return exifMeta{}
	}
	offset := 2
	for offset+4 <= len(data) {
		if data[offset] != 0xFF {
			break
		}
		// Skip fill 0xFF bytes.
		for offset < len(data) && data[offset] == 0xFF {
			offset++
		}
		if offset >= len(data) {
			break
		}
		marker := data[offset]
		offset++
		// SOS (0xDA) or EOI (0xD9): image data starts, no more metadata.
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		// Standalone markers without length.
		if marker >= 0xD0 && marker <= 0xD7 || marker == 0x01 {
			continue
		}
		if offset+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[offset : offset+2]))
		if segLen < 2 || offset+segLen > len(data) {
			break
		}
		payload := data[offset+2 : offset+segLen]
		if marker == 0xE1 && len(payload) > 6 && bytes.Equal(payload[:6], []byte("Exif\x00\x00")) {
			return parseTIFF(payload[6:])
		}
		offset += segLen
	}
	return exifMeta{}
}

// readEXIFFile reads only the first 64 KB of a local image file to extract EXIF metadata.
func readEXIFFile(path string) exifMeta {
	f, err := os.Open(path)
	if err != nil {
		return exifMeta{}
	}
	defer f.Close()
	buf := make([]byte, 64*1024)
	n, _ := io.ReadFull(f, buf)
	if n < 12 {
		return exifMeta{}
	}
	return parseEXIF(buf[:n])
}

func parseTIFF(tiff []byte) exifMeta {
	if len(tiff) < 8 {
		return exifMeta{}
	}
	var order binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		order = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		order = binary.BigEndian
	default:
		return exifMeta{}
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return exifMeta{}
	}
	ifd0 := int(order.Uint32(tiff[4:8]))
	var meta exifMeta
	var exifIFD int
	var fallbackDate time.Time
	walkIFD(tiff, order, ifd0, func(tag, typ uint16, count uint32, valBytes []byte) {
		switch tag {
		case 0x0112: // Orientation
			if typ == 3 && count >= 1 && len(valBytes) >= 2 {
				meta.Orientation = int(order.Uint16(valBytes[:2]))
			}
		case 0x0132: // DateTime
			if t := parseEXIFTime(valBytes); !t.IsZero() && fallbackDate.IsZero() {
				fallbackDate = t
			}
		case 0x8769: // ExifIFDPointer
			if typ == 4 && count >= 1 && len(valBytes) >= 4 {
				exifIFD = int(order.Uint32(valBytes[:4]))
			}
		}
	})
	if exifIFD > 0 {
		walkIFD(tiff, order, exifIFD, func(tag, typ uint16, count uint32, valBytes []byte) {
			switch tag {
			case 0x9003: // DateTimeOriginal
				if t := parseEXIFTime(valBytes); !t.IsZero() {
					meta.Taken = t
				}
			case 0x9004: // DateTimeDigitized
				if t := parseEXIFTime(valBytes); !t.IsZero() && meta.Taken.IsZero() {
					meta.Taken = t
				}
			}
		})
	}
	if meta.Taken.IsZero() {
		meta.Taken = fallbackDate
	}
	return meta
}

func walkIFD(tiff []byte, order binary.ByteOrder, offset int, visit func(tag, typ uint16, count uint32, valBytes []byte)) {
	if offset < 8 || offset+2 > len(tiff) {
		return
	}
	entries := int(order.Uint16(tiff[offset : offset+2]))
	if entries <= 0 || entries > 256 {
		return
	}
	pos := offset + 2
	for i := 0; i < entries; i++ {
		if pos+12 > len(tiff) {
			break
		}
		tag := order.Uint16(tiff[pos : pos+2])
		typ := order.Uint16(tiff[pos+2 : pos+4])
		count := order.Uint32(tiff[pos+4 : pos+8])
		size := exifTypeSize(typ) * int(count)
		var valBytes []byte
		if size > 0 && size <= 4 {
			valBytes = tiff[pos+8 : pos+8+size]
		} else if size > 4 && size <= 1024 {
			valOff := int(order.Uint32(tiff[pos+8 : pos+12]))
			if valOff >= 8 && valOff+size <= len(tiff) {
				valBytes = tiff[valOff : valOff+size]
			}
		}
		if len(valBytes) > 0 {
			visit(tag, typ, count, valBytes)
		}
		pos += 12
	}
}

func exifTypeSize(typ uint16) int {
	switch typ {
	case 1, 2, 6, 7:
		return 1
	case 3, 8:
		return 2
	case 4, 9, 11:
		return 4
	case 5, 10, 12:
		return 8
	default:
		return 0
	}
}

func parseEXIFTime(raw []byte) time.Time {
	s := strings.TrimSpace(strings.TrimRight(string(raw), "\x00"))
	if len(s) < 19 || strings.HasPrefix(s, "0000") {
		return time.Time{}
	}
	t, err := time.ParseInLocation("2006:01:02 15:04:05", s[:19], time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

// applyOrientation transforms an RGBA image according to EXIF Orientation (1..8).
func applyOrientation(src *image.RGBA, orientation int) *image.RGBA {
	if src == nil || orientation <= 1 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	var dst *image.RGBA
	switch orientation {
	case 2: // Flip horizontal
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride:]
			dstRow := dst.Pix[y*dst.Stride:]
			for x := 0; x < w; x++ {
				so := x * 4
				do := (w - 1 - x) * 4
				copy(dstRow[do:do+4], srcRow[so:so+4])
			}
		}
	case 3: // Rotate 180
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride:]
			dstRow := dst.Pix[(h-1-y)*dst.Stride:]
			for x := 0; x < w; x++ {
				so := x * 4
				do := (w - 1 - x) * 4
				copy(dstRow[do:do+4], srcRow[so:so+4])
			}
		}
	case 4: // Flip vertical
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			copy(dst.Pix[(h-1-y)*dst.Stride:(h-y)*dst.Stride], src.Pix[y*src.Stride:y*src.Stride+w*4])
		}
	case 5: // Transpose (flip horizontal + rotate 270 CW)
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride:]
			for x := 0; x < w; x++ {
				so := x * 4
				do := x*dst.Stride + y*4
				copy(dst.Pix[do:do+4], srcRow[so:so+4])
			}
		}
	case 6: // Rotate 90 CW
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride:]
			dx := (h - 1 - y) * 4
			for x := 0; x < w; x++ {
				so := x * 4
				do := x*dst.Stride + dx
				copy(dst.Pix[do:do+4], srcRow[so:so+4])
			}
		}
	case 7: // Transverse (flip horizontal + rotate 90 CW)
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride:]
			dx := (h - 1 - y) * 4
			for x := 0; x < w; x++ {
				so := x * 4
				do := (w-1-x)*dst.Stride + dx
				copy(dst.Pix[do:do+4], srcRow[so:so+4])
			}
		}
	case 8: // Rotate 270 CW (90 CCW)
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			srcRow := src.Pix[y*src.Stride:]
			dx := y * 4
			for x := 0; x < w; x++ {
				so := x * 4
				do := (w-1-x)*dst.Stride + dx
				copy(dst.Pix[do:do+4], srcRow[so:so+4])
			}
		}
	default:
		return src
	}
	return dst
}
