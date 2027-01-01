package web

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"travel-album/internal/album"
	"travel-album/internal/intake"
)

const (
	pairsPerPage = 10
	skipsPerPage = 20
)

// CopyView is one side of a comparison.
type CopyView struct {
	ID, URL, Thumb, Alt                string
	Dimensions, Size, Date, Source, In string
	KeepURL                            string // asks before removing the other
}

// PairView is two look-alikes.
type PairView struct {
	N    int
	A, B CopyView
}

// SkipView is a file that did not become a new photo.
type SkipView struct {
	ID, Name, Reason, Detail string
	Match                    *CopyView
	Drive, Replaced          bool
	AddURL                   string // "" = cannot be added
	Note                     string
}

// DuplicatesView is GET /trips/{trip}/duplicates.
type DuplicatesView struct {
	Page
	Trip                                       TripLinks
	Notice                                     string
	Problem                                    bool
	PairCount, SkipCount                       int
	Pairs                                      []PairView
	Skips                                      []SkipView
	Accept                                     string
	KeepBothURL, DismissURL                    string
	PrevPairs, NextPairs, PrevSkips, NextSkips string
}

// RemoveView is the question asked before a photo is removed.
type RemoveView struct {
	Page
	Trip              TripLinks
	Keep, Drop        CopyView
	Action, CancelURL string
}

func duplicatesURL(trip string) string { return tripURL(trip) + "/duplicates" }

var duplicateMessages = map[string]struct {
	Text    string
	Problem bool
}{
	"kept":      {"Both are kept, and will not be suggested again.", false},
	"removed":   {"The other photo was removed.", false},
	"added":     {"Added to the trip.", false},
	"fetching":  {"It will be fetched from Google Drive and added in a moment.", false},
	"wrong":     {"That is a different file, so nothing was added. Choose the one named.", true},
	"nofile":    {"Choose the file first.", true},
	"toolarge":  {"That file is larger than 25 MB.", true},
	"nodrive":   {"Link this trip to its Drive folder and connect Google Drive, then try again.", true},
	"gone":      {"That had already been dealt with.", true},
	"dismissed": {"Cleared from the list.", false},
}

