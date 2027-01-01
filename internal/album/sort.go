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
	p.Day, p.MomentID, p.DayChosen = day, "", true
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
	timed := func(p Photo) bool {
		if p.TakenAt == nil {
			return false
		}
		var b [len(DateLayout)]byte
		return string(p.TakenAt.AppendFormat(b[:0], DateLayout)) == p.Day
	}
	// sorted holds, for each day, the photos already in a moment, in the order
	// of t.Photos, so thousands of photos are not searched one by one.
	sorted := map[string][]int{}
	for i, p := range t.Photos {
		if p.MomentID != "" {
			sorted[p.Day] = append(sorted[p.Day], i)
		}
	}
	moments := map[string]int{}
	for i, m := range t.Moments {
		moments[m.ID] = i
	}
	near := func(p Photo) string {
		for _, j := range sorted[p.Day] {
			q := t.Photos[j]
			if timed(p) != timed(q) {
				continue
			}
			if !timed(p) || at(p).Sub(at(q)).Abs() <= MomentGap {
				// Untimed photos only join moments that were made from photos.
				if k, ok := moments[q.MomentID]; ok && (timed(p) || t.Moments[k].Time == "") {
					return q.MomentID
				}
			}
		}
		return ""
	}
	join := func(i int, id string) {
		t.Photos[i].MomentID = id
		day := t.Photos[i].Day
		n, _ := slices.BinarySearch(sorted[day], i)
		sorted[day] = slices.Insert(sorted[day], n, i)
	}
	// locate gives a moment made here its position from the first of its photos
	// that has one.
	made := map[string]bool{}
	locate := func(m *Moment, p Photo) {
		if lat, lng, ok := Position(p.Lat, p.Lng); ok && m.Place.Lat == nil {
			m.Place.Lat, m.Place.Lng, m.PlaceFromPhoto = &lat, &lng, true
		}
	}
	for _, i := range idx {
		p := &t.Photos[i]
		t.EnsureDay(p.Day)
		if id := near(*p); id != "" {
			join(i, id)
			if made[id] {
				locate(t.Moment(id), *p)
			}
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
		locate(&m, *p)
		made[m.ID] = true
		moments[m.ID] = len(t.Moments)
		t.Moments = append(t.Moments, m)
		join(i, m.ID)
	}
}
