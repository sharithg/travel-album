// Package intake is the one way a photo enters the album, whether it was
// uploaded in a form or copied from Google Drive: it checks the file, reads its
// date and position, makes the small copy, stores both and records the photo.
package intake

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob"
)

// Outcome is what became of a photo that caused no error.
type Outcome struct {
	Skip string // why it was left out; "" = added
}

// Added reports whether the photo is now in the album.
func (o Outcome) Added() bool { return o.Skip == "" }

// Reasons for leaving a file out, as counted and shown.
const (
	SkipVideo    = "video"
	SkipNotPhoto = "not a photo"
)

var (
	// ErrNotImage means the bytes are not a kind of picture browsers show.
	ErrNotImage = errors.New("Not a picture this app can show")
	// ErrStorage means object storage did not take the file.
	ErrStorage = errors.New("It could not be saved to photo storage")
)

var imageExt = map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif"}

// Ext returns the extension for a supported image, judged by its content, or "".
func Ext(b []byte) string { return imageExt[http.DetectContentType(b)] }

// Image is a picture about to enter the album.
type Image struct {
	Data []byte // stored as it is
	ID   string // the photo's ID; "" = a new random one

	// When and where the source says it was taken; what is missing is read
	// from the file itself.
	TakenAt  *time.Time
	Lat, Lng *float64

	// Object and Thumb name the stored files, without extension; "" = new
	// random names. Fixed names let an interrupted copy be repeated.
	Object, Thumb string

	// Small is asked for the small copy of a picture that cannot be decoded
	// here. It may be nil.
	Small func(context.Context) ([]byte, error)
}

// Add reads, stores and records one photo. insert records the row, or may skip
// it. The returned photo names every object that may have been written, even on
// failure, so that the caller can remove them.
func Add(ctx context.Context, blobs blob.Store, in Image, insert func(context.Context, album.Photo) (Outcome, error)) (album.Photo, Outcome, error) {
	// Read.
	p := album.Photo{ID: cmp.Or(in.ID, album.NewID())}
	ext := Ext(in.Data)
	if ext == "" {
		return p, Outcome{}, ErrNotImage
	}
	p.TakenAt, p.Lat, p.Lng = details(in)
	small, ok := Shrink(in.Data, SmallSize)
	if !ok && ext == ".webp" && in.Small != nil { // no WebP decoder here
		if b, err := in.Small(ctx); err == nil {
			small = b
		}
	}

	// Store. A check that needs the picture but should prevent storing it
	// belongs just above.
	put := func(base string, b []byte) (string, error) {
		if base == "" {
			base = album.NewID()
		}
		name := base + Ext(b)
		url := "/uploads/" + name
		if err := blobs.Put(ctx, name, bytes.NewReader(b), int64(len(b)), blob.ContentType(name)); err != nil {
			return url, fmt.Errorf("%w: %w", ErrStorage, err)
		}
		return url, nil
	}
	var err error
	if p.URL, err = put(in.Object, in.Data); err != nil {
		return p, Outcome{}, err
	}
	if small != nil && Ext(small) != "" {
		if p.Thumb, err = put(in.Thumb, small); err != nil {
			return p, Outcome{}, err
		}
	}

	// Record.
	out, err := insert(ctx, p)
	return p, out, err
}

// details is when and where a photo was taken, as the camera recorded it.
func details(in Image) (taken *time.Time, lat, lng *float64) {
	x := album.ReadExif(in.Data)
	taken, lat, lng = in.TakenAt, in.Lat, in.Lng
	if taken == nil && x.TakenAt != nil && x.TakenAt.Year() >= 1900 {
		taken = x.TakenAt
	}
	if _, _, ok := album.Position(lat, lng); !ok {
		lat, lng = x.Lat, x.Lng
	}
	if _, _, ok := album.Position(lat, lng); !ok {
		lat, lng = nil, nil
	}
	return taken, lat, lng
}
