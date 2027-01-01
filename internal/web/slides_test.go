package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"travel-album/internal/album"
)

// showTrip has two days: three photos with the middle one as cover, then 500 the
// same afternoon, then one the next day.
func showTrip(a app) album.Trip {
	a.t.Helper()
	trip, err := a.store.Create(context.Background(), album.Trip{Name: "Big"})
	if err != nil {
		a.t.Fatal(err)
	}
	err = a.store.Update(context.Background(), trip.ID, func(tr *album.Trip) error {
		add := func(id string, at time.Time) {
			tr.AddPhoto(album.Photo{ID: id, URL: "/uploads/" + id + ".jpg", Thumb: "/uploads/" + id + "-small.jpg", TakenAt: &at})
		}
		morning := time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)
		add("c", morning.Add(2*time.Minute))
		add("a", morning)
		add("b", morning.Add(time.Minute))
		for i := range 500 {
			add(fmt.Sprintf("n%03d", i), morning.Add(8*time.Hour+time.Duration(i)*time.Second))
		}
		add("next", morning.Add(26*time.Hour))
		tr.Build()
		tr.Moments[0].CoverID = "b"
		return nil
	})
	if err != nil {
		a.t.Fatal(err)
	}
	return a.trip(trip.ID)
}

func TestSlidePhotoPages(t *testing.T) {
	a := newApp(t)
	tr := showTrip(a)
	ms := tr.OrderedMoments()
	page := func(m, query string) (PhotoPage, string) {
		var p PhotoPage
		if err := json.Unmarshal([]byte(a.get("/trips/big/moments/"+m+"/photos"+query, 200)), &p); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range p.Photos {
			ids = append(ids, x.ID)
		}
		return p, strings.Join(ids, " ")
	}
	if p, ids := page(ms[0].ID, ""); ids != "b a c" || p.Total != 3 || p.Photos[1].Thumb != "/uploads/a-small.jpg" {
		t.Fatal("cover first, then by time:", ids, p)
	}
	for query, from := range map[string]int{"": 0, "?from=59": 0, "?from=60": 60, "?from=499": 480, "?from=9999": 480, "?from=-1": 0, "?from=x": 0} {
		p, _ := page(ms[1].ID, query)
		if p.Total != 500 || p.From != from || len(p.Photos) != min(stripPage, 500-from) || p.Photos[0].ID != fmt.Sprintf("n%03d", from) {
			t.Error(query, p.Total, p.From, len(p.Photos))
		}
	}
	a.get("/trips/big/moments/nope/photos", 404)
}

func TestSlidePosition(t *testing.T) {
	a := newApp(t)
	tr := showTrip(a)
	ms := tr.OrderedMoments()
	one, two, three := ms[0].ID, ms[1].ID, ms[2].ID
	days := []string{ms[0].Day, ms[1].Day, ms[2].Day}
	q := func(k int, p string) string {
		v := url.Values{"day": {days[k]}, "m": {ms[k].ID}}
		if p != "" {
			v.Set("p", p)
		}
		return "?" + v.Encode()
	}
	href := func(step, to string) string {
		if to == "" {
			return `data-go="` + step + `" aria-label="` + map[string]string{"prev": "Previous", "next": "Next"}[step] + ` photo" title="` + map[string]string{"prev": "Previous", "next": "Next"}[step] + ` photo">`
		}
		return `href="` + to + `">`
	}
	for _, try := range []struct{ query, src, count, prev, next, close string }{
		{"", "b", "1 / 3 photos", "", q(0, "a"), q(0, "b")},
		{"?m=" + one + "&p=a", "a", "2 / 3 photos", q(0, "b"), q(0, "c"), q(0, "a")},
		{"?p=c", "c", "3 / 3 photos", q(0, "a"), q(1, ""), q(0, "c")},
		{"?m=" + two, "n000", "1 / 500 photos", q(0, "c"), q(1, "n001"), q(1, "n000")},
		{"?m=" + two + "&p=gone", "n000", "1 / 500 photos", q(0, "c"), q(1, "n001"), q(1, "n000")},
		{"?m=" + two + "&p=a", "n000", "1 / 500 photos", q(0, "c"), q(1, "n001"), q(1, "n000")},
		{"?m=nope&p=n250&day=x", "n250", "251 / 500 photos", q(1, "n249"), q(1, "n251"), q(1, "n250")},
		{"?day=" + days[2], "next", "1 / 1 photo", q(1, "n499"), "", q(2, "next")},
		{"?day=1999-01-01&m=&p=", "b", "1 / 3 photos", "", q(0, "a"), q(0, "b")},
	} {
		body := a.get("/trips/big/show"+try.query, 200)
		text := html.UnescapeString(body)
		for _, want := range []string{
			`src="/uploads/` + try.src + `.jpg"`, ">" + try.count + "<", href("prev", try.prev), href("next", try.next),
			`story-close" href="/trips/big` + try.close + `"`,
		} {
			if !strings.Contains(text, want) {
				t.Error(try.query, "lacks", want)
			}
		}
		// Only one page of one moment's thumbnails is written into the page.
		if n := strings.Count(body, `class="thumb"`); n > stripPage || len(body) > 30000 || strings.Contains(body, "n400") {
			t.Error(try.query, "is heavy:", n, len(body))
		}
	}
	if body := a.get("/trips/big/show?m="+three, 200); !strings.Contains(body, "Day 2 of 2") {
		t.Error("day count")
	}
}

// The phone slideshow's old address keeps its parameters.
func TestPlayRedirect(t *testing.T) {
	a := newApp(t)
	for _, query := range []string{"", "?m=pena-palace", "?m=pena-palace&p=x%20y&day=2026-05-14"} {
		w := a.do(httptest.NewRequest("GET", "/trips/portugal/play"+query, nil))
		if w.Code != 303 || w.Header().Get("Location") != "/trips/portugal/show"+query {
			t.Error(query, w.Code, w.Header().Get("Location"))
		}
	}
	a.get("/trips/nope/play", 404)
}

// A moment without a photo still has its place, and a trip without moments its
// way out.
func TestSlideshowWithoutPhotos(t *testing.T) {
	a := newApp(t)
	a.post("/trips/portugal/moments", url.Values{"title": {"Nothing to see"}, "day": {"2026-05-12"}, "time": {"00:01"}}, 303)
	body := a.get("/trips/portugal/show?day=2026-05-12", 200)
	if !strings.Contains(body, `<p class="nophoto">No photo for this moment</p>`) || !strings.Contains(body, "Nothing to see") {
		t.Error("no placeholder")
	}
	if _, err := a.store.Create(context.Background(), album.Trip{Name: "Bare"}); err != nil {
		t.Fatal(err)
	}
	body = a.get("/trips/bare/show?day=x&m=y&p=z", 200)
	if !strings.Contains(body, "No moments to show yet.") || !strings.Contains(body, `href="/trips/bare"`) {
		t.Error("empty trip")
	}
}

// The opener and the slideshow have a way to the trip list and to the timeline,
// without script.
func TestWayOut(t *testing.T) {
	a := newApp(t)
	for _, page := range []string{"show", "open"} {
		body := a.get("/trips/portugal/"+page, 200)
		for _, want := range []string{`href="/" aria-label="My trips"`, `aria-label="Back to the timeline"`} {
			if strings.Count(body, want) != 1 {
				t.Error(page, "wants once:", want)
			}
		}
	}
}
