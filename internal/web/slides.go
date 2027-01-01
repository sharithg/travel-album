package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"travel-album/internal/album"
)

// The slideshow: one page for phones, computers and TVs. It holds the trip's
// moments and one page of one moment's photos; script fetches the rest.

// stripPage is how many photos of a moment are sent at a time.
const stripPage = 60

// SlidePhoto is one photo of a moment, as the slideshow fetches it.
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
		img := album.Image{URL: p.URL, Alt: p.Alt, Position: p.ObjectPosition, Thumb: p.Thumb}
		if i == 0 {
			img, _ = t.MomentCover(m)
		} else if img.Alt == "" {
			img.Alt = fmt.Sprintf("%s, photo %d", m.Title, i+1)
		}
		out[i] = SlidePhoto{p.ID, img}
	}
	return out
}

// PhotoPage is some of a moment's photos.
type PhotoPage struct {
	Total  int          `json:"total"`
	From   int          `json:"from"` // index of the first, from 0
	Photos []SlidePhoto `json:"photos"`
}

// momentPhotoList is GET /trips/{trip}/moments/{moment}/photos?from=N. It sends
// the page of photos that holds number N.
func (s *server) momentPhotoList(w http.ResponseWriter, r *http.Request, t album.Trip) {
	m := t.Moment(r.PathValue("moment"))
	if m == nil {
		http.NotFound(w, r)
		return
	}
	all := slidePhotos(t, *m)
	from, _ := strconv.Atoi(r.URL.Query().Get("from"))
	from = min(max(from, 0), max(len(all)-1, 0)) / stripPage * stripPage
	page := PhotoPage{Total: len(all), From: from, Photos: []SlidePhoto{}}
	if len(all) > 0 {
		page.Photos = all[from:min(from+stripPage, len(all))]
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(page); err != nil {
		log.Print(err)
	}
}

// Slide is one moment in the slideshow. The JSON names are what the slide data
// script holds.
type Slide struct {
	Index    int         `json:"index"`
	ID       string      `json:"id"`
	Day      int         `json:"day"`      // index into SlideshowView.Days
	DayLabel string      `json:"dayLabel"` // "Day 3"
	Time     string      `json:"time"`
	When     string      `json:"when"` // "Thu 14 May, 10:05"
	Title    string      `json:"title"`
	Short    string      `json:"short"`
	Caption  string      `json:"caption"`
	Place    string      `json:"place"` // "Pena Palace, Sintra"
	Image    album.Image `json:"image"` // the cover
	HasImage bool        `json:"hasImage"`
	Count    int         `json:"count"` // photos of the moment
	Verdict  string      `json:"verdict"`
	Tip      string      `json:"tip"`
	Lat      *float64    `json:"lat,omitempty"` // live map; both or neither
	Lng      *float64    `json:"lng,omitempty"`
}

// CountLabel is "1 photo" or "8 photos".
func (s Slide) CountLabel() string { return plural(s.Count, "photo") }

// SlideDay is one day that has moments.
type SlideDay struct {
	Date   string // 2026-05-12
	Label  string // "Tue 12"
	Number int    // 3 in "Day 3 of 8"
	City   string
	First  int    // index of its first moment
	URL    string // opens that moment
}

// StripPhoto is a thumbnail in the strip as first served.
type StripPhoto struct {
	Number  int // from 1
	Src     string
	URL     string // opens the photo
	Current bool
}

// MomentLink is a moment card of the day being shown.
type MomentLink struct {
	Slide
	URL     string
	Current bool
}

// SlideshowView is GET /trips/{trip}/show[?day=&m=&p=].
type SlideshowView struct {
	Page
	Trip       TripLinks
	Theme      ThemeStyle
	HasSlides  bool
	Slides     []Slide
	Days       []SlideDay
	DayCount   int        // every day of the trip
	Start      int        // index of the moment shown
	Current    Slide      // Slides[Start]; zero if none
	Photo      SlidePhoto // the photo of Current shown; zero if it has none
	PhotoIndex int        // its place in the moment, from 0
	Moments    []MomentLink
	Strip      []StripPhoto
	// Links either side, for use without script; "" at the ends.
	PrevURL, NextURL             string
	PrevMomentURL, NextMomentURL string
	SlidesJSON                   template.JS // JSON array of Slide
	CloseURL                     string      // back to the album, at this position
}

// position is the moment and photo the address asks for. A photo in a moment
// wins unless m names another; then m, then day, then the start of the trip.
// Anything unknown is passed over.
func position(t album.Trip, v SlideshowView, q url.Values) (slide, photo int) {
	find := func(id string) int {
		return slices.IndexFunc(v.Slides, func(s Slide) bool { return s.ID == id })
	}
	m, p := find(q.Get("m")), t.Photo(q.Get("p"))
	if p != nil {
		if k := find(p.MomentID); k >= 0 && (m < 0 || m == k) {
			all := slidePhotos(t, *t.Moment(p.MomentID))
			return k, max(0, slices.IndexFunc(all, func(x SlidePhoto) bool { return x.ID == p.ID }))
		}
	}
	if m >= 0 {
		return m, 0
	}
	for _, d := range v.Days {
		if d.Date == q.Get("day") {
			return d.First, 0
		}
	}
	return 0, 0
}

// slideQuery is the query that names a position.
func slideQuery(v SlideshowView, slide int, photo string) string {
	return at("", album.Where{Day: v.Days[v.Slides[slide].Day].Date, Moment: v.Slides[slide].ID, Photo: photo})
}

// open fills in everything that depends on the position shown.
func open(v *SlideshowView, t album.Trip, q url.Values) {
	v.Start, v.PhotoIndex = position(t, *v, q)
	v.Current = v.Slides[v.Start]
	photos := slidePhotos(t, *t.Moment(v.Current.ID))
	if len(photos) > 0 {
		v.Photo = photos[v.PhotoIndex]
	}
	v.CloseURL = v.Trip.TimelineURL + slideQuery(*v, v.Start, v.Photo.ID)

	from := v.PhotoIndex / stripPage * stripPage
	for i := from; i < min(from+stripPage, len(photos)); i++ {
		v.Strip = append(v.Strip, StripPhoto{
			Number: i + 1, Src: photos[i].Small(), URL: slideQuery(*v, v.Start, photos[i].ID), Current: i == v.PhotoIndex,
		})
	}
	for _, s := range v.Slides {
		if s.Day == v.Current.Day {
			v.Moments = append(v.Moments, MomentLink{s, slideQuery(*v, s.Index, ""), s.Index == v.Start})
		}
	}

	switch {
	case v.PhotoIndex > 0:
		v.PrevURL = slideQuery(*v, v.Start, photos[v.PhotoIndex-1].ID)
	case v.Start > 0:
		// Back into the moment before, at its last photo.
		before, last := slidePhotos(t, *t.Moment(v.Slides[v.Start-1].ID)), ""
		if len(before) > 0 {
			last = before[len(before)-1].ID
		}
		v.PrevURL = slideQuery(*v, v.Start-1, last)
	}
	if v.Start > 0 {
		v.PrevMomentURL = slideQuery(*v, v.Start-1, "")
	}
	if v.Start+1 < len(v.Slides) {
		v.NextMomentURL = slideQuery(*v, v.Start+1, "")
		v.NextURL = v.NextMomentURL
	}
	if v.PhotoIndex+1 < len(photos) {
		v.NextURL = slideQuery(*v, v.Start, photos[v.PhotoIndex+1].ID)
	}
}

func (s *server) slideshow(w http.ResponseWriter, r *http.Request, t album.Trip) {
	v := SlideshowView{
		Page: s.page("show", t.Name+": slideshow"), Trip: links(t), Theme: themeStyle(t.Theme),
		Slides: []Slide{}, DayCount: len(t.Days),
	}
	v.CloseURL = v.Trip.TimelineURL
	counts := map[string]int{}
	for _, p := range t.Photos {
		counts[p.MomentID]++
	}
	for dayNo, d := range t.Days {
		moments := t.DayMoments(d.Date)
		if len(moments) == 0 {
			continue
		}
		day := SlideDay{Date: d.Date, Label: dayFormat(d.Date, "Mon 2"), Number: dayNo + 1, City: d.City, First: len(v.Slides)}
		for _, m := range moments {
			sl := Slide{
				Index: len(v.Slides), ID: m.ID, Day: len(v.Days), DayLabel: fmt.Sprintf("Day %d", dayNo+1),
				Time: m.Time, When: join(dayFormat(d.Date, "Mon 2 January"), m.Time),
				Title: m.Title, Short: m.Short(), Caption: m.Caption, Place: m.Place.PhoneLabel,
				Count: counts[m.ID], Verdict: m.Verdict.Label(), Tip: m.Tip,
			}
			if sl.Place == "" {
				sl.Place = join(m.Place.Name, m.Place.City)
			}
			sl.Image, sl.HasImage = t.MomentCover(m)
			if lat, lng, ok := album.Position(m.Place.Lat, m.Place.Lng); ok {
				sl.Lat, sl.Lng, v.Map = &lat, &lng, true
			}
			v.Slides = append(v.Slides, sl)
		}
		v.Days = append(v.Days, day)
	}
	if v.HasSlides = len(v.Slides) > 0; v.HasSlides {
		for i := range v.Days {
			v.Days[i].URL = slideQuery(v, v.Days[i].First, "")
		}
		open(&v, t, r.URL.Query())
	}
	// json.Marshal escapes <, > and &, so this is safe inside a script element.
	b, err := json.Marshal(v.Slides)
	if err != nil {
		s.fail(w, err)
		return
	}
	v.SlidesJSON = template.JS(b)
	s.render(w, http.StatusOK, "show", v)
}

// playRedirect is GET /trips/{trip}/play, once the slideshow for phones.
func playRedirect(w http.ResponseWriter, r *http.Request, t album.Trip) {
	to := links(t).ShowURL
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	redirect(w, r, to)
}
