package album

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"travel-album/internal/geo"
)

// Who wrote a moment's title. The zero value is a title from before this was
// recorded.
const (
	TitleUnknown = ""
	TitleAuto    = "auto"
	TitleUser    = "user"
)

// A moment whose first and last photos are in differently named places this far
// apart was a journey.
const journeyKm = 25.0

// whereabouts is the named places a moment was in.
type whereabouts struct {
	from, to string // to is set only for a journey
}

// findWhereabouts names where a moment with these photos was. A position a person gave
// the moment wins over those of the photos.
func findWhereabouts(m Moment, photos []Photo) (w whereabouts, ok bool) {
	lat, lng, placed := Position(m.Place.Lat, m.Place.Lng)
	if placed && !m.PlaceFromPhoto {
		p, ok := geo.Lookup(lat, lng)
		return whereabouts{from: p.Name}, ok
	}
	photos = slices.Clone(photos)
	slices.SortStableFunc(photos, func(a, b Photo) int {
		if a.TakenAt == nil || b.TakenAt == nil {
			return 0
		}
		return a.TakenAt.Compare(*b.TakenAt)
	})
	type named struct {
		name     string
		lat, lng float64
	}
	var first, last *named
	for _, p := range photos {
		a, o, ok := Position(p.Lat, p.Lng)
		if !ok {
			continue
		}
		if found, ok := geo.Lookup(a, o); ok {
			last = &named{found.Name, a, o}
			if first == nil {
				first = last
			}
		}
	}
	if first == nil {
		if !placed {
			return whereabouts{}, false
		}
		p, ok := geo.Lookup(lat, lng)
		return whereabouts{from: p.Name}, ok
	}
	w.from = first.name
	if first.name != last.name && geo.Distance(first.lat, first.lng, last.lat, last.lng) >= journeyKm {
		w.to = last.name
	}
	return w, true
}

// placeTitles are the titles a moment in a known place may take, best first.
func placeTitles(day time.Weekday, clock string, w whereabouts) []string {
	// What to call the part of the day a first and a second and third time.
	words := []string{day.String()}
	if at, err := time.Parse(TimeLayout, clock); err == nil {
		_, part := autoTitle(day, at)
		lower := strings.ToLower(part)
		words = []string{part, "Later that " + lower, "More of the " + lower}
		if part == "Midday" {
			words = []string{part, "Lunchtime", "More of midday"}
		}
	}
	var out []string
	if w.to != "" {
		journey := "from " + w.from + " to " + w.to
		out = append(out, "From "+w.from+" to "+w.to)
		for _, word := range words {
			out = append(out, word+" "+journey)
		}
	} else {
		for _, word := range words {
			out = append(out, word+" in "+w.from)
		}
	}
	if clock != "" {
		out = append(out, out[0]+", "+clock)
	}
	return out
}

// pick returns the first title no other moment of the day has, or else the last.
func (t Trip) pick(m Moment, titles []string) string {
	for _, title := range titles {
		if !slices.ContainsFunc(t.Moments, func(o Moment) bool {
			return o.ID != m.ID && o.Day == m.Day && strings.EqualFold(o.Title, title)
		}) {
			return title
		}
	}
	return titles[len(titles)-1]
}

// placeTitle is the title for a moment from where it was, and false if that is
// not known.
func (t Trip) placeTitle(m Moment, photos []Photo) (string, bool) {
	d, err := time.Parse(DateLayout, m.Day)
	if err != nil {
		return "", false
	}
	w, ok := findWhereabouts(m, photos)
	if !ok {
		return "", false
	}
	return t.pick(m, placeTitles(d.Weekday(), m.Time, w)), true
}

// SuggestedTitle is the title the app would give a moment from where it was. It
// reports false if the place is not known or the moment already has that title.
func (t Trip) SuggestedTitle(m Moment) (string, bool) {
	title, ok := t.placeTitle(m, t.MomentPhotos(m.ID))
	return title, ok && title != m.Title
}

