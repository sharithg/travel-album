package album

import (
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// How photos are grouped into moments.
const (
	// MomentGap is the longest pause between photos of the same moment.
	MomentGap = 90 * time.Minute
	// MomentSpan is how long a moment grows before it is split, or stops
	// taking photos that come after or before it.
	MomentSpan = 2 * time.Hour

	momentReach = 800.0            // metres; further than this is another place
	momentMove  = 15 * time.Minute // if it took at least this long to get there
	fewPause    = 45 * time.Minute // moments of one or two photos this close are merged
	nearTime    = 30 * time.Minute // of a moment that only has a written time
	pieceSpan   = 20 * time.Minute // shortest piece worth splitting off
)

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
	if len(ps) == 0 && m.ExtraPhotos == 0 && m.Caption == "" && m.Tip == "" && m.Verdict == VerdictNone && autoTitled(*m) {
		t.Moments = slices.DeleteFunc(t.Moments, func(x Moment) bool { return x.ID == id })
	}
}

// autoTitle names a moment made from photos taken at a time of day.
func autoTitle(day time.Weekday, at time.Time) (title, short string) {
	part := "Night"
	switch h := at.Hour(); {
	case h >= 5 && h < 12:
		part = "Morning"
	case h >= 12 && h < 14:
		part = "Midday"
	case h >= 14 && h < 18:
		part = "Afternoon"
	case h >= 18 && h < 22:
		part = "Evening"
	}
	return day.String() + " " + strings.ToLower(part), part
}

// autoTitled reports whether a moment still has the title it was made with.
func autoTitled(m Moment) bool {
	// Titles of moments made by earlier versions.
	if strings.HasPrefix(m.Title, "Photos at ") || strings.HasPrefix(m.Title, "Photos from ") {
		return true
	}
	d, err := time.Parse(DateLayout, m.Day)
	if err != nil {
		return false
	}
	title := strings.TrimPrefix(m.Title, "More of ")
	if title == "From "+d.Weekday().String() {
		return true
	}
	for _, h := range []int{2, 8, 12, 15, 19} {
		if t, _ := autoTitle(d.Weekday(), time.Date(0, 1, 1, h, 0, 0, 0, time.UTC)); t == title {
			return true
		}
	}
	return false
}

// clock is the time a photo was taken, if that belongs to the day it is on; a
// photo moved by hand keeps its time but no longer matches.
func clock(p Photo) (time.Time, bool) {
	if p.TakenAt == nil {
		return time.Time{}, false
	}
	var b [len(DateLayout)]byte
	return *p.TakenAt, string(p.TakenAt.AppendFormat(b[:0], DateLayout)) == p.Day
}

// spot is a position, if there is one.
type spot struct {
	lat, lng float64
	ok       bool
}

func spotOf(p Photo) spot {
	lat, lng, ok := Position(p.Lat, p.Lng)
	return spot{lat, lng, ok}
}

// far reports whether two known positions are different places.
func far(a, b spot) bool {
	if !a.ok || !b.ok {
		return false
	}
	const rad = math.Pi / 180
	x := (b.lng - a.lng) * rad * math.Cos((a.lat+b.lat)/2*rad)
	return math.Hypot(x, (b.lat-a.lat)*rad)*6371000 > momentReach
}

// together reports whether a photo a pause after another is of the same moment.
func together(pause time.Duration, a, b spot) bool {
	return pause <= MomentGap && (pause < momentMove || !far(a, b))
}

// stretch is the time a moment covers, and where it was at each end.
type stretch struct {
	id          string
	from, to    time.Time
	first, last spot
	written     bool // from the moment's time, not from photos
}

func (s *stretch) add(at time.Time, where spot) {
	if !at.After(s.from) {
		s.from = at
		if where.ok {
			s.first = where
		}
	}
	if !at.Before(s.to) {
		s.to = at
		if where.ok {
			s.last = where
		}
	}
	if !s.first.ok {
		s.first = where
	}
	if !s.last.ok {
		s.last = where
	}
}

