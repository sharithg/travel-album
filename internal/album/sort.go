package album

import (
	"slices"
	"strings"
	"time"
)

// MomentGap is the longest pause between photos of the same moment.
const MomentGap = 90 * time.Minute

// AddPhoto adds an imported photo, sorting it into the day it was taken.
func (t *Trip) AddPhoto(p Photo) {
	if p.TakenAt != nil {
		p.Day = p.TakenAt.Format(DateLayout)
	}
	t.EnsureDay(p.Day)
	t.Photos = append(t.Photos, p)
}

// MovePhoto puts a photo on another day ("" = undated), taking it out of its
// moment. It reports false for an unknown photo.
func (t *Trip) MovePhoto(id, day string) bool {
	p := t.Photo(id)
	if p == nil {
		return false
	}
	if p.Day == day {
		return true
	}
	old := p.MomentID
	p.Day, p.MomentID = day, ""
	t.EnsureDay(day)
	t.tidyMoment(old)
	return true
}

// tidyMoment repairs a moment after it lost a photo. An emptied moment that the
// user never wrote anything on is removed.
func (t *Trip) tidyMoment(id string) {
	m := t.Moment(id)
	if m == nil {
		return
	}
	ps := t.MomentPhotos(id)
	if !slices.ContainsFunc(ps, func(p Photo) bool { return p.ID == m.CoverID }) {
		m.CoverID, m.Alt, m.ObjectPosition = "", "", ""
		if len(ps) > 0 {
			m.CoverID = ps[0].ID
		}
	}
	if len(ps) == 0 && m.ExtraPhotos == 0 && m.Caption == "" && m.Tip == "" && m.Verdict == VerdictNone && strings.HasPrefix(m.Title, autoTitle) {
		t.Moments = slices.DeleteFunc(t.Moments, func(x Moment) bool { return x.ID == id })
	}
}

const autoTitle = "Photos "

// Build turns dated photos that are in no moment into moments, grouping by day
// and by gaps of more than MomentGap. A photo close in time to an existing
// moment joins it. Running it again changes nothing.
func (t *Trip) Build() {
	var idx []int
	for i, p := range t.Photos {
		if p.MomentID == "" && p.Day != "" {
			idx = append(idx, i)
		}
	}
	at := func(p Photo) time.Time {
		if p.TakenAt == nil {
			return time.Time{}
		}
		return *p.TakenAt
	}
	slices.SortStableFunc(idx, func(a, b int) int {
		x, y := t.Photos[a], t.Photos[b]
		if c := strings.Compare(x.Day, y.Day); c != 0 {
			return c
		}
		return at(x).Compare(at(y))
	})
	// timed reports whether a photo's clock belongs to the day it is on; a
	// photo moved by hand keeps its time but no longer matches.
	timed := func(p Photo) bool { return p.TakenAt != nil && p.TakenAt.Format(DateLayout) == p.Day }
	near := func(p Photo) string {
		for _, q := range t.Photos {
			if q.MomentID == "" || q.Day != p.Day || timed(p) != timed(q) {
				continue
			}
			if !timed(p) || at(p).Sub(at(q)).Abs() <= MomentGap {
				// Untimed photos only join moments that were made from photos.
				if m := t.Moment(q.MomentID); m != nil && (timed(p) || m.Time == "") {
					return m.ID
				}
			}
		}
		return ""
	}
	for _, i := range idx {
		p := &t.Photos[i]
		t.EnsureDay(p.Day)
		if id := near(*p); id != "" {
			p.MomentID = id
			continue
		}
		m := Moment{ID: NewID(), Day: p.Day, CoverID: p.ID, Place: Place{Category: CategorySights}}
		if timed(*p) {
			m.Time = p.TakenAt.Format(TimeLayout)
			m.Title = autoTitle + "at " + m.Time
		} else {
			d, _ := time.Parse(DateLayout, p.Day)
			m.Title = autoTitle + "from " + d.Format("Mon 2")
		}
		if p.Lat != nil && p.Lng != nil {
			lat, lng := *p.Lat, *p.Lng
			m.Place.Lat, m.Place.Lng, m.PlaceFromPhoto = &lat, &lng, true
		}
		p.MomentID = m.ID
		t.Moments = append(t.Moments, m)
	}
}
