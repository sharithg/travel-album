package web

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"travel-album/internal/album"
)

// The trip's pages: one header and set of tabs, and for the timeline and gallery
// a day selector and the selected day.

const (
	galleryTiles = 6  // tiles of a moment before "+N photos", which is the sixth
	galleryPage  = 48 // photos per page of an opened moment
)

// AlbumHead is the header of the trip's tabbed pages.
type AlbumHead struct {
	Name, DateRange, Meta       string
	TripsURL, ShowURL, ThemeURL string
	CanShow                     bool
	Tabs                        []Tab
}

// DayChip is one day of the selector.
type DayChip struct {
	Top, Number, Count, URL string
	Label                   string // for screen readers
	Active                  bool
}

// DayBar is the day selector. All, if set, is a choice ahead of the days.
type DayBar struct {
	Days []DayChip
	All  *DayChip
}

// DayCard is a moment on the timeline.
type DayCard struct {
	ID, Time, Title, Caption, PlaceName, CountLabel string
	Verdict                                         string
	VerdictKey                                      album.Verdict
	Tip                                             string
	Cover                                           album.Image
	HasCover, Active                                bool
	ShowURL, EditURL                                string
}

// Tile is one photo of the gallery.
type Tile struct {
	ID         string
	URL        string
	Name       string // what the photo is called
	Image      album.Image
	Selected   bool
	Favourite  bool
	MarkAction string // where the mark is posted, when marking
}

// Group is a moment in the gallery, or the day's photos in no moment.
type Group struct {
	ID, Title, Time, CountLabel string
	Active, Loose               bool
	Tiles                       []Tile
	MoreURL, MoreLabel          string // "+12 photos"
	Uncounted                   int    // counted photos with no image
	Anchor                      string // element ID, if not that of the moment
	Range                       string // "49 to 96 of 1000", when paged
	PrevURL, NextURL, LessURL   string
	ShowURL, EditURL            string
}

// AlbumView is GET /trips/{trip} and /trips/{trip}/gallery.
type AlbumView struct {
	Page
	Trip   TripLinks
	Head   AlbumHead
	Accent string
	DayBar
	Heading, Summary  string
	PlayDayURL        string
	AddMomentURL      string
	Cards             []DayCard
	Groups            []Group
	NoMoments         bool // the trip has none
	PendingPhotos     int
	LoosePhotos       int // of the selected day
	Notice            string
	Review            Review
	SelectedHasPhotos bool

	// The gallery's filter and marking.
	Filter           string // "", favDay or favTrip
	Filters          []Tab
	Marking          bool
	MarkURL          string // into marking, or out of it
	Back             string // this page, to return to after marking
	Range            string // of the filtered list, when paged
	PrevURL, NextURL string
}

func positionOf(r *http.Request) album.Where {
	q := r.URL.Query()
	return album.Where{Day: q.Get("day"), Moment: q.Get("m"), Photo: q.Get("p")}
}

// at adds a position to an address, and any further name and value pairs.
func at(u string, w album.Where, more ...string) string {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("day", w.Day)
	set("m", w.Moment)
	set("p", w.Photo)
	for i := 0; i+1 < len(more); i += 2 {
		set(more[i], more[i+1])
	}
	if len(q) == 0 {
		return u
	}
	if strings.Contains(u, "?") {
		return u + "&" + q.Encode()
	}
	return u + "?" + q.Encode()
}

// carried is the position that links between views hold on to.
func carried(d album.DayData) album.Where {
	if !d.Named {
		return album.Where{}
	}
	return d.At
}

// albumHead builds the header; active is the label of the current tab.
func albumHead(trip string, d album.DayData, active string) AlbumHead {
	u, here := tripURL(trip), carried(d)
	h := AlbumHead{
		Name: d.Name, DateRange: d.DateRange, TripsURL: "/", ThemeURL: u + "/theme",
		ShowURL: at(u+"/playback", here), CanShow: d.Moments > 0,
		Meta: plural(d.Photos, "photo"),
	}
	if len(d.Days) > 0 {
		h.Meta += " · " + plural(len(d.Days), "day")
	}
	for _, t := range []struct{ label, path string }{
		{"Timeline", ""}, {"Gallery", "/gallery"}, {"Map", "/map"}, {"Saved places", "/places"}, {"Drive", "/drive"},
	} {
		h.Tabs = append(h.Tabs, Tab{Label: t.label, URL: at(u+t.path, here), Active: t.label == active})
	}
	return h
}

