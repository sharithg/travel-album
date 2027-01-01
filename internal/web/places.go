package web

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"travel-album/internal/album"
)

// allDays is the query value of days that lifts the selected day.
const allDays = "all"

// places shows the moments with a verdict, of the selected day or of every day.
func (s *server) places(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("trip")
	q := r.URL.Query()
	all := q.Get("days") == allDays
	d, err := s.store.SavedPlaces(r.Context(), id, positionOf(r), all)
	if err != nil {
		s.fail(w, err)
		return
	}
	all = all || d.At.Day == "" // a trip without days has nothing to choose
	here := carried(d.DayData)
	v := PlacesView{Page: s.page("places", d.Name+": saved places"), Head: albumHead(id, d.DayData, "Saved places")}
	v.Album = true
	v.Trip = links(album.Trip{ID: id, Name: d.Name, Accent: d.Accent})

	filter := album.Category(q.Get("category"))
	if !slices.Contains(album.Categories, filter) {
		filter = ""
	}
	// self is the page with a category and the scope, without a position.
	self := func(c album.Category, everyDay bool) string {
		var more []string
		if c != "" {
			more = append(more, "category", string(c))
		}
		if everyDay {
			more = append(more, "days", allDays)
		}
		return at(v.Trip.PlacesURL, album.Where{}, more...)
	}
	scoped := all && len(d.Days) > 0
	v.Tabs = []Tab{{Label: "All", URL: at(self("", scoped), here), Active: filter == ""}}
	for _, c := range album.Categories {
		v.Tabs = append(v.Tabs, Tab{Label: string(c), URL: at(self(c, scoped), here), Active: filter == c})
	}
	if len(d.Days) > 0 {
		v.Days = dayChips(self(filter, false), d.DayData)
		v.AllURL = at(self(filter, true), here)
		v.All = &DayChip{Top: "All", Number: "days", Count: plural(len(d.Days), "day"), URL: v.AllURL, Label: "All days", Active: all}
		if all {
			for i := range v.Days {
				v.Days[i].Active = false
			}
		} else {
			v.Scope = dayTitle(selectedDay(d.DayData))
		}
	}

	counts := map[string]int{}
	for _, m := range d.Moments {
		if m.Map != nil {
			counts[m.Map.Cluster]++
		}
		if filter != "" && m.Place.Category != filter {
			continue
		}
		name := m.Place.ListName
		if name == "" {
			name = m.Place.Name
		}
		if name == "" {
			name = m.Title
		}
		p := PlaceRow{
			MomentID: m.ID, Name: name, City: m.Place.City, Category: m.Place.Category,
			Verdict: strings.ToLower(m.Verdict.Label()), VerdictKey: m.Verdict, Tip: m.Tip, EditURL: editURL(id, m.ID),
		}
		if m.Cover.URL != "" {
			p.Image, p.HasImage = album.Image{URL: m.Cover.URL, Thumb: m.Cover.Thumb, Position: m.ObjectPosition}, true
		}
		v.Places = append(v.Places, p)
	}
	if d.Map != nil {
		v.HasMap, v.MapRoute = true, d.Map.PlacesRoute
		var said []string
		for _, c := range d.Map.Clusters {
			if n := counts[c.Name]; n > 0 {
				v.Pins = append(v.Pins, Pin{X: c.X, Y: c.Y, Count: n, Label: c.Name, LabelX: c.LabelX, LabelY: c.LabelY, Anchor: c.Anchor})
				said = append(said, fmt.Sprintf("%d in %s", n, c.Name))
			}
		}
		v.MapAria = "Map of saved places: " + strings.Join(said, ", ")
	}
	s.render(w, http.StatusOK, "places", v)
}
