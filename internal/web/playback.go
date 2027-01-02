package web

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"travel-album/internal/album"
	"travel-album/internal/pick"
)

// Playback: how a slideshow plays, which photos each mode shows, and the "Play
// slideshow" form.

// How far a show plays before it stops.
const (
	scopeMoment = "moment"
	scopeDay    = "day"
	scopeTrip   = "trip"
)

var speeds = []int{3, 5, 8} // seconds a photo

const defaultSpeed = 5

// Playback is the mode, scope and speed an address asks for.
type Playback struct {
	Mode  pick.Mode
	Scope string
	Speed int // 0 = not asked for
}

// playbackOf reads an address. Anything unknown is passed over: every photo,
// the whole trip and the speed the browser remembers.
func playbackOf(q url.Values) Playback {
	p := Playback{Mode: pick.Complete, Scope: scopeTrip}
	if m := pick.Mode(q.Get("mode")); slices.Contains(pick.Modes, m) {
		p.Mode = m
	}
	if s := q.Get("scope"); s == scopeMoment || s == scopeDay {
		p.Scope = s
	}
	if n, err := strconv.Atoi(q.Get("speed")); err == nil && slices.Contains(speeds, n) {
		p.Speed = n
	}
	return p
}

// pairs are the parts of an address that differ from the defaults.
func (p Playback) pairs() []string {
	var out []string
	if p.Mode != pick.Complete {
		out = append(out, "mode", string(p.Mode))
	}
	if p.Scope != scopeTrip {
		out = append(out, "scope", p.Scope)
	}
	if p.Speed != 0 {
		out = append(out, "speed", strconv.Itoa(p.Speed))
	}
	return out
}

// group is one slide's photos: a moment's, or those of a day in no moment.
type group struct {
	ID     string
	Day    string
	Moment album.Moment
	Loose  bool
	Photos []album.Photo // as taken
	Cover  int           // index in Photos, or -1
	Picks  []int         // indexes the mode shows
}

// skipped reports a moment with photos of which the mode shows none.
func (g group) skipped() bool { return len(g.Photos) > 0 && len(g.Picks) == 0 }

// shown is what plays of the group: the picks, and the photo asked for even if
// the mode leaves it out. A skipped moment that is opened shows its cover.
func (g group) shown(with string) []int {
	list := slices.Clone(g.Picks)
	if k := g.index(with); k >= 0 && !slices.Contains(list, k) {
		list = append(list, k)
		slices.Sort(list)
	}
	if len(list) == 0 && len(g.Photos) > 0 {
		list = []int{max(0, g.Cover)}
	}
	return list
}

func (g group) index(photo string) int {
	return slices.IndexFunc(g.Photos, func(p album.Photo) bool { return p.ID == photo })
}

func byTime(a, b album.Photo) int {
	if a.TakenAt == nil || b.TakenAt == nil {
		return boolInt(a.TakenAt == nil) - boolInt(b.TakenAt == nil)
	}
	return a.TakenAt.Compare(*b.TakenAt)
}

// groupsOf lays a trip out as the slideshow plays it: each day's moments, then
// the day's photos in no moment. With loose false those are left out. Undated
// photos are not on the timeline, and so not in the show.
func groupsOf(t album.Trip, loose bool) []group {
	photos := map[string][]album.Photo{}
	for _, p := range t.Photos {
		id := p.MomentID
		if id == "" && p.Day != "" {
			// Seed trips hold cover art that is not waiting for a moment.
			if !loose || t.ListDots > 0 && !strings.HasPrefix(p.URL, "/uploads/") {
				continue
			}
			id = album.LooseID(p.Day)
		}
		photos[id] = append(photos[id], p)
	}
	add := func(out []group, g group) []group {
		ps := photos[g.ID]
		// The cover is the one chosen, else the first added.
		cover := ""
		if len(ps) > 0 && !g.Loose {
			cover = ps[0].ID
			if slices.ContainsFunc(ps, func(p album.Photo) bool { return p.ID == g.Moment.CoverID }) {
				cover = g.Moment.CoverID
			}
		}
		slices.SortStableFunc(ps, byTime)
		g.Photos = ps
		g.Cover = slices.IndexFunc(ps, func(p album.Photo) bool { return p.ID == cover })
		return append(out, g)
	}
	var out []group
	for _, d := range t.Days {
		for _, m := range t.DayMoments(d.Date) {
			out = add(out, group{ID: m.ID, Day: d.Date, Moment: m})
		}
		if id := album.LooseID(d.Date); len(photos[id]) > 0 {
			out = add(out, group{ID: id, Day: d.Date, Loose: true,
				Moment: album.Moment{ID: id, Day: d.Date, Title: "Not in a moment yet", ShortTitle: "Not in a moment"}})
		}
	}
	return out
}

// choosePhotos fills in what each group shows in a mode. looks may be nil for
// Complete.
func choosePhotos(mode pick.Mode, groups []group, looks map[string]album.Look) {
	moments := make([]pick.Moment, len(groups))
	for i, g := range groups {
		m := pick.Moment{Day: g.Day, Loose: g.Loose, Cover: g.Cover, Photos: make([]pick.Photo, len(g.Photos))}
		for k, p := range g.Photos {
			l := looks[p.ID]
			m.Photos[k] = pick.Photo{ID: p.ID, TakenAt: p.TakenAt, Width: l.Width, Height: l.Height,
				Hashed: l.Hashed, PHash: l.PHash, DHash: l.DHash, Like: l.Like,
				Favourite: p.Favourite, Sharpness: l.Sharpness, Blank: l.Blank}
		}
		moments[i] = m
	}
	for i, picks := range pick.Select(mode, moments) {
		groups[i].Picks = picks
	}
}

