package web

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"travel-album/internal/album"
)

// Favourites: the mark on a photo, and the gallery's view of the marked ones.

// What the gallery is filtered to.
const (
	favDay  = "day"
	favTrip = "trip"
)

func favouriteURL(trip, photo string) string {
	return tripURL(trip) + "/photos/" + url.PathEscape(photo) + "/favourite"
}

// setFavourite is POST /trips/{trip}/photos/{photo}/favourite with
// favourite=1 or 0. Saying which, rather than toggling, makes a form sent twice
// harmless. A script is answered in JSON; a plain form goes back to the page it
// came from.
func (s *server) setFavourite(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		s.fail(w, badRequest("that form could not be read"))
		return
	}
	mark := r.PostForm.Get("favourite")
	if mark != "0" && mark != "1" {
		s.fail(w, badRequest("favourite must be 1 or 0"))
		return
	}
	trip := r.PathValue("trip")
	if err := s.store.SetFavourite(r.Context(), trip, r.PathValue("photo"), mark == "1"); err != nil {
		s.fail(w, err)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]bool{"favourite": mark == "1"}); err != nil {
			log.Print(err)
		}
		return
	}
	redirect(w, r, backTo(trip, r.PostForm.Get("back")))
}

// backTo is the page of the trip to return to: its gallery or slideshow as
// asked, never anywhere else.
func backTo(trip, back string) string {
	gallery := tripURL(trip) + "/gallery"
	u, err := url.Parse(back)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil ||
		u.EscapedPath() != gallery && u.EscapedPath() != tripURL(trip)+"/show" {
		return gallery
	}
	return u.String()
}

// fillFavourites makes the gallery's groups from one page of the favourites: of
// the selected day, or of the whole trip. self is the address of the view and at
// the position it was opened at.
func (s *server) fillFavourites(r *http.Request, v *AlbumView, trip, self string, d album.DayData) error {
	day := ""
	if v.Filter == favDay {
		if day = d.At.Day; day == "" {
			return nil
		}
	}
	number, _ := strconv.Atoi(r.URL.Query().Get("fp"))
	list, page, total, err := s.store.Favourites(r.Context(), trip, day, number, galleryPage)
	if err != nil {
		return err
	}
	if v.Filter == favDay {
		v.Heading = dayTitle(selectedDay(d))
	} else {
		v.Heading = "All favourites"
	}
	v.Summary = plural(total, "favourite")
	here := carried(d)
	show := tripURL(trip) + "/show"
	seen := map[string]int{}
	for i, f := range list {
		if i == 0 || f.Day != list[i-1].Day || f.MomentID != list[i-1].MomentID {
			g := Group{ID: f.MomentID, Title: f.Moment, Loose: f.MomentID == "", Anchor: fmt.Sprintf("f-%d", len(v.Groups))}
			if g.Loose {
				g.Title = "Not in a moment yet"
			} else {
				g.ShowURL = at(show, album.Where{Day: f.Day, Moment: f.MomentID})
			}
			if v.Filter == favTrip {
				g.Time = dayFormat(f.Day, "Mon 2 January")
			}
			v.Groups = append(v.Groups, g)
		}
		g := &v.Groups[len(v.Groups)-1]
		seen[g.Anchor]++
		g.CountLabel = plural(seen[g.Anchor], "favourite")
		alt := f.Alt
		if alt == "" {
			alt = fmt.Sprintf("%s, photo %d", g.Title, seen[g.Anchor])
		}
		t := Tile{ID: f.ID, Name: alt, URL: f.URL, Selected: f.ID == d.At.Photo, Favourite: true,
			Image: album.Image{URL: f.URL, Thumb: f.Thumb, Position: f.ObjectPosition}}
		if !g.Loose {
			t.URL = at(show, album.Where{Day: f.Day, Moment: f.MomentID, Photo: f.ID})
		}
		g.Tiles = append(g.Tiles, t)
	}
	if total > galleryPage {
		v.Range = fmt.Sprintf("%d to %d of %d", (page-1)*galleryPage+1, (page-1)*galleryPage+len(list), total)
		if page > 1 {
			v.PrevURL = at(self, here, "fp", strconv.Itoa(page-1))
		}
		if page*galleryPage < total {
			v.NextURL = at(self, here, "fp", strconv.Itoa(page+1))
		}
	}
	return nil
}

// filterLinks are the gallery's choices of what to show, and the way in and out
// of marking.
func filterLinks(v *AlbumView, trip string, here album.Where, now *url.URL) {
	gallery := tripURL(trip) + "/gallery"
	mark := ""
	if v.Marking {
		mark = "1"
	}
	for _, f := range []struct{ key, label string }{
		{"", "All photos"}, {favDay, "Day favourites"}, {favTrip, "All favourites"},
	} {
		v.Filters = append(v.Filters, Tab{Label: f.label, Active: f.key == v.Filter,
			URL: at(gallery, here, "fav", f.key, "mark", mark)})
	}
	// This very page, opened moment and all, with marking switched.
	q := now.Query()
	if v.Marking {
		q.Del("mark")
	} else {
		q.Set("mark", "1")
	}
	v.MarkURL = gallery
	if len(q) > 0 {
		v.MarkURL += "?" + q.Encode()
	}
}
