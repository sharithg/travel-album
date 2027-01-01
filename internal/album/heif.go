package album

import "encoding/binary"

// A HEIC file keeps its Exif data as an item of the meta box: iinf says which
// item it is and iloc where its bytes are.

// readHEIF reads the Exif item of a HEIF container. It gives no orientation:
// the container's own rotation, which the decoder applies, is the one that
// counts, and cameras repeat it in the Exif data.
func readHEIF(b []byte) Exif {
	meta := box(b, "meta")
	if len(meta) < 4 {
		return Exif{}
	}
	meta = meta[4:] // version and flags
	id, ok := exifItem(box(meta, "iinf"))
	if !ok {
		return Exif{}
	}
	data := itemData(b, box(meta, "idat"), box(meta, "iloc"), id)
	// The item starts with the length of what comes before the TIFF header.
	if len(data) < 4 {
		return Exif{}
	}
	skip := uint64(binary.BigEndian.Uint32(data))
	if skip > uint64(len(data)-4) {
		return Exif{}
	}
	out := readTIFF(data[4+skip:])
	out.Orientation = 0
	return out
}

// nextBox splits the first box off b.
func nextBox(b []byte) (kind string, body, rest []byte, ok bool) {
	if len(b) < 8 {
		return "", nil, nil, false
	}
	size, head := uint64(binary.BigEndian.Uint32(b)), uint64(8)
	switch size {
	case 0: // to the end
		size = uint64(len(b))
	case 1:
		if len(b) < 16 {
			return "", nil, nil, false
		}
		size, head = binary.BigEndian.Uint64(b[8:]), 16
	}
	if size < head || size > uint64(len(b)) {
		return "", nil, nil, false
	}
	return string(b[4:8]), b[head:size], b[size:], true
}

// box is the body of the first box of a kind among those in b, or nil.
func box(b []byte, kind string) []byte {
	for {
		k, body, rest, ok := nextBox(b)
		if !ok {
			return nil
		}
		if k == kind {
			return body
		}
		b = rest
	}
}

// fields reads big-endian numbers; ok turns false when b runs out.
type fields struct {
	b  []byte
	ok bool
}

func (f *fields) uint(n int) uint64 {
	if !f.ok || n < 0 || n > len(f.b) {
		f.ok = false
		return 0
	}
	var v uint64
	for _, c := range f.b[:n] {
		v = v<<8 | uint64(c)
	}
	f.b = f.b[n:]
	return v
}

// exifItem finds the ID of the item of type Exif.
func exifItem(iinf []byte) (uint32, bool) {
	f := fields{iinf, true}
	version := f.uint(1)
	f.uint(3)
	if version == 0 {
		f.uint(2) // count
	} else {
		f.uint(4)
	}
	for rest := f.b; f.ok; {
		kind, body, next, ok := nextBox(rest)
		if !ok {
			break
		}
		rest = next
		if kind != "infe" {
			continue
		}
		e := fields{body, true}
		v := e.uint(1)
		e.uint(3)
		var id uint64
		switch v {
		case 2:
			id = e.uint(2)
		case 3:
			id = e.uint(4)
		default:
			continue
		}
		e.uint(2) // protection
		if e.ok && len(e.b) >= 4 && string(e.b[:4]) == "Exif" {
			return uint32(id), true
		}
	}
	return 0, false
}

// itemData returns an item's bytes, if they lie in one piece in the file or in
// the meta box, as an Exif item's do.
func itemData(file, idat, iloc []byte, want uint32) []byte {
	f := fields{iloc, true}
	version := f.uint(1)
	f.uint(3)
	sizes := f.uint(2)
	offsetSize, lengthSize := int(sizes>>12), int(sizes>>8&15)
	baseSize, indexSize := int(sizes>>4&15), int(sizes&15)
	if version == 0 {
		indexSize = 0
	}
	idSize := 2
	if version == 2 {
		idSize = 4
	}
	if version > 2 || offsetSize > 8 || lengthSize > 8 || baseSize > 8 || indexSize > 8 {
		return nil
	}
	for n := f.uint(idSize); n > 0 && f.ok; n-- {
		id := f.uint(idSize)
		method := uint64(0)
		if version > 0 {
			method = f.uint(2) & 15
		}
		f.uint(2) // data reference
		base := f.uint(baseSize)
		extents := f.uint(2)
		var offset, length uint64
		for i := uint64(0); i < extents && f.ok; i++ {
			f.uint(indexSize)
			o, l := f.uint(offsetSize), f.uint(lengthSize)
			if i == 0 {
				offset, length = o, l
			}
		}
		if !f.ok || id != uint64(want) {
			continue
		}
		in := file
		if method == 1 {
			in = idat
		}
		start := base + offset
		if method > 1 || extents != 1 || start < base || start > uint64(len(in)) || length > uint64(len(in))-start {
			return nil
		}
		return in[start : start+length]
	}
	return nil
}
