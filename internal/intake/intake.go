// Package intake is the one way a photo enters the album, whether it was
// uploaded in a form or copied from Google Drive: it checks the file, reads its
// date and position, fingerprints it, makes the small copy, stores both and has
// the photo recorded, unless the trip has it already.
package intake

import (
	"bytes"
	"cmp"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/match"
)

// Reasons for leaving a Drive file out, as counted and shown.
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
	Data []byte // the original file, or Drive's smaller copy of it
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

	Name     string // the file's name, to tell the user what was left out
	MomentID string // the moment it is being added to
	Force    bool   // add it even if the trip seems to have it

	// For a Drive file, what Drive says of the original, of which Data may be
	// a smaller copy.
	DriveID             string
	MD5                 string
	SrcWidth, SrcHeight int
	SrcBytes            int64
	Format              string // as image.Decode names it
}

// Record decides what becomes of a photo and records it. It is called first
// with stored false, before anything is written, and may deal with the photo
// there and then; Result "" asks for it to be stored, after which it is called
// again with stored true.
type Record func(ctx context.Context, in album.Incoming, stored bool) (album.Admission, error)

// Add reads, stores and records one photo. The returned photo names every
// object that may have been written, even on failure, so that the caller can
// remove them.
func Add(ctx context.Context, blobs blob.Store, in Image, record Record) (album.Photo, album.Admission, error) {
	var none album.Admission
	p := album.Photo{ID: cmp.Or(in.ID, album.NewID())}
	if !Accepts(in.Data) {
		return p, none, ErrNotImage
	}
	p.TakenAt, p.Lat, p.Lng = details(in)
	// stored is what the album keeps: a HEIC file converted, anything else as
	// it came.
	look, from := in, converted{}
	isHEIC := IsHEIC(in.Data)
	if isHEIC {
		var err error
		if from, err = convert(ctx, in.Data); err != nil {
			return p, none, err
		}
		look.Data = from.JPEG
	}
	print, small, err := fingerprint(ctx, look, p.TakenAt)
	if err != nil {
		return p, none, err
	}
	stored := look.Data
	ext := Ext(stored)
	print.Bytes = int64(len(stored))
	if isHEIC {
		// The file and its size are the original's, so that the same HEIC is
		// known again.
		whole, sum := sha256.Sum256(in.Data), md5.Sum(in.Data)
		print.SHA256, print.MD5 = hex.EncodeToString(whole[:]), hex.EncodeToString(sum[:])
		print.SrcBytes, print.SrcFormat = int64(len(in.Data)), "heic"
		print.SrcWidth, print.SrcHeight = from.Width, from.Height
		small = withProfile(small, from.Profile)
	}
	if small == nil && ext == ".webp" && in.Small != nil { // no WebP decoder here
		if b, err := in.Small(ctx); err == nil {
			small = b
		}
	}
	p.URL = "/uploads/" + cmp.Or(in.Object, album.NewID()) + ext
	if small != nil && Ext(small) != "" {
		p.Thumb = "/uploads/" + cmp.Or(in.Thumb, album.NewID()) + Ext(small)
	}
	source := album.SourceDevice
	if in.DriveID != "" {
		source = album.SourceDrive
	}
	arriving := album.Incoming{Photo: p, Print: print, Name: clean(in.Name), Source: source,
		DriveID: in.DriveID, MomentID: in.MomentID, Force: in.Force}
	out, err := record(ctx, arriving, false)
	if err != nil || out.Result != "" {
		return p, out, err
	}

	put := func(url string, b []byte) error {
		name := strings.TrimPrefix(url, "/uploads/")
		if err := blobs.Put(ctx, name, bytes.NewReader(b), int64(len(b)), blob.ContentType(name)); err != nil {
			return fmt.Errorf("%w: %w", ErrStorage, err)
		}
		return nil
	}
	if err := put(p.URL, stored); err != nil {
		return p, none, err
	}
	if p.Thumb != "" {
		if err := put(p.Thumb, small); err != nil {
			return p, none, err
		}
	}
	out, err = record(ctx, arriving, true)
	return p, out, err
}

func clean(name string) string {
	name = strings.ToValidUTF8(strings.ReplaceAll(name, "\x00", ""), "?")
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	return name
}

// fingerprint describes a picture for matching, and makes its small copy. A
// picture that cannot be decoded here is matched only by its file.
func fingerprint(ctx context.Context, in Image, taken *time.Time) (print match.Print, small []byte, err error) {
	// What cannot be decoded here is still of the format its content says.
	format := strings.TrimPrefix(http.DetectContentType(in.Data), "image/")
	err = decode(ctx, in.Data, func(p picture) {
		print, format = match.Of(p.Image), p.Format
		print.Sharpness = match.Sharpness(p.Image)
		small, _ = shrunk(p.Image, SmallSize)
	})
	if err != nil {
		return print, nil, err
	}
	// An animation is not the same as a still of its first frame.
	print.LowDetail = print.LowDetail || format == "gif"
	print.TakenAt = taken
	print.Bytes, print.SrcBytes = int64(len(in.Data)), int64(len(in.Data))
	print.SrcWidth, print.SrcHeight, print.SrcFormat = print.Width, print.Height, format
	sum := md5.Sum(in.Data)
	print.MD5 = hex.EncodeToString(sum[:])
	if in.DriveID != "" {
		// Data is the original only if it hashes as Drive says the original does.
		original := print.MD5 == in.MD5
		print.MD5 = in.MD5
		print.SrcBytes = cmp.Or(in.SrcBytes, print.SrcBytes)
		if w, h := in.SrcWidth, in.SrcHeight; w > 0 && h > 0 {
			if (w > h) != (print.Width > print.Height) && print.Width != print.Height {
				w, h = h, w // Drive gives the size before turning
			}
			print.SrcWidth, print.SrcHeight = w, h
		}
		if !original {
			print.SrcFormat = in.Format
			return print, small, nil
		}
	}
	whole := sha256.Sum256(in.Data)
	print.SHA256 = hex.EncodeToString(whole[:])
	return print, small, nil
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

// Unused is the part of the store that says which files nothing refers to.
type Unused interface {
	Unused(context.Context, []string) ([]string, error)
}

// Remove deletes those of the files that no photo refers to any more, such as
// a skipped copy or a replaced one. It carries on if ctx was cancelled; a file
// it cannot check or delete is left, which is harmless.
func Remove(ctx context.Context, store Unused, blobs blob.Store, urls ...string) {
	if len(urls) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	unused, err := store.Unused(ctx, urls)
	if err != nil {
		log.Print("left unused files: ", err)
		return
	}
	for _, u := range unused {
		if name, ok := strings.CutPrefix(u, "/uploads/"); ok && blob.ValidName(name) {
			if err := blobs.Delete(ctx, name); err != nil {
				log.Printf("left unused object %s: %v", name, err)
			}
		}
	}
}
