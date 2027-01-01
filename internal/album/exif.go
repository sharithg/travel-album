package album

import (
	"bytes"
	"encoding/binary"
	"time"
)

// Exif is what we read from a JPEG or HEIC file. Zero fields were absent or unreadable.
type Exif struct {
	TakenAt  *time.Time // DateTimeOriginal, camera wall-clock held as UTC
	Lat, Lng *float64
	// Orientation is how the stored pixels are turned, 1 to 8; 0 = not said.
	Orientation int
}

const (
	tagOrient   = 0x0112
	typeShort   = 3
	tagExifIFD  = 0x8769
	tagGPSIFD   = 0x8825
	tagDateOrig = 0x9003
	typeASCII   = 2
	typeLong    = 4
	typeRat     = 5
)

// ReadExif extracts the capture time and position. Malformed or truncated input
// yields whatever could be read safely, never an error or panic.
func ReadExif(b []byte) Exif {
	if len(b) >= 12 && string(b[4:8]) == "ftyp" {
		return readHEIF(b)
	}
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return Exif{}
	}
	for i := 2; i+4 <= len(b); {
		if b[i] != 0xFF {
			break
		}
		marker := b[i+1]
		if marker == 0xFF { // fill byte
			i++
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // image data: no more metadata
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		seg := b[i+4 : i+2+n]
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return readTIFF(seg[6:])
		}
		i += 2 + n
	}
	return Exif{}
}

type ifdEntry struct {
	typ  uint16
	data []byte // the value bytes, already bounds checked
}

type tiff struct {
	b     []byte
	order binary.ByteOrder
}

func (t tiff) ifd(off uint32) map[uint16]ifdEntry {
	out := map[uint16]ifdEntry{}
	o := uint64(off)
	if o < 8 || o+2 > uint64(len(t.b)) {
		return out
	}
	n := int(t.order.Uint16(t.b[o:]))
	for i := range min(n, 512) {
		e := o + 2 + uint64(i)*12
		if e+12 > uint64(len(t.b)) {
			break
		}
		tag, typ := t.order.Uint16(t.b[e:]), t.order.Uint16(t.b[e+2:])
		count := uint64(t.order.Uint32(t.b[e+4:]))
		size := map[uint16]uint64{typeASCII: 1, 3: 2, typeLong: 4, typeRat: 8}[typ]
		if size == 0 || count > uint64(len(t.b)) {
			continue
		}
		total, start := size*count, e+8
		if total > 4 {
			start = uint64(t.order.Uint32(t.b[e+8:]))
		}
		if start+total > uint64(len(t.b)) {
			continue
		}
		out[tag] = ifdEntry{typ, t.b[start : start+total]}
	}
	return out
}

func (t tiff) pointer(m map[uint16]ifdEntry, tag uint16) map[uint16]ifdEntry {
	e, ok := m[tag]
	if !ok || e.typ != typeLong || len(e.data) < 4 {
		return nil
	}
	return t.ifd(t.order.Uint32(e.data))
}

// degrees converts three rationals (degrees, minutes, seconds).
func (t tiff) degrees(e, ref ifdEntry, neg byte, limit float64) *float64 {
	if e.typ != typeRat || len(e.data) < 24 || len(ref.data) < 1 {
		return nil
	}
	v, scale := 0.0, 1.0
	for i := range 3 {
		num := t.order.Uint32(e.data[i*8:])
		den := t.order.Uint32(e.data[i*8+4:])
		if den == 0 {
			return nil
		}
		v += float64(num) / float64(den) / scale
		scale *= 60
	}
	if v > limit {
		return nil
	}
	if ref.data[0] == neg {
		v = -v
	}
	return &v
}

func readTIFF(b []byte) Exif {
	if len(b) < 8 {
		return Exif{}
	}
	t := tiff{b: b}
	switch string(b[:2]) {
	case "II":
		t.order = binary.LittleEndian
	case "MM":
		t.order = binary.BigEndian
	default:
		return Exif{}
	}
	if t.order.Uint16(b[2:]) != 42 {
		return Exif{}
	}
	root := t.ifd(t.order.Uint32(b[4:]))
	var out Exif
	if e, ok := root[tagOrient]; ok && e.typ == typeShort && len(e.data) >= 2 {
		if o := int(t.order.Uint16(e.data)); o >= 1 && o <= 8 {
			out.Orientation = o
		}
	}
	if e, ok := t.pointer(root, tagExifIFD)[tagDateOrig]; ok && e.typ == typeASCII && len(e.data) >= 19 {
		if v, err := time.Parse("2006:01:02 15:04:05", string(e.data[:19])); err == nil && v.Year() > 1 {
			out.TakenAt = &v
		}
	}
	gps := t.pointer(root, tagGPSIFD)
	lat := t.degrees(gps[2], gps[1], 'S', 90)
	lng := t.degrees(gps[4], gps[3], 'W', 180)
	if _, _, ok := Position(lat, lng); ok {
		out.Lat, out.Lng = lat, lng
	}
	return out
}