func size(n int64) string {
	switch {
	case n <= 0:
		return "Size unknown"
	case n < 1_000_000:
		return fmt.Sprintf("%d KB", max(1, (n+500)/1000))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}

func dimensions(w, h int) string {
	if w <= 0 || h <= 0 {
		return "Dimensions unknown"
	}
	return fmt.Sprintf("%d × %d", w, h)
}

func copyView(c album.Copy, alt string) CopyView {
	v := CopyView{ID: c.ID, URL: c.URL, Thumb: cmp.Or(c.Thumb, c.URL), Alt: alt,
		Dimensions: dimensions(c.Width, c.Height), Size: size(c.Bytes), Date: "No date", Source: "Uploaded", In: c.Moment}
	if c.TakenAt != nil {
		v.Date = c.TakenAt.Format("2 Jan 2006, 15:04")
	}
	if c.Source == album.SourceDrive {
		v.Source = "Google Drive"
	}
	return v
}

func pager(base, name string, n, last int, other url.Values) (prev, next string) {
	at := func(i int) string {
		q := url.Values{}
		for k, v := range other {
			q[k] = v
		}
		q.Set(name, strconv.Itoa(i))
		return base + "?" + q.Encode()
	}
	if n > 1 {
		prev = at(n - 1)
	}
	if n < last {
		next = at(n + 1)
	}
	return prev, next
}

func (s *server) duplicates(w http.ResponseWriter, r *http.Request, t album.Trip) {
	ctx, self := r.Context(), duplicatesURL(t.ID)
	v := DuplicatesView{Page: s.page("duplicates", t.Name+": duplicates"), Trip: links(t), Accept: acceptTypes,
		KeepBothURL: self + "/keep-both", DismissURL: self + "/skips/dismiss"}
	q := r.URL.Query()
	if m, ok := duplicateMessages[q.Get("msg")]; ok {
		v.Notice, v.Problem = m.Text, m.Problem
	}
	var err error
	if v.PairCount, v.SkipCount, err = s.store.ReviewCounts(ctx, t.ID); err != nil {
		s.fail(w, err)
		return
	}
	pn, plast := pageNumber(q.Get("page"), v.PairCount, pairsPerPage)
	sn, slast := pageNumber(q.Get("skips"), v.SkipCount, skipsPerPage)
	v.PrevPairs, v.NextPairs = pager(self, "page", pn, plast, url.Values{"skips": {strconv.Itoa(sn)}})
	v.PrevSkips, v.NextSkips = pager(self, "skips", sn, slast, url.Values{"page": {strconv.Itoa(pn)}})
	pairs, err := s.store.Pairs(ctx, t.ID, pairsPerPage, (pn-1)*pairsPerPage)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i, p := range pairs {
		n := (pn-1)*pairsPerPage + i + 1
		pv := PairView{N: n, A: copyView(p.A, fmt.Sprintf("First photo of pair %d", n)), B: copyView(p.B, fmt.Sprintf("Second photo of pair %d", n))}
		keep := func(a, b string) string { return self + "/remove?" + url.Values{"keep": {a}, "drop": {b}}.Encode() }
		pv.A.KeepURL, pv.B.KeepURL = keep(p.A.ID, p.B.ID), keep(p.B.ID, p.A.ID)
		v.Pairs = append(v.Pairs, pv)
	}
	skips, err := s.store.Skips(ctx, t.ID, skipsPerPage, (sn-1)*skipsPerPage)
	if err != nil {
		s.fail(w, err)
		return
	}
	canFetch := false
	if s.drive.Available() && len(skips) > 0 {
		d, err := s.driveState(r, self)
		if err != nil {
			s.fail(w, err)
			return
		}
		if _, err := s.store.DriveLink(ctx, t.ID); err == nil {
			canFetch = d.Ready()
		} else if !errors.Is(err, album.ErrNotFound) {
			s.fail(w, err)
			return
		}
	}
	for _, k := range skips {
		row := SkipView{ID: k.ID, Name: cmp.Or(k.Name, "Unnamed file"), Drive: k.Source == album.SourceDrive, Replaced: k.Kind == album.Replaced}
		switch k.Kind {
		case album.KindExact:
			row.Reason = "Skipped: the same file is already here."
		case album.KindSame:
			row.Reason = "Skipped: the same picture is already here, at least as good."
		default:
			row.Reason = "Better copy: it replaced the image of this photo."
		}
		row.Detail = join(dimensions(k.Width, k.Height), size(k.Bytes))
		if k.Match.ID != "" {
			m := copyView(k.Match, "The photo it matched: "+row.Name)
			row.Match = &m
		}
		if k.Kind != album.Replaced {
			switch {
			case !row.Drive, canFetch:
				row.AddURL = self + "/skips/" + url.PathEscape(k.ID) + "/add"
			default:
				row.Note = "To add it anyway, link this trip to its Drive folder and connect Google Drive."
			}
		}
		v.Skips = append(v.Skips, row)
	}
	s.render(w, http.StatusOK, "duplicates", v)
}

// form reads a small posted form, answering if it cannot.
func (s *server) form(w http.ResponseWriter, r *http.Request) (func(), bool) {
	cleanup, err := parseForm(w, r)
	if err != nil {
		cleanup()
		s.fail(w, err)
		return nil, false
	}
	return cleanup, true
}

func backToDuplicates(w http.ResponseWriter, r *http.Request, trip, msg string) {
	redirect(w, r, duplicatesURL(trip)+"?msg="+msg)
}

func (s *server) keepBoth(w http.ResponseWriter, r *http.Request, t album.Trip) {
	cleanup, ok := s.form(w, r)
	if !ok {
		return
	}
	defer cleanup()
	err := s.store.KeepBoth(r.Context(), t.ID, r.PostForm.Get("a"), r.PostForm.Get("b"))
	switch {
	case errors.Is(err, album.ErrNotFound):
		backToDuplicates(w, r, t.ID, "gone")
	case err != nil:
		s.fail(w, err)
	default:
		backToDuplicates(w, r, t.ID, "kept")
	}
}

func (s *server) confirmRemove(w http.ResponseWriter, r *http.Request, t album.Trip) {
	keep, drop := r.URL.Query().Get("keep"), r.URL.Query().Get("drop")
	a, b := t.Photo(keep), t.Photo(drop)
	if a == nil || b == nil || a == b {
		backToDuplicates(w, r, t.ID, "gone")
		return
	}
	side := func(p album.Photo, alt string) CopyView {
		return CopyView{ID: p.ID, URL: p.URL, Thumb: p.Small(), Alt: alt}
	}
	s.render(w, http.StatusOK, "remove", RemoveView{
		Page: s.page("remove", t.Name+": remove a photo"), Trip: links(t),
		Keep: side(*a, "The photo to keep"), Drop: side(*b, "The photo to remove"),
		Action: duplicatesURL(t.ID) + "/remove", CancelURL: duplicatesURL(t.ID),
	})
}

func (s *server) removeDuplicate(w http.ResponseWriter, r *http.Request, t album.Trip) {
	cleanup, ok := s.form(w, r)
	if !ok {
		return
	}
	defer cleanup()
	old, err := s.store.KeepOne(r.Context(), t.ID, r.PostForm.Get("keep"), r.PostForm.Get("drop"))
	switch {
	case errors.Is(err, album.ErrNotFound):
		backToDuplicates(w, r, t.ID, "gone")
	case err != nil:
		s.fail(w, err)
	default:
		intake.Remove(r.Context(), s.store, s.blobs, old...)
		backToDuplicates(w, r, t.ID, "removed")
	}
}

func (s *server) dismissSkips(w http.ResponseWriter, r *http.Request, t album.Trip) {
	cleanup, ok := s.form(w, r)
	if !ok {
		return
	}
	defer cleanup()
	if err := s.store.DismissSkips(r.Context(), t.ID, r.PostForm.Get("id")); err != nil {
		s.fail(w, err)
		return
	}
	backToDuplicates(w, r, t.ID, "dismissed")
}

// addSkipped adds a file that was left out. A Drive file is fetched again. An
// uploaded one was not kept, so it is chosen again, and must be the same file.
func (s *server) addSkipped(w http.ResponseWriter, r *http.Request, t album.Trip) {
	cleanup, ok := s.form(w, r)
	if !ok {
		return
	}
	defer cleanup()
	ctx := r.Context()
	k, err := s.store.Skip(ctx, t.ID, r.PathValue("skip"))
	if errors.Is(err, album.ErrNotFound) || err == nil && k.Kind == album.Replaced {
		backToDuplicates(w, r, t.ID, "gone")
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	if k.Source == album.SourceDrive {
		_, err := s.store.DriveLink(ctx, t.ID)
		if errors.Is(err, album.ErrNotFound) || !s.drive.Available() {
			backToDuplicates(w, r, t.ID, "nodrive")
			return
		} else if err != nil {
			s.fail(w, err)
			return
		}
		if err := s.store.AllowDriveFile(ctx, t.ID, k.DriveID, k.ID); err != nil {
			s.fail(w, err)
			return
		}
		if err := s.drive.SyncNow(ctx, t.ID); err != nil {
			s.fail(w, err)
			return
		}
		backToDuplicates(w, r, t.ID, "fetching")
		return
	}
	files := formFiles(r, "photo")
	if len(files) != 1 {
		backToDuplicates(w, r, t.ID, "nofile")
		return
	}
	if files[0].Size > maxFile {
		backToDuplicates(w, r, t.ID, "toolarge")
		return
	}
	f, err := files[0].Open()
	if err != nil {
		s.fail(w, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		s.fail(w, err)
		return
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != k.SHA256 {
		backToDuplicates(w, r, t.ID, "wrong")
		return
	}
	// The ID follows from the record, so pressing twice adds it once.
	id := keyed(t.ID, k.ID, "anyway")
	p, out, err := intake.Add(ctx, s.blobs, intake.Image{Data: data, ID: id, Name: k.Name, Force: true},
		func(ctx context.Context, in album.Incoming, stored bool) (album.Admission, error) {
			if !stored {
				return s.store.Precheck(ctx, t.ID, in)
			}
			return s.store.Admit(ctx, t.ID, in)
		})
	if err != nil {
		log.Print("add anyway: ", err)
		s.discardPhotos(ctx, []album.Photo{p}, err)
		s.fail(w, err)
		return
	}
	if out.Result == album.Present {
		intake.Remove(ctx, s.store, s.blobs, p.URL, p.Thumb)
	}
	// Into the moment it was being added to, if that is still there.
	if k.MomentID != "" {
		err := s.store.Update(ctx, t.ID, func(t *album.Trip) error {
			if m, p := t.Moment(k.MomentID), t.Photo(out.PhotoID); m != nil && p != nil {
				p.Day, p.MomentID = m.Day, m.ID
			}
			return nil
		})
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	if err := s.store.DismissSkips(ctx, t.ID, k.ID); err != nil {
		s.fail(w, err)
		return
	}
	backToDuplicates(w, r, t.ID, "added")
}