func (s *server) timeline(w http.ResponseWriter, r *http.Request) {
	s.dayPage(w, r, "timeline")
}

func (s *server) gallery(w http.ResponseWriter, r *http.Request) {
	s.dayPage(w, r, "gallery")
}

func (s *server) dayPage(w http.ResponseWriter, r *http.Request, name string) {
	id := r.PathValue("trip")
	req := album.DayRequest{Want: positionOf(r), Tiles: 1}
	if name == "gallery" {
		page := func(key string) int {
			n, _ := strconv.Atoi(r.URL.Query().Get(key))
			return min(max(n, 0), 1<<20)
		}
		req.Tiles, req.PageSize = galleryTiles, galleryPage
		req.Page, req.LoosePage = page("page"), page("loose")
	}
	filter, marking := "", false
	if name == "gallery" {
		if f := r.URL.Query().Get("fav"); f == favDay || f == favTrip {
			// The moments themselves are not shown.
			filter, req.Tiles, req.PageSize = f, 0, 0
		}
		marking = r.URL.Query().Get("mark") == "1"
	}
	d, err := s.store.AlbumDay(r.Context(), id, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	label, title := "Timeline", d.Name
	if name == "gallery" {
		label, title = "Gallery", d.Name+": gallery"
	}
	v := AlbumView{
		Page: s.page(name, title), Head: albumHead(id, d, label), Accent: d.Accent,
		NoMoments: d.Moments == 0, PendingPhotos: d.Pending,
	}
	v.Album = true
	v.Trip = links(album.Trip{ID: id, Name: d.Name, Accent: d.Accent})
	v.Trip.DuplicatesURL = tripURL(id) + "/duplicates"
	if name == "timeline" {
		v.Notice = duplicateNotice(r.URL.Query())
		if v.Review, err = s.review(r.Context(), id); err != nil {
			s.fail(w, err)
			return
		}
	}
	self := tripURL(id)
	if name == "gallery" {
		self += "/gallery"
	}
	chips := self
	if name == "gallery" {
		v.Filter, v.Marking, v.Back = filter, marking, r.URL.RequestURI()
		mark := ""
		if marking {
			mark = "1"
		}
		self = at(self, album.Where{}, "fav", filter, "mark", mark)
		// A day chosen from the whole trip's favourites leaves them.
		day := filter
		if day == favTrip {
			day = ""
		}
		chips = at(chips, album.Where{}, "fav", day, "mark", mark)
		filterLinks(&v, id, carried(d), r.URL)
	}
	v.Days = dayChips(chips, d)
	if filter == favTrip {
		for i := range v.Days {
			v.Days[i].Active = false
		}
	}
	if filter == "" {
		fillDay(&v, id, self, d)
	} else {
		v.AddMomentURL = at(v.Trip.AddMomentURL, album.Where{Day: d.At.Day})
		if err := s.fillFavourites(r, &v, id, self, d); err != nil {
			s.fail(w, err)
			return
		}
	}
	if marking {
		for _, g := range v.Groups {
			for i := range g.Tiles {
				g.Tiles[i].MarkAction = favouriteURL(id, g.Tiles[i].ID)
			}
		}
	}
	s.render(w, http.StatusOK, name, v)
}

func dayChips(self string, d album.DayData) []DayChip {
	out := make([]DayChip, len(d.Days))
	for i, day := range d.Days {
		out[i] = DayChip{
			Top: dayFormat(day.Date, "Mon Jan"), Number: dayFormat(day.Date, "2"),
			Count: plural(day.Photos, "photo"), URL: at(self, album.Where{Day: day.Date}),
			Label:  dayFormat(day.Date, "Monday 2 January") + ", " + plural(day.Photos, "photo"),
			Active: day.Date == d.At.Day,
		}
	}
	return out
}

// selectedDay is the day of the position, which the trip must have.
func selectedDay(d album.DayData) album.DayCount {
	i := slices.IndexFunc(d.Days, func(x album.DayCount) bool { return x.Date == d.At.Day })
	return d.Days[i]
}

// dayTitle is a day's heading, such as "Tue 12 May · Lisbon".
func dayTitle(day album.DayCount) string {
	s := dayFormat(day.Date, "Mon 2 January")
	if day.City != "" {
		s += " · " + day.City
	}
	return s
}

// fillDay turns the selected day into cards and gallery groups.
func fillDay(v *AlbumView, trip, self string, d album.DayData) {
	show := tripURL(trip) + "/show"
	v.AddMomentURL = at(v.Trip.AddMomentURL, album.Where{Day: d.At.Day})
	if d.At.Day == "" {
		return
	}
	day := selectedDay(d)
	v.Heading, v.Summary = dayTitle(day), plural(day.Moments, "moment")+" · "+plural(day.Photos, "photo")
	v.SelectedHasPhotos = day.Photos > 0
	if day.Moments > 0 {
		v.PlayDayURL = at(tripURL(trip)+"/playback", album.Where{Day: day.Date}, "scope", scopeDay)
	}
	v.LoosePhotos = d.Loose.Stored
	for _, m := range d.Items {
		here := album.Where{Day: d.At.Day, Moment: m.ID}
		count := plural(m.Stored+m.ExtraPhotos, "photo")
		if v.Name == "timeline" {
			c := DayCard{
				ID: m.ID, Time: m.Time, Title: m.Title, Caption: m.Caption, PlaceName: m.Place.Name, CountLabel: count,
				Verdict: m.Verdict.Label(), VerdictKey: m.Verdict, Tip: m.Tip, Active: m.ID == d.At.Moment,
				ShowURL: at(show, here), EditURL: editURL(trip, m.ID),
			}
			if len(m.Photos) > 0 {
				p := m.Photos[0]
				c.Cover, c.HasCover = album.Image{URL: p.URL, Thumb: p.Thumb, Position: m.ObjectPosition}, true
			}
			v.Cards = append(v.Cards, c)
			continue
		}
		g := Group{
			ID: m.ID, Title: m.Title, Time: m.Time, CountLabel: count, Active: m.ID == d.At.Moment,
			Uncounted: m.ExtraPhotos, ShowURL: at(show, here), EditURL: editURL(trip, m.ID),
		}
		number := 0
		if g.Active {
			number = d.Page
		}
		fillGroup(&g, m, number, show, self, here, "page", d.At.Photo)
		v.Groups = append(v.Groups, g)
	}
	if v.Name == "gallery" && d.Loose.Stored > 0 {
		g := Group{Title: "Not in a moment yet", CountLabel: plural(d.Loose.Stored, "photo"), Loose: true}
		fillGroup(&g, d.Loose, d.InLoose, "", self, album.Where{Day: d.At.Day}, "loose", d.At.Photo)
		v.Groups = append(v.Groups, g)
	}
}

// fillGroup adds a group's tiles and paging links. number is the page shown, 0
// for the first few tiles. Photos in no moment have no slideshow, so they open
// the picture itself.
func fillGroup(g *Group, m album.DayMoment, number int, show, self string, here album.Where, param, selected string) {
	photos := m.Photos
	if number == 0 && m.Stored > galleryTiles {
		photos = photos[:min(len(photos), galleryTiles-1)]
		g.MoreURL = at(self, here, param, "1") + "#" + groupID(m.ID)
		g.MoreLabel = "+" + plural(m.Stored-len(photos), "photo")
		g.Uncounted = 0
	}
	for i, p := range photos {
		alt := p.Alt
		if alt == "" {
			alt = fmt.Sprintf("%s, photo %d", g.Title, m.Start+i+1)
		}
		t := Tile{
			ID: p.ID, URL: p.URL, Name: alt, Selected: p.ID == selected, Favourite: p.Favourite,
			Image: album.Image{URL: p.URL, Thumb: p.Thumb, Position: p.ObjectPosition},
		}
		if show != "" {
			to := here
			to.Photo = p.ID
			t.URL = at(show, to)
		}
		g.Tiles = append(g.Tiles, t)
	}
	if number == 0 {
		return
	}
	last := (m.Stored + galleryPage - 1) / galleryPage
	g.Range = fmt.Sprintf("%d to %d of %d", m.Start+1, m.Start+len(photos), m.Stored)
	g.LessURL = at(self, here) + "#" + groupID(m.ID)
	if number > 1 {
		g.PrevURL = at(self, here, param, strconv.Itoa(number-1)) + "#" + groupID(m.ID)
	}
	if number < last {
		g.NextURL = at(self, here, param, strconv.Itoa(number+1)) + "#" + groupID(m.ID)
		g.Uncounted = 0
	}
}

// groupID is the element ID of a gallery group.
func groupID(moment string) string {
	if moment == "" {
		return "loose"
	}
	return "g-" + url.PathEscape(moment)
}
