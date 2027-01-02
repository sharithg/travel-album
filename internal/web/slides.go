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
	"travel-album/internal/pick"
)

// The slideshow: one page for phones, computers and TVs. It holds the trip's
// moments and one page of one moment's photos; script fetches the rest.

// stripPage is how many photos of a moment are sent at a time.
const stripPage = 60

// SlidePhoto is one photo of a moment, as the slideshow fetches it.
type SlidePhoto struct {
	ID        string
	Favourite bool
	album.Image
}

// slidePhotos is the listed photos of a group, ready to show.
func slidePhotos(t album.Trip, g group, list []int) []SlidePhoto {
	out := make([]SlidePhoto, len(list))
	var cover album.Image
	if g.Cover >= 0 {
		cover, _ = t.MomentCover(g.Moment)
	}
	for i, k := range list {
		p := g.Photos[k]
		img := album.Image{URL: p.URL, Alt: p.Alt, Position: p.ObjectPosition, Thumb: p.Thumb}
		if k == g.Cover {
			img = cover
		} else if img.Alt == "" {
			img.Alt = fmt.Sprintf("%s, photo %d", g.Moment.Title, k+1)
		}
		out[i] = SlidePhoto{ID: p.ID, Favourite: p.Favourite, Image: img}
	}
	return out
}

// PhotoPage is some of a moment's photos.
type PhotoPage struct {
	Total  int          `json:"total"`
	From   int          `json:"from"` // index of the first, from 0
	Photos []SlidePhoto `json:"photos"`
}

