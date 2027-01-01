package intake

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"

	"travel-album/internal/match"
)

// SmallSize is the long side of the copy used on grids and small tiles.
const SmallSize = 480

// Shrink returns a JPEG of b no longer than long on either side, turned upright.
// ok is false if b is small enough already or cannot be decoded here.
func Shrink(b []byte, long int) (out []byte, ok bool) {
	if w, h, known := header(b); !known || max(w, h) <= long {
		return nil, false
	}
	decode(context.Background(), b, func(p picture) {
		out, ok = shrunk(p.Image, long)
	})
	return out, ok
}

// shrunk is Shrink of a picture already decoded.
func shrunk(full *image.RGBA, long int) ([]byte, bool) {
	dx, dy := full.Rect.Dx(), full.Rect.Dy()
	if max(dx, dy) <= long {
		return nil, false
	}
	w, h := long, max(1, dy*long/dx)
	if dy > dx {
		w, h = max(1, dx*long/dy), long
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, match.Average(full, w, h), &jpeg.Options{Quality: 82}); err != nil {
		return nil, false
	}
	return buf.Bytes(), true
}