// fillCity records the town of a moment that no person has put a place on.
func fillCity(m *Moment) {
	if m.Place.City != "" || m.Place.Name != "" {
		return
	}
	if lat, lng, ok := Position(m.Place.Lat, m.Place.Lng); ok {
		if p, ok := geo.Lookup(lat, lng); ok {
			m.Place.City = p.Name
		}
	}
}

// generated reports whether a moment's title is exactly one that earlier
// versions of the app would have made for it.
func generated(m Moment) bool {
	d, err := time.Parse(DateLayout, m.Day)
	if err != nil {
		return false
	}
	if m.Time != "" && m.Title == "Photos at "+m.Time || m.Time == "" && m.Title == "Photos from "+d.Format("Mon 2") {
		return true
	}
	title := strings.TrimPrefix(m.Title, "More of ")
	if m.Time == "" {
		return title == "From "+d.Weekday().String()
	}
	at, err := time.Parse(TimeLayout, m.Time)
	if err != nil {
		return false
	}
	want, _ := autoTitle(d.Weekday(), at)
	return title == want
}

// genericTitle replaces a title of the oldest style, for a moment in no known
// place, with the one the app would give it now.
func (t Trip) genericTitle(m Moment) (title, short string, ok bool) {
	d, err := time.Parse(DateLayout, m.Day)
	if err != nil || !strings.HasPrefix(m.Title, "Photos ") {
		return "", "", false
	}
	title, short = "From "+d.Weekday().String(), d.Weekday().String()
	if at, err := time.Parse(TimeLayout, m.Time); err == nil {
		title, short = autoTitle(d.Weekday(), at)
	}
	titles := []string{title, "More of " + title}
	if m.Time != "" {
		titles = append(titles, title+", "+m.Time)
	}
	// Only untimed moments, or several of one minute, get as far as a number.
	for n := 2; n <= len(t.Moments)+1; n++ {
		titles = append(titles, fmt.Sprintf("%s (%d)", title, n))
	}
	return t.pick(m, titles), short, true
}

// retitle decides who wrote each title that has no record of it. One the app
// certainly made is renamed after its place, if that is known, or else brought
// up to the current style; any other is a person's and stays.
func (t *Trip) retitle() {
	var order []int
	for i, m := range t.Moments {
		if m.TitleSource == TitleUnknown {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		x, y := t.Moments[a], t.Moments[b]
		return strings.Compare(x.Day+" "+x.Time, y.Day+" "+y.Time)
	})
	for _, i := range order {
		m := &t.Moments[i]
		if !generated(*m) {
			m.TitleSource = TitleUser
			continue
		}
		m.TitleSource = TitleAuto
		photos := t.MomentPhotos(m.ID)
		title, ok := t.placeTitle(*m, photos)
		if !ok {
			if title, short, ok := t.genericTitle(*m); ok {
				m.Title = title
				if m.ShortTitle == "" {
					m.ShortTitle = short
				}
			}
			continue
		}
		m.Title = title
		// An older moment may have no position of its own yet.
		if m.Place.Lat == nil {
			for _, p := range photos {
				if lat, lng, ok := Position(p.Lat, p.Lng); ok {
					m.Place.Lat, m.Place.Lng, m.PlaceFromPhoto = &lat, &lng, true
					break
				}
			}
		}
		fillCity(m)
	}
}

// UpgradeTitles renames moments made before titles named places, one trip at a
// time. A trip once done is not looked at again, so it is safe to repeat and to
// stop part way.
func (s *Store) UpgradeTitles(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT trip_id FROM moments WHERE title_source = ''`)
	if err != nil {
		return err
	}
	var ids []string
	var id string
	for rows.Next() {
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.Update(ctx, id, func(t *Trip) error { t.retitle(); return nil }); err != nil {
			return err
		}
	}
	return nil
}
