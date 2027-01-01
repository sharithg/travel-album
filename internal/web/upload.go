package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/intake"
)

// Upload limits. Tests lower maxRequest.
var (
	maxRequest int64 = 200 << 20
	maxFile    int64 = 25 << 20
	maxFiles         = 200
)

// acceptTypes is the file input's accept attribute.
const acceptTypes = "image/jpeg,image/png,image/webp,image/gif,image/heic,image/heif,.heic,.heif"

// parseForm caps the body and parses a urlencoded or multipart form. The caller
// must run the returned cleanup.
func parseForm(w http.ResponseWriter, r *http.Request) (func(), error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
	cleanup := func() {
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
	}
	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		err = r.ParseMultipartForm(16 << 20)
	} else {
		err = r.ParseForm()
	}
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return cleanup, err
		}
		return cleanup, badRequest("could not read the form")
	}
	// The database cannot store these.
	for _, vals := range r.PostForm {
		for _, v := range vals {
			if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
				return cleanup, badRequest("the form holds invalid text")
			}
		}
	}
	return cleanup, nil
}

// formFiles returns the chosen files; browsers send an empty part for none.
func formFiles(r *http.Request, field string) []*multipart.FileHeader {
	var out []*multipart.FileHeader
	if r.MultipartForm != nil {
		for _, f := range r.MultipartForm.File[field] {
			if f.Filename != "" || f.Size > 0 {
				out = append(out, f)
			}
		}
	}
	return out
}

// sniff checks that a file is a kind of picture the app shows.
func sniff(h *multipart.FileHeader) error {
	f, err := h.Open()
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return err
	}
	if !intake.Accepts(head[:n]) {
		return badRequest("only JPEG, PNG, WebP, GIF and HEIC images can be added")
	}
	return nil
}

// savePhotos validates every file before writing any, then stores them one at a
// time. The caller records them in one change, with the photos it returns; on
// error nothing is left behind.
func (s *server) savePhotos(ctx context.Context, files []*multipart.FileHeader, momentID string) (arriving []album.Incoming, err error) {
	if len(files) > maxFiles {
		return nil, badRequest("too many files at once")
	}
	for _, h := range files {
		if h.Size > maxFile {
			return nil, badRequest("each photo must be 25 MB or smaller")
		}
		if err := sniff(h); err != nil {
			return nil, err
		}
	}
	for _, h := range files {
		p, in, err := s.savePhoto(ctx, h, momentID)
		if err != nil {
			s.removePhotos(ctx, append(urls(arriving), p))
			if errors.Is(err, intake.ErrUnreadable) {
				log.Print("add photo: ", err)
				name := strings.ToValidUTF8(h.Filename, "?")
				return nil, badRequest(name + " could not be read as a HEIC photo, so nothing was added")
			}
			return nil, fmt.Errorf("store upload: %w", err)
		}
		arriving = append(arriving, in)
	}
	return arriving, nil
}

// savePhoto stores one upload. Its row is written with the rest of the form,
// which also decides whether the trip has it already.
func (s *server) savePhoto(ctx context.Context, h *multipart.FileHeader, momentID string) (p album.Photo, in album.Incoming, err error) {
	f, err := h.Open()
	if err != nil {
		return p, in, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return p, in, err
	}
	p, _, err = intake.Add(ctx, s.blobs, intake.Image{Data: data, Name: h.Filename, MomentID: momentID},
		func(_ context.Context, a album.Incoming, stored bool) (album.Admission, error) {
			if !stored {
				return album.Admission{}, nil
			}
			in = a
			return album.Admission{Result: album.Added}, nil
		})
	return p, in, err
}

func urls(arriving []album.Incoming) (out []album.Photo) {
	for _, in := range arriving {
		out = append(out, in.Photo)
	}
	return out
}

// tidy removes what an upload left unused: skipped copies and replaced ones.
func (s *server) tidy(ctx context.Context, arriving []album.Incoming, done []album.Admission) (added, undated, skipped, improved int) {
	var spare []string
	for i, a := range done {
		p := arriving[i].Photo
		spare = append(append(spare, a.Old...), p.URL, p.Thumb)
		switch a.Result {
		case album.Duplicate:
			skipped++
		case album.Replaced:
			improved++
		default:
			added++
			if p.TakenAt == nil {
				undated++
			}
		}
	}
	// Only what no row refers to goes.
	intake.Remove(ctx, s.store, s.blobs, spare...)
	return added, undated, skipped, improved
}

// removePhotos deletes the objects of photos that no row refers to. It carries
// on if the request was cancelled.
func (s *server) removePhotos(ctx context.Context, ps []album.Photo) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	for _, p := range ps {
		for _, u := range []string{p.URL, p.Thumb} {
			if name, ok := strings.CutPrefix(u, "/uploads/"); ok && blob.ValidName(name) {
				if err := s.blobs.Delete(ctx, name); err != nil {
					log.Printf("left unused object %s: %v", name, err)
				}
			}
		}
	}
}

// discardPhotos removes new objects after a failed database change. If the
// commit may have happened they are kept: a spare object is harmless, a row
// without one is not.
func (s *server) discardPhotos(ctx context.Context, ps []album.Photo, err error) {
	if !errors.Is(err, album.ErrCommitUnknown) {
		s.removePhotos(ctx, ps)
	}
}

// upload streams a stored photo from the private bucket. Only server-generated
// names are accepted, which rules out path traversal.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !blob.ValidName(name) {
		http.NotFound(w, r)
		return
	}
	obj, info, err := s.blobs.Get(r.Context(), name)
	if errors.Is(err, blob.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		log.Print("read upload: ", err)
		http.Error(w, "photo storage unavailable", http.StatusServiceUnavailable)
		return
	}
	defer obj.Close()
	h := w.Header()
	h.Set("Content-Type", blob.ContentType(name))
	// Names are random and never rewritten.
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	if info.ETag != "" {
		h.Set("ETag", `"`+info.ETag+`"`)
	}
	// ServeContent handles HEAD, Range and conditional requests.
	http.ServeContent(w, r, name, info.ModTime, obj)
}