// looks reads what choosing needs of the named photos (nil = all of the trip).
// Complete needs nothing.
func (s *server) looks(ctx context.Context, trip string, mode pick.Mode, ids []string) (map[string]album.Look, error) {
	if mode == pick.Complete {
		return nil, nil
	}
	return s.store.Looks(ctx, trip, ids)
}

// duration says how long n photos take: "45 sec", "8 min", "1 hr 5 min".
func duration(n, speed int) string {
	sec := n * speed
	if sec < 60 {
		return fmt.Sprintf("%d sec", sec)
	}
	m := (sec + 30) / 60
	switch {
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d hr", m/60)
	}
	return fmt.Sprintf("%d hr %d min", m/60, m%60)
}

// ModeOption is one mode of the form, with how many photos each scope gives.
type ModeOption struct {
	Key, Name, About          string
	Checked                   bool
	Moment, Day, Trip         int
	CountLabel, DurationLabel string // for the chosen scope and speed
}

// PlaybackView is GET /trips/{trip}/playback[?day=&m=&p=&mode=&scope=&speed=].
type PlaybackView struct {
	Page
	Trip     TripLinks
	Theme    ThemeStyle
	Options  []ModeOption
	Scope    string
	Speed    int
	Speeds   []int
	At       album.Where
	Where    string // "Thu 14 May · Pena Palace"
	Asked    bool   // the address names the mode
	Timed    bool   // and the speed
	CloseURL string
}

var modeText = map[pick.Mode][2]string{
	pick.Highlights: {"Highlights", "A quick selection from every day"},
	pick.Story:      {"Story", "A curated journey through every moment"},
	pick.Complete:   {"Complete album", "Every photo in chronological order"},
}

// playback is the "Play slideshow" form. Sent with go, it starts the show: the
// whole trip by way of the opener.
func (s *server) playback(w http.ResponseWriter, r *http.Request, t album.Trip) {
	q := r.URL.Query()
	play := playbackOf(q)
	// The form's own choices: Story of the selected day.
	if q.Get("mode") == "" {
		play.Mode = pick.Story
	}
	if q.Get("scope") != scopeTrip && play.Scope == scopeTrip {
		play.Scope = scopeDay
	}
	speed := cmp.Or(play.Speed, defaultSpeed)
	v := PlaybackView{
		Page: s.page("playback", t.Name+": play slideshow"), Trip: links(t), Theme: themeStyle(t.Theme),
		Scope: play.Scope, Speed: speed, Speeds: speeds, Asked: q.Get("mode") != "", Timed: play.Speed != 0,
	}

	groups := groupsOf(t, len(t.Moments) > 0)
	cur, photo := 0, ""
	if len(groups) > 0 {
		choosePhotos(pick.Complete, groups, nil)
		cur, photo = position(t, groups, q)
		g := groups[cur]
		v.At = album.Where{Day: g.Day, Moment: g.ID, Photo: photo}
		v.Where = join(dayFormat(g.Day, "Mon 2 January"), g.Moment.Title)
	}
	v.CloseURL = at(v.Trip.TimelineURL, v.At)

	if q.Get("go") != "" {
		if q.Get("scope") == scopeTrip {
			play.Scope = scopeTrip
		}
		s.start(w, r, v, play, speed)
		return
	}

	looks, err := s.looks(r.Context(), t.ID, pick.Story, nil)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, mode := range pick.Modes {
		choosePhotos(mode, groups, looks)
		o := ModeOption{Key: string(mode), Name: modeText[mode][0], About: modeText[mode][1], Checked: mode == play.Mode}
		for i, g := range groups {
			n := len(g.Picks)
			o.Trip += n
			if g.Day == groups[cur].Day {
				o.Day += n
			}
			if i == cur {
				o.Moment = len(g.shown(""))
			}
		}
		n := map[string]int{scopeMoment: o.Moment, scopeDay: o.Day, scopeTrip: o.Trip}[play.Scope]
		o.CountLabel, o.DurationLabel = plural(n, "photo"), duration(n, speed)
		v.Options = append(v.Options, o)
	}
	s.render(w, http.StatusOK, "playback", v)
}

// start sends the form's choices on to the show.
func (s *server) start(w http.ResponseWriter, r *http.Request, v PlaybackView, play Playback, speed int) {
	more := []string{"mode", string(play.Mode), "scope", play.Scope, "speed", strconv.Itoa(speed)}
	if play.Scope == scopeTrip {
		redirect(w, r, at(v.Trip.OpenURL, album.Where{}, more...))
		return
	}
	where := album.Where{Day: v.At.Day}
	if play.Scope == scopeMoment {
		where.Moment = v.At.Moment
	}
	redirect(w, r, at(v.Trip.ShowURL, where, append(more, "play", "1")...))
}

// startURL is where the opener's button goes: into the playback chosen for the
// whole trip, if one was.
func startURL(show string, q url.Values) string {
	if q.Get("mode") == "" {
		return show
	}
	play := playbackOf(q)
	return at(show, album.Where{}, "mode", string(play.Mode), "scope", scopeTrip,
		"speed", strconv.Itoa(cmp.Or(play.Speed, defaultSpeed)), "play", "1")
}