// choose picks the moment that a photo joins, or nil.
func choose(all []*stretch, at time.Time, where spot) (best *stretch) {
	var least time.Duration
	for _, s := range all {
		var pause time.Duration
		var ok bool
		switch {
		case s.written:
			pause = at.Sub(s.from).Abs()
			ok = pause <= nearTime
		case !at.Before(s.from) && !at.After(s.to):
			ok = true
		case at.After(s.to):
			pause = at.Sub(s.to)
			ok = together(pause, s.last, where) && at.Sub(s.from) <= MomentSpan
		default:
			pause = s.from.Sub(at)
			ok = together(pause, s.first, where) && s.to.Sub(at) <= MomentSpan
		}
		if ok && (best == nil || pause < least) {
			best, least = s, pause
		}
	}
	return best
}

// split cuts a run of photos that lasts too long at its longest pause. Of equal
// pauses it takes the one that leaves pieces of even length.
func split(run []Photo) [][]Photo {
	at := func(i int) time.Time { return *run[i].TakenAt }
	end := len(run) - 1
	if end < 1 || at(end).Sub(at(0)) <= MomentSpan {
		return [][]Photo{run}
	}
	length := at(end).Sub(at(0))
	pieces := (length + MomentSpan - 1) / MomentSpan
	aim := at(0).Add(length * (pieces / 2) / pieces)
	best, bestRank := 0, -1
	var bestPause, bestOff time.Duration
	for i := 1; i <= end; i++ {
		rank := 0
		if at(i-1).Sub(at(0)) >= pieceSpan && at(end).Sub(at(i)) >= pieceSpan {
			rank = 1
		}
		pause, off := at(i).Sub(at(i-1)), at(i).Sub(aim).Abs()
		if rank > bestRank || rank == bestRank && (pause > bestPause || pause == bestPause && off < bestOff) {
			best, bestRank, bestPause, bestOff = i, rank, pause, off
		}
	}
	return append(split(run[:best]), split(run[best:])...)
}

// group divides one day's photos, in time order, into moments.
func group(photos []Photo) (out [][]Photo) {
	var runs [][]Photo
	start, last := 0, spot{}
	for i, p := range photos {
		where := spotOf(p)
		if i > 0 && !together(p.TakenAt.Sub(*photos[i-1].TakenAt), last, where) {
			runs = append(runs, photos[start:i])
			start, last = i, spot{}
		}
		if where.ok {
			last = where
		}
	}
	if len(photos) > 0 {
		runs = append(runs, photos[start:])
	}
	for _, run := range runs {
		for _, part := range split(run) {
			if n := len(out) - 1; n >= 0 && len(out[n]) <= 2 && len(part) <= 2 &&
				part[0].TakenAt.Sub(*out[n][len(out[n])-1].TakenAt) <= fewPause &&
				part[len(part)-1].TakenAt.Sub(*out[n][0].TakenAt) <= MomentSpan {
				out[n] = append(slices.Clip(out[n]), part...)
				continue
			}
			out = append(out, part)
		}
	}
	return out
}