// momentPhotoList is GET /trips/{trip}/moments/{moment}/photos?from=N&mode=
// &with=. It sends the page that holds number N of what the mode shows of a
// moment, with the photo named by with. It reads only the moment's day.
func (s *server) momentPhotoList(w http.ResponseWriter, r *http.Request) {
	id, moment, q := r.PathValue("trip"), r.PathValue("moment"), r.URL.Query()
	t, err := s.store.ShowDay(r.Context(), id, moment)
	if err != nil {
		s.fail(w, err)
		return
	}
	groups := groupsOf(t, true)
	k := slices.IndexFunc(groups, func(g group) bool { return g.ID == moment })
	if k < 0 {
		http.NotFound(w, r)
		return
	}
	mode := playbackOf(q).Mode
	ids := make([]string, len(t.Photos))
	for i, p := range t.Photos {
		ids[i] = p.ID
	}
	looks, err := s.looks(r.Context(), id, mode, ids)
	if err != nil {
		s.fail(w, err)
		return
	}
	choosePhotos(mode, groups, looks)
	list := groups[k].shown(q.Get("with"))
	from, _ := strconv.Atoi(q.Get("from"))
	from = min(max(from, 0), max(len(list)-1, 0)) / stripPage * stripPage
	page := PhotoPage{Total: len(list), From: from, Photos: []SlidePhoto{}}
	if len(list) > 0 {
		page.Photos = slidePhotos(t, groups[k], list[from:min(from+stripPage, len(list))])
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
	DayLabel string      `json:"dayLabel"` // "Day 3 of 8"
	Time     string      `json:"time"`
	When     string      `json:"when"` // "Thu 14 May, 10:05"
	Title    string      `json:"title"`
	Short    string      `json:"short"`
	Caption  string      `json:"caption"`
	Place    string      `json:"place"` // "Pena Palace, Sintra"
	Image    album.Image `json:"image"` // the cover
	HasImage bool        `json:"hasImage"`
	Count    int         `json:"count"`          // photos that play
	Picked   int         `json:"picked"`         // photos the mode chose
	All      int         `json:"all"`            // photos of the moment
	Skip     bool        `json:"skip,omitempty"` // the mode passes over it
	With     string      `json:"with,omitempty"` // a photo shown besides the chosen
	Verdict  string      `json:"verdict"`
	Tip      string      `json:"tip"`
	Lat      *float64    `json:"lat,omitempty"` // live map; both or neither
	Lng      *float64    `json:"lng,omitempty"`
}

// CountLabel is "8 photos", or "3 of 8 photos" when the mode shows some.
func (s Slide) CountLabel() string {
	if s.Picked < s.All {
		return fmt.Sprintf("%d of %s", s.Picked, plural(s.All, "photo"))
	}
	return plural(s.All, "photo")
}

// SlideDay is one day that has slides.
type SlideDay struct {
	Date  string // 2026-05-12
	Label string // "Tue 12"
	City  string
	First int    // index of the first moment that plays
	URL   string // opens that moment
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

	// Where Photo's mark is posted, and the page to come back to.
	FavouriteURL, FavouriteBack string

	Moments []MomentLink
	Strip   []StripPhoto
	// Links either side, for use without script; "" at the ends.
	PrevURL, NextURL             string
	PrevMomentURL, NextMomentURL string
	SlidesJSON                   template.JS // JSON array of Slide
	CloseURL                     string      // back to the album, at this position
	Play                         Playback
	ModeName                     string
	AllURL                       string // every photo of this moment; "" if shown
	AllLabel                     string
	SettingsURL                  string
	Autoplay                     bool
}

// position is the slide and photo the address asks for. A photo in a moment
// wins unless m names another; then m, then day, then the start of the trip.
// Anything unknown is passed over. The photo is "" unless asked for.
func position(t album.Trip, groups []group, q url.Values) (slide int, photo string) {
	find := func(id string) int {
		return slices.IndexFunc(groups, func(g group) bool { return g.ID == id })
	}
	m := find(q.Get("m"))
	for k, g := range groups {
		if g.index(q.Get("p")) >= 0 && (m < 0 || m == k) {
			return k, q.Get("p")
		}
	}
	if m >= 0 {
		return m, ""
	}
	for k, g := range groups {
		if g.Day == q.Get("day") && !g.skipped() {
			return k, ""
		}
	}
	return max(0, slices.IndexFunc(groups, func(g group) bool { return !g.skipped() })), ""
}

// slideQuery is the query that names a position.
func slideQuery(v SlideshowView, slide int, photo string) string {
	return at("", album.Where{Day: v.Days[v.Slides[slide].Day].Date, Moment: v.Slides[slide].ID, Photo: photo}, v.Play.pairs()...)
}

// beside is the next slide that plays after k (by = 1) or before it (by = -1),
// or -1.
func beside(groups []group, k, by int) int {
	for k += by; k >= 0 && k < len(groups); k += by {
		if !groups[k].skipped() {
			return k
		}
	}
	return -1
}

// open fills in everything that depends on the position shown.
func open(v *SlideshowView, t album.Trip, groups []group, asked string) {
	g := groups[v.Start]
	list := g.shown(asked)
	if k := g.index(asked); k >= 0 {
		v.PhotoIndex = slices.Index(list, k)
		if !slices.Contains(g.Picks, k) {
			v.Slides[v.Start].With = asked
		}
	}
	v.Slides[v.Start].Count = len(list)
	v.Current = v.Slides[v.Start]
	photos := slidePhotos(t, g, list)
	if len(photos) > 0 {
		v.Photo = photos[v.PhotoIndex]
	}
	where := album.Where{Day: v.Days[v.Current.Day].Date, Moment: v.Current.ID, Photo: v.Photo.ID}
	if v.Photo.ID != "" {
		v.FavouriteURL = favouriteURL(t.ID, v.Photo.ID)
		v.FavouriteBack = v.Trip.ShowURL + slideQuery(*v, v.Start, v.Photo.ID)
	}
	v.CloseURL = at(v.Trip.TimelineURL, where)
	v.SettingsURL = at(v.Trip.TimelineURL+"/playback", where, "mode", string(v.Play.Mode), "scope", v.Play.Scope, "speed", speedParam(v.Play.Speed))
	if v.Current.Picked < v.Current.All {
		every := v.Play
		every.Mode = pick.Complete
		v.AllURL = at(v.Trip.ShowURL, where, every.pairs()...)
		v.AllLabel = "All " + plural(v.Current.All, "photo")
	}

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

	before, after := beside(groups, v.Start, -1), beside(groups, v.Start, 1)
	switch {
	case v.PhotoIndex > 0:
		v.PrevURL = slideQuery(*v, v.Start, photos[v.PhotoIndex-1].ID)
	case before >= 0:
		// Back into the moment before, at its last photo.
		last := ""
		if list := groups[before].shown(""); len(list) > 0 {
			last = groups[before].Photos[list[len(list)-1]].ID
		}
		v.PrevURL = slideQuery(*v, before, last)
	}
	if before >= 0 {
		v.PrevMomentURL = slideQuery(*v, before, "")
	}
	if after >= 0 {
		v.NextMomentURL = slideQuery(*v, after, "")
		v.NextURL = v.NextMomentURL
	}
	if v.PhotoIndex+1 < len(photos) {
		v.NextURL = slideQuery(*v, v.Start, photos[v.PhotoIndex+1].ID)
	}
}

func speedParam(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func (s *server) slideshow(w http.ResponseWriter, r *http.Request, t album.Trip) {
	q := r.URL.Query()
	v := SlideshowView{
		Page: s.page("show", t.Name+": slideshow"), Trip: links(t), Theme: themeStyle(t.Theme),
		Slides: []Slide{}, DayCount: len(t.Days), Play: playbackOf(q), Autoplay: q.Get("play") == "1",
	}
	v.ModeName = modeText[v.Play.Mode][0]
	v.CloseURL = v.Trip.TimelineURL
	groups := groupsOf(t, len(t.Moments) > 0)
	looks, err := s.looks(r.Context(), t.ID, v.Play.Mode, nil)
	if err != nil {
		s.fail(w, err)
		return
	}
	choosePhotos(v.Play.Mode, groups, looks)

	dayNumbers := map[string]int{}
	for i, d := range t.Days {
		dayNumbers[d.Date] = i + 1
	}
	for _, g := range groups {
		no, m := dayNumbers[g.Day], g.Moment
		if len(v.Days) == 0 || v.Days[len(v.Days)-1].Date != g.Day {
			v.Days = append(v.Days, SlideDay{Date: g.Day, Label: dayFormat(g.Day, "Mon 2"), City: t.Days[no-1].City, First: -1})
		}
		day := &v.Days[len(v.Days)-1]
		if day.First < 0 && !g.skipped() {
			day.First = len(v.Slides)
		}
		sl := Slide{
			Index: len(v.Slides), ID: g.ID, Day: len(v.Days) - 1, DayLabel: fmt.Sprintf("Day %d of %d", no, v.DayCount),
			Time: m.Time, When: join(dayFormat(g.Day, "Mon 2 January"), m.Time), Title: m.Title, Short: m.Short(), Caption: m.Caption, Place: m.Place.PhoneLabel,
			Count: len(g.shown("")), Picked: len(g.Picks), All: len(g.Photos), Skip: g.skipped(),
			Verdict: m.Verdict.Label(), Tip: m.Tip,
		}
		if sl.Place == "" {
			sl.Place = join(m.Place.Name, m.Place.City)
		}
		if g.Loose {
			if len(g.Photos) > 0 {
				p := g.Photos[0]
				sl.Image, sl.HasImage = album.Image{URL: p.URL, Thumb: p.Thumb, Alt: m.Title}, true
			}
		} else {
			sl.Image, sl.HasImage = t.MomentCover(m)
		}
		if lat, lng, ok := album.Position(m.Place.Lat, m.Place.Lng); ok {
			sl.Lat, sl.Lng, v.Map = &lat, &lng, true
		}
		v.Slides = append(v.Slides, sl)
	}
	if v.HasSlides = len(v.Slides) > 0; v.HasSlides {
		var asked string
		v.Start, asked = position(t, groups, q)
		for i := range v.Days {
			v.Days[i].First = max(0, v.Days[i].First)
			v.Days[i].URL = slideQuery(v, v.Days[i].First, "")
		}
		open(&v, t, groups, asked)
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
