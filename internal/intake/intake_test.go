package intake

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"travel-album/internal/album"
	"travel-album/internal/blob/blobtest"
)

// turned is a w by h JPEG, red on its left half, saying it has an orientation.
func turned(w, h int, orientation uint16) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0, 0, 255, 255}
			if x < w/2 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	tiff := []byte("II*\x00\x08\x00\x00\x00\x01\x00")
	entry := make([]byte, 12)
	binary.LittleEndian.PutUint16(entry, 0x0112)
	binary.LittleEndian.PutUint16(entry[2:], 3)
	binary.LittleEndian.PutUint32(entry[4:], 1)
	binary.LittleEndian.PutUint16(entry[8:], orientation)
	seg := append([]byte("Exif\x00\x00"), append(append(tiff, entry...), 0, 0, 0, 0)...)
	app1 := append([]byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}, seg...)
	return append(append([]byte{0xFF, 0xD8}, app1...), b.Bytes()[2:]...)
}

func TestShrinkTurnsUpright(t *testing.T) {
	// Orientation 6: the camera was turned; the left half belongs on top.
	out, ok := Shrink(turned(1200, 800, 6), 480)
	if !ok {
		t.Fatal("not shrunk")
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 320 || img.Bounds().Dy() != 480 {
		t.Fatal(img.Bounds())
	}
	top, _, _, _ := img.At(160, 20).RGBA()
	bottom, _, _, _ := img.At(160, 460).RGBA()
	if top < 0x8000 || bottom > 0x8000 {
		t.Fatal("wrong way up", top, bottom)
	}
	if _, ok := Shrink(turned(400, 300, 1), 480); ok {
		t.Fatal("enlarged or re-encoded a small picture")
	}
	if _, ok := Shrink([]byte("not a picture"), 480); ok {
		t.Fatal("decoded rubbish")
	}
}

func TestAdd(t *testing.T) {
	blobs := &blobtest.Memory{}
	ctx := context.Background()
	added := func(_ context.Context, _ album.Incoming, stored bool) (album.Admission, error) {
		if !stored {
			return album.Admission{}, nil
		}
		return album.Admission{Result: album.Added}, nil
	}
	p, out, err := Add(ctx, blobs, Image{Data: turned(1000, 800, 1)}, added)
	if err != nil || out.Result != album.Added || p.URL == "" || p.Thumb == "" || blobs.Len() != 2 {
		t.Fatal(p, out, err)
	}
	// A photo the trip has is never stored.
	_, out, err = Add(ctx, blobs, Image{Data: turned(1000, 800, 1)}, func(context.Context, album.Incoming, bool) (album.Admission, error) {
		return album.Admission{Result: album.Duplicate}, nil
	})
	if err != nil || out.Result != album.Duplicate || blobs.Len() != 2 {
		t.Fatal(out, err, blobs.Len())
	}
	if _, _, err := Add(ctx, blobs, Image{Data: []byte("<html>")}, added); !errors.Is(err, ErrNotImage) {
		t.Fatal(err)
	}
	blobs.Fail(errors.New("down"))
	p, _, err = Add(ctx, blobs, Image{Data: turned(1000, 800, 1)}, added)
	if !errors.Is(err, ErrStorage) || p.URL == "" {
		t.Fatal("a failed store must name what it may have written", p.URL, err)
	}
}
