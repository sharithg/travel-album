package web

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"

	"travel-album/internal/album"
)

// SlidePhoto is one photo of a moment, as the slideshows fetch it.
type SlidePhoto struct {
	ID string
	album.Image
}

// slidePhotos is a moment's photos in the order they are shown: the cover, then
// the others as they were taken.
func slidePhotos(t album.Trip, m album.Moment) []SlidePhoto {
	ps := t.MomentPhotos(m.ID)
	if len(ps) == 0 {
		return nil
	}
	slices.SortStableFunc(ps, func(a, b album.Photo) int {
		if a.TakenAt == nil || b.TakenAt == nil {
			return boolInt(a.TakenAt == nil) - boolInt(b.TakenAt == nil)
		}
		return a.TakenAt.Compare(*b.TakenAt)
	})
	cover := max(0, slices.IndexFunc(ps, func(p album.Photo) bool { return p.ID == m.CoverID }))
	first := ps[cover]
	ps = slices.Insert(slices.Delete(ps, cover, cover+1), 0, first)
	out := make([]SlidePhoto, len(ps))
	for i, p := range ps {
		img := album.Image{URL: p.URL, Alt: p.Alt, Position: p.ObjectPosition}
		if i == 0 {
			img, _ = t.MomentCover(m)
			img.Thumb = ""
		} else if img.Alt == "" {
			img.Alt = fmt.Sprintf("%s, photo %d", m.Title, i+1)
		}
		out[i] = SlidePhoto{p.ID, img}
	}
	return out
}

// momentPhotoList is GET /trips/{trip}/moments/{moment}/photos. The slideshows
// ask for one moment at a time, so the page stays small.
func (s *server) momentPhotoList(w http.ResponseWriter, r *http.Request, t album.Trip) {
	m := t.Moment(r.PathValue("moment"))
	if m == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(slidePhotos(t, *m)); err != nil {
		log.Print(err)
	}
}

// startPhoto sets the photo the page opens on, and the links either side of it.
func startPhoto(v *SlideshowView, t album.Trip, id string) {
	at := func(slide int, photo string) string {
		q := url.Values{"m": {v.Slides[slide].ID}}
		if photo != "" {
			q.Set("p", photo)
		}
		return "?" + q.Encode()
	}
	photos := slidePhotos(t, *t.Moment(v.Current.ID))
	v.Photo = v.Current.Image
	if i := slices.IndexFunc(photos, func(p SlidePhoto) bool { return p.ID == id }); i > 0 {
		v.PhotoIndex, v.Photo = i, photos[i].Image
	}
	// The cover, at 0, has no p in its address.
	switch {
	case v.PhotoIndex > 1:
		v.PrevURL = at(v.Start, photos[v.PhotoIndex-1].ID)
	case v.PhotoIndex == 1:
		v.PrevURL = at(v.Start, "")
	case v.Start > 0:
		// Back into the moment before, at its last photo.
		before := slidePhotos(t, *t.Moment(v.Slides[v.Start-1].ID))
		last := ""
		if len(before) > 1 {
			last = before[len(before)-1].ID
		}
		v.PrevURL = at(v.Start-1, last)
	}
	switch {
	case v.PhotoIndex+1 < len(photos):
		v.NextURL = at(v.Start, photos[v.PhotoIndex+1].ID)
	case v.Start+1 < len(v.Slides):
		v.NextURL = at(v.Start+1, "")
	}
}
