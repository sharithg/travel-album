package web

import (
	"encoding/json"
	"html/template"
	"math"
	"net/http"

	"travel-album/internal/album"
)

// The Map tab: one day's moments beside a live map of the trip.

// wholeTrip is the value of view that frames every day.
const wholeTrip = "trip"

// MapCard is a moment in the list beside the map.
type MapCard struct {
	ID, Time, Title, Place, CountLabel string
	Cover                              album.Image
	HasCover, Active, Located          bool
	Lat, Lng                           float64
	URL                                string // selects it without script
	ShowURL, EditURL                   string
}

// MapDayRow is a day in the list of the whole trip.
type MapDayRow struct {
	Title, Summary, URL string
}

// MapView is GET /trips/{trip}/map[?day=&m=&p=&view=trip].
type MapView struct {
	Page
	Trip             TripLinks
	Head             AlbumHead
	DayBar           // All is the whole trip
	Accent           string
	Theme            ThemeStyle
	WholeTrip        bool
	Day              string // the selected day
	DayIndex         int
	Heading, Summary string
	PlayDayURL       string
	Cards            []MapCard
	Rows             []MapDayRow // instead of Cards, for the whole trip
	HasStops         bool        // some moment of the trip has a location
	// StopsJSON is [day index, lng, lat, id] of every located moment.
	StopsJSON    template.JS
	AddMomentURL string
}

func (s *server) mapPage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("trip")
	whole := r.URL.Query().Get("view") == wholeTrip
	d, err := s.store.AlbumMap(r.Context(), id, positionOf(r), whole)
	if err != nil {
		s.fail(w, err)
		return
	}
	v := MapView{
		Page: s.page("mapview", d.Name+": map"), Head: albumHead(id, d.DayData, "Map"), Accent: d.Accent,
		Trip:  links(album.Trip{ID: id, Name: d.Name, Accent: d.Accent}),
		Theme: themeStyle(d.Theme), WholeTrip: whole, Day: d.At.Day, HasStops: len(d.Stops) > 0,
	}
	v.Album, v.Map = true, v.HasStops
	v.AddMomentURL = at(v.Trip.AddMomentURL, album.Where{Day: d.At.Day})
	if d.At.Day != "" {
		s.fillMap(&v, id, d)
	}
	if v.HasStops {
		round := func(f float64) float64 { return math.Round(f*1e6) / 1e6 }
		stops := make([][4]any, len(d.Stops))
		for i, p := range d.Stops {
			stops[i] = [4]any{p.Day, round(p.Lng), round(p.Lat), p.ID}
		}
		// json.Marshal escapes <, > and &, so this is safe inside a script element.
		b, err := json.Marshal(stops)
		if err != nil {
			s.fail(w, err)
			return
		}
		v.StopsJSON = template.JS(b)
	}
	s.render(w, http.StatusOK, "mapview", v)
}

// fillMap adds the day selector and the list under it.
func (s *server) fillMap(v *MapView, trip string, d album.MapData) {
	self := tripURL(trip) + "/map"
	here := carried(d.DayData)
	v.Days = dayChips(self, d.DayData)
	v.All = &DayChip{
		Top: "Whole", Number: "trip", Count: plural(len(d.Days), "day"), Label: "Whole trip", Active: v.WholeTrip,
		URL: at(self+"?view="+wholeTrip, here),
	}
	for i, day := range d.Days {
		if day.Date == d.At.Day {
			v.DayIndex = i
		}
		if v.WholeTrip {
			v.Days[i].Active = false
		}
	}
	if v.WholeTrip {
		located := make([]int, len(d.Days))
		for _, p := range d.Stops {
			located[p.Day]++
		}
		missing := 0
		for i, day := range d.Days {
			missing += day.Moments - located[i]
			summary := plural(day.Moments, "moment")
			if n := day.Moments - located[i]; n > 0 {
				summary += " · " + plural(n, "moment") + " without a location"
			}
			v.Rows = append(v.Rows, MapDayRow{Title: dayTitle(day), Summary: summary, URL: at(self, album.Where{Day: day.Date})})
		}
		v.Heading = "Whole trip"
		v.Summary = plural(d.Moments, "moment") + " · " + plural(len(d.Days), "day")
		if missing > 0 {
			v.Summary += " · " + plural(missing, "moment") + " without a location"
		}
		return
	}
	show := tripURL(trip) + "/show"
	day := selectedDay(d.DayData)
	v.Heading, v.Summary = dayTitle(day), plural(day.Moments, "moment")+" · "+plural(day.Photos, "photo")
	if day.Moments > 0 {
		v.PlayDayURL = at(tripURL(trip)+"/playback", album.Where{Day: day.Date}, "scope", scopeDay)
	}
	for _, m := range d.Items {
		pos := album.Where{Day: d.At.Day, Moment: m.ID}
		active := m.ID == d.At.Moment
		if active {
			pos.Photo = d.At.Photo
		}
		c := MapCard{
			ID: m.ID, Time: m.Time, Title: m.Title, Place: join(m.Place.Name, m.Place.City),
			CountLabel: plural(m.Stored+m.ExtraPhotos, "photo"), Active: active,
			URL: at(self, pos), ShowURL: at(show, pos), EditURL: editURL(trip, m.ID),
		}
		c.Lat, c.Lng, c.Located = album.Position(m.Place.Lat, m.Place.Lng)
		if len(m.Photos) > 0 {
			p := m.Photos[0]
			c.Cover, c.HasCover = album.Image{URL: p.URL, Thumb: p.Thumb, Position: m.ObjectPosition}, true
		}
		v.Cards = append(v.Cards, c)
	}
}
