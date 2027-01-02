package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/match"
)

func TestPlaybackOf(t *testing.T) {
	for query, want := range map[string]string{
		"":                                    "complete trip 0",
		"mode=story&scope=day&speed=8":        "story day 8",
		"mode=highlights&scope=moment":        "highlights moment 0",
		"mode=Story&scope=week&speed=4":       "complete trip 0",
		"mode=<script>&speed=-3&scope=":       "complete trip 0",
		"mode=complete&scope=trip&speed=3000": "complete trip 0",
	} {
		q, _ := url.ParseQuery(query)
		p := playbackOf(q)
		if got := fmt.Sprintf("%s %s %d", p.Mode, p.Scope, p.Speed); got != want {
			t.Error(query, got)
		}
	}
	for _, c := range []struct {
		n, speed int
		want     string
	}{{0, 5, "0 sec"}, {11, 5, "55 sec"}, {12, 5, "1 min"}, {214, 5, "18 min"}, {1200, 3, "1 hr"}, {1000, 5, "1 hr 23 min"}} {
		if got := duration(c.n, c.speed); got != c.want {
			t.Error(c, got)
		}
	}
}

// modeTrip has two days: a moment of 30 photos, one of 2 and 1 photo in no
// moment on the first, and moments of 10, 1 and 2 on the second.
func modeTrip(a app) (album.Trip, []album.Moment) {
	a.t.Helper()
	ctx := context.Background()
	trip, err := a.store.Create(ctx, album.Trip{Name: "Modes"})
	if err != nil {
		a.t.Fatal(err)
	}
	first := time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)
	err = a.store.Update(ctx, trip.ID, func(tr *album.Trip) error {
		add := func(prefix string, n int, from time.Time) {
			for i := range n {
				at := from.Add(time.Duration(i) * time.Minute)
				id := fmt.Sprintf("%s%02d", prefix, i)
				tr.AddPhoto(album.Photo{ID: id, URL: "/uploads/" + id + ".jpg", TakenAt: &at})
			}
		}
		add("a", 30, first)
		add("b", 2, first.Add(6*time.Hour))
		add("c", 10, first.Add(24*time.Hour))
		add("d", 1, first.Add(30*time.Hour))
		add("e", 2, first.Add(33*time.Hour))
		tr.Build()
		add("z", 1, first.Add(9*time.Hour))
		return nil
	})
	if err != nil {
		a.t.Fatal(err)
	}
	trip = a.trip(trip.ID)
	ms := trip.OrderedMoments()
	if len(ms) != 5 {
		a.t.Fatal(len(ms), "moments")
	}
	return trip, ms
}

func (a app) photoIDs(path string) []string {
	a.t.Helper()
	var p PhotoPage
	if err := json.Unmarshal([]byte(a.get(path, 200)), &p); err != nil {
		a.t.Fatal(err)
	}
	var ids []string
	for _, x := range p.Photos {
		ids = append(ids, x.ID)
	}
	return ids
}

