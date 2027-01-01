package intake

// Every picture the app decodes is decoded here, for small copies, hashing and
// comparison alike. A new format is added by registering its decoder with
// image.RegisterFormat, by importing it below. Its pixels are turned by the
// EXIF orientation that album.ReadExif reports, so a decoder that turns them
// itself must not have one reported.
//
// HEIC is the exception: its decoder is not registered for use here but runs in
// a child process (heic.go), and what is decoded is the JPEG it makes. It is
// bounded by the same size check and concurrency limit.

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	_ "image/gif"  // decoder
	_ "image/jpeg" // decoder
	_ "image/png"  // decoder

	"travel-album/internal/album"
	"travel-album/internal/match"
)

// maxPixels bounds what is decoded: a small file can claim a vast picture.
const maxPixels = 100_000_000

// decodes bounds the pictures held decoded at once, and so the memory.
var decodes = make(chan struct{}, 2)

// picture is a decoded picture: upright, on white (JPEG has no transparency),
// its size that of Image.Rect.
type picture struct {
	Image  *image.RGBA
	Format string // as registered: "jpeg", "png", "gif"
}

// header reads a picture's size, as stored, without decoding it.
func header(b []byte) (width, height int, ok bool) {
	if IsHEIC(b) { // never parsed in this process
		return 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	return cfg.Width, cfg.Height, err == nil && cfg.Width > 0 && cfg.Height > 0
}

// convert turns a HEIC file into the JPEG the album keeps.
func convert(ctx context.Context, b []byte) (converted, error) {
	select {
	case decodes <- struct{}{}:
		defer func() { <-decodes }()
	case <-ctx.Done():
		return converted{}, ctx.Err()
	}
	return runWorker(ctx, b)
}

// decode calls use with b decoded. A picture that cannot or must not be decoded
// is no error: use is not called. The picture is only good during the call.
func decode(ctx context.Context, b []byte, use func(picture)) error {
	w, h, ok := header(b)
	if !ok || int64(w)*int64(h) > maxPixels {
		return nil
	}
	select {
	case decodes <- struct{}{}:
		defer func() { <-decodes }()
	case <-ctx.Done():
		return ctx.Err()
	}
	src, format, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	r := src.Bounds()
	full := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(full, full.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(full, full.Bounds(), src, r.Min, draw.Over)
	use(picture{Image: match.Upright(full, album.ReadExif(b).Orientation), Format: format})
	return nil
}