// Build turns dated photos that are in no moment into moments, grouping by day,
// by pauses and by distance. A photo that falls within or close to an existing
// moment joins it. Nothing already in a moment moves. It returns how many photos
// it placed; running it again changes nothing.
func (t *Trip) Build() (placed int) {
	moments := map[string]int{}
	for i, m := range t.Moments {
		moments[m.ID] = i
	}
	waiting := map[string][]int{} // photos to place, by day
	stretches := map[string][]*stretch{}
	byMoment := map[string]*stretch{}
	loose := map[string]string{} // day to a moment holding photos without a time
	for i, p := range t.Photos {
		if p.MomentID == "" {
			if p.Day != "" {
				waiting[p.Day] = append(waiting[p.Day], i)
			}
			continue
		}
		k, ok := moments[p.MomentID]
		if !ok {
			continue
		}
		at, timed := clock(p)
		if !timed {
			if t.Moments[k].Time == "" && loose[p.Day] == "" {
				loose[p.Day] = p.MomentID
			}
			continue
		}
		s := byMoment[p.MomentID]
		if s == nil {
			s = &stretch{id: p.MomentID, from: at, to: at}
			byMoment[p.MomentID] = s
			stretches[p.Day] = append(stretches[p.Day], s)
		}
		s.add(at, spotOf(p))
	}
	// A moment written by hand, or without camera times, has only its time.
	for _, m := range t.Moments {
		if byMoment[m.ID] != nil {
			continue
		}
		if at, err := time.Parse(DateLayout+" "+TimeLayout, m.Day+" "+m.Time); err == nil {
			lat, lng, ok := Position(m.Place.Lat, m.Place.Lng)
			where := spot{lat, lng, ok}
			stretches[m.Day] = append(stretches[m.Day], &stretch{id: m.ID, from: at, to: at, first: where, last: where, written: true})
		}
	}

	// locate gives a moment made here its position from the first of its photos
	// that has one.
	made := map[string]bool{}
	titles := map[string]bool{}
	for _, m := range t.Moments {
		titles[m.Day+"/"+m.Title] = true
	}
	index := make(map[string]int, len(t.Photos))
	for i, p := range t.Photos {
		index[p.ID] = i
	}
	join := func(id string, photos ...Photo) {
		for _, p := range photos {
			t.Photos[index[p.ID]].MomentID = id
			placed++
			m := &t.Moments[moments[id]]
			if lat, lng, ok := Position(p.Lat, p.Lng); ok && made[id] && m.Place.Lat == nil {
				m.Place.Lat, m.Place.Lng, m.PlaceFromPhoto = &lat, &lng, true
			}
		}
		if m := &t.Moments[moments[id]]; m.CoverID == "" && len(photos) > 0 {
			m.CoverID = photos[0].ID
		}
	}
	add := func(m Moment) string {
		m.ID, m.Place.Category = NewID(), CategorySights
		if titles[m.Day+"/"+m.Title] {
			m.Title = "More of " + m.Title
		}
		titles[m.Day+"/"+m.Title] = true
		made[m.ID] = true
		moments[m.ID] = len(t.Moments)
		t.Moments = append(t.Moments, m)
		return m.ID
	}

	days := slices.Sorted(maps.Keys(waiting))
	for _, day := range days {
		t.EnsureDay(day)
		date, err := time.Parse(DateLayout, day)
		if err != nil {
			continue
		}
		var timed, untimed []Photo
		for _, i := range waiting[day] {
			if _, ok := clock(t.Photos[i]); ok {
				timed = append(timed, t.Photos[i])
			} else {
				untimed = append(untimed, t.Photos[i])
			}
		}
		slices.SortStableFunc(timed, func(a, b Photo) int { return a.TakenAt.Compare(*b.TakenAt) })
		var rest []Photo
		for _, p := range timed {
			if s := choose(stretches[day], *p.TakenAt, spotOf(p)); s != nil {
				join(s.id, p)
				if !s.written {
					s.add(*p.TakenAt, spotOf(p))
				}
			} else {
				rest = append(rest, p)
			}
		}
		for _, g := range group(rest) {
			at := *g[0].TakenAt
			title, short := autoTitle(date.Weekday(), at)
			join(add(Moment{Day: day, Time: at.Format(TimeLayout), Title: title, ShortTitle: short}), g...)
		}
		if len(untimed) > 0 {
			id := loose[day]
			if id == "" {
				id = add(Moment{Day: day, Title: "From " + date.Weekday().String(), ShortTitle: date.Weekday().String()})
			}
			join(id, untimed...)
		}
	}
	return placed
}