func TestPlaybackModes(t *testing.T) {
	a := newApp(t)
	_, ms := modeTrip(a)
	u := "/trips/modes"

	// The day endpoint and the slideshow page agree on what a mode shows.
	for _, mode := range []string{"highlights", "story", "complete"} {
		slides := a.slides(u + "/show?mode=" + mode)
		if len(slides) != 6 {
			t.Fatal(mode, len(slides))
		}
		for _, s := range slides {
			got := a.photoIDs(u + "/moments/" + s.ID + "/photos?mode=" + mode)
			if !s.Skip && len(got) != s.Count {
				t.Error(mode, s.ID, got, s.Count)
			}
		}
	}
	counts := func(mode string) (out []int) {
		for _, s := range a.slides(u + "/show?mode=" + mode) {
			out = append(out, s.Picked)
		}
		return out
	}
	// The first day's 33 photos have 5 highlights, the second's 13 have 2, so
	// one of its moments has none.
	for mode, want := range map[string]string{"complete": "[30 2 1 10 1 2]", "story": "[7 2 1 5 1 2]", "highlights": "[3 1 1 1 0 1]"} {
		if got := fmt.Sprint(counts(mode)); got != want {
			t.Error(mode, got, "want", want)
		}
	}

	// The form says how many photos and how long, for each scope.
	body := a.get(u+"/playback?m="+ms[0].ID+"&scope=moment&speed=8&mode=highlights", 200)
	for _, want := range []string{
		`value="highlights" checked data-moment="3" data-day="5" data-trip="7"`,
		`value="story" data-moment="7" data-day="10" data-trip="18"`,
		`value="complete" data-moment="30" data-day="33" data-trip="46"`,
		`>30 photos<`, `>4 min<`, `value="moment" selected`, `value="8" selected`,
	} {
		if !strings.Contains(body, want) {
			t.Error("form lacks", want)
		}
	}
	if body := a.get(u+"/playback", 200); !strings.Contains(body, `value="story" checked`) || !strings.Contains(body, `value="day" selected`) || !strings.Contains(body, `value="5" selected`) {
		t.Error("the form's own choices")
	}

	// Playing from it: a moment or day goes to the show, the trip to the opener.
	where := func(query string) string {
		w := a.do(httptest.NewRequest("GET", u+"/playback?"+query, nil))
		if w.Code != 303 {
			t.Fatal(query, w.Code)
		}
		return w.Header().Get("Location")
	}
	day := "2026-05-13"
	for query, want := range map[string]string{
		"go=1&mode=story&scope=day&speed=3&day=" + day:          u + "/show?day=" + day + "&mode=story&play=1&scope=day&speed=3",
		"go=1&mode=complete&scope=moment&speed=5&m=" + ms[2].ID: u + "/show?day=" + day + "&m=" + ms[2].ID + "&mode=complete&play=1&scope=moment&speed=5",
		"go=1&mode=highlights&scope=trip&speed=8&day=" + day:    u + "/open?mode=highlights&scope=trip&speed=8",
	} {
		if got := where(query); got != want {
			t.Error(query, got)
		}
	}
	start := html.UnescapeString(a.get(u+"/open?mode=highlights&scope=trip&speed=8", 200))
	if !strings.Contains(start, `href="`+u+`/show?mode=highlights&play=1&scope=trip&speed=8"`) {
		t.Error("the opener does not start the chosen playback")
	}
	if !strings.Contains(a.get(u+"/open", 200), `href="`+u+`/show"`) {
		t.Error("plain opener")
	}
}

func TestOutsideSelection(t *testing.T) {
	a := newApp(t)
	_, ms := modeTrip(a)
	u := "/trips/modes"
	one := u + "/moments/" + ms[0].ID + "/photos?mode=story"
	picks := a.photoIDs(one)
	var out string
	for i := range 30 {
		if id := fmt.Sprintf("a%02d", i); !strings.Contains(strings.Join(picks, " "), id) {
			out = id
			break
		}
	}
	if with := a.photoIDs(one + "&with=" + out); len(with) != len(picks)+1 || !strings.Contains(strings.Join(with, " "), out) {
		t.Fatal(out, with)
	}
	body := html.UnescapeString(a.get(u+"/show?mode=story&p="+out, 200))
	for _, want := range []string{
		`src="/uploads/` + out + `.jpg"`, `/ ` + strconv.Itoa(len(picks)+1) + ` photos<`, `>All 30 photos</a>`,
		`/show?day=2026-05-12&m=` + ms[0].ID + `&p=` + out + `">All`, `"with":"` + out + `"`,
	} {
		if !strings.Contains(strings.ReplaceAll(body, `\u0026`, "&"), want) {
			t.Error("lacks", want)
		}
	}
	// A moment Highlights passes over still opens, on its cover, and stepping
	// goes round it.
	slides := a.slides(u + "/show?mode=highlights")
	passed := slides[4]
	if !passed.Skip || passed.Count != 1 || passed.ID != ms[3].ID {
		t.Fatal(passed)
	}
	if body := a.get(u+"/show?mode=highlights&m="+passed.ID, 200); !strings.Contains(body, `src="/uploads/d00.jpg"`) {
		t.Error("the passed over moment does not open")
	}
	next := regexp.MustCompile(`data-go="next-moment"[^>]*href="([^"]*)"`)
	got := next.FindStringSubmatch(a.get(u+"/show?mode=highlights&m="+ms[2].ID, 200))
	if got == nil || !strings.Contains(got[1], ms[4].ID) {
		t.Error("next moment:", got)
	}
	a.get(u+"/moments/loose~2026-05-12/photos", 200)
	for _, bad := range []string{"loose~", "loose~x", "loose~2030-01-01", "nope", "%00"} {
		a.get(u+"/moments/"+bad+"/photos", 404)
	}
}

// Only a photo measured as 0 with nothing in its thumb is blank, and Highlights
// passes it over.
func TestStoredBlank(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	trip, err := a.store.Create(ctx, album.Trip{Name: "Dark"})
	if err != nil {
		t.Fatal(err)
	}
	black := make([]byte, match.ThumbLen)
	foggy := make([]byte, match.ThumbLen)
	for i := range match.Side * match.Side {
		foggy[i] = byte(160 + i/match.Side/4)
	}
	ids := []string{"black", "fog", "unmeasured", "unread"}
	for i, print := range []match.Print{{Thumb: black}, {Thumb: foggy}, {Thumb: black}, {}} {
		at := time.Date(2026, 5, 12, 9, i, 0, 0, time.UTC)
		print.Width, print.Height = 4000, 3000
		_, err := a.store.Admit(ctx, trip.ID, album.Incoming{
			Photo: album.Photo{ID: ids[i], URL: "/uploads/" + ids[i] + ".jpg", TakenAt: &at, Day: "2026-05-12"},
			Print: print, Force: true, Source: album.SourceDevice,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	a.exec(`UPDATE photo_prints SET sharpness = NULL WHERE photo_id = 'unmeasured'`)
	looks, err := a.store.Looks(ctx, trip.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if got := looks[id].Blank; got != (id == "black") {
			t.Error(id, "blank:", got)
		}
	}
	if err := a.store.BuildTimeline(ctx, trip.ID, false); err != nil {
		t.Fatal(err)
	}
	moment := a.trip(trip.ID).Moments[0]
	got := a.photoIDs("/trips/" + trip.ID + "/moments/" + moment.ID + "/photos?mode=highlights")
	if len(got) != 1 || got[0] == "black" {
		t.Error("highlights:", got)
	}
}

// Stored prints and pairs keep look-alikes out of Story.
func TestStoredLooks(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	trip, err := a.store.Create(ctx, album.Trip{Name: "Alike"})
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"one", "two"} {
		at := time.Date(2026, 5, 12, 9, i*30, 0, 0, time.UTC)
		_, err := a.store.Admit(ctx, trip.ID, album.Incoming{
			Photo: album.Photo{ID: id, URL: "/uploads/" + id + ".jpg", TakenAt: &at, Day: "2026-05-12"},
			Print: match.Print{Width: 4000, Height: 3000, Thumb: make([]byte, match.ThumbLen), PHash: 1 << 63, DHash: 7, Sharpness: .05},
			Force: true, Source: album.SourceDevice,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	looks, err := a.store.Looks(ctx, trip.ID, []string{"one", "two"})
	if err != nil {
		t.Fatal(err)
	}
	if l := looks["one"]; !l.Hashed || l.PHash != 1<<63 || l.Width != 4000 || len(l.Like) != 1 || l.Like[0] != "two" {
		t.Fatalf("%+v", looks)
	}
	if err := a.store.BuildTimeline(ctx, trip.ID, false); err != nil {
		t.Fatal(err)
	}
	picked := 0
	for _, s := range a.slides("/trips/alike/show?mode=story") {
		picked += s.Picked
	}
	if n := len(a.trip(trip.ID).Moments); picked != n {
		t.Error("look-alikes both shown:", picked, "in", n, "moments")
	}
}
