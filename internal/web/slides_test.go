package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"strings"
	"testing"
	"time"

	"travel-album/internal/album"
)

func TestSlidePhotos(t *testing.T) {
	a := newApp(t)
	trip, err := a.store.Create(context.Background(), album.Trip{Name: "Big"})
	if err != nil {
		t.Fatal(err)
	}
	// Two moments: three photos with the middle one as cover, then 500.
	err = a.store.Update(context.Background(), trip.ID, func(tr *album.Trip) error {
		add := func(id string, at time.Time) {
			tr.AddPhoto(album.Photo{ID: id, URL: "/uploads/" + id + ".jpg", TakenAt: &at})
		}
		morning := time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)
		add("c", morning.Add(2*time.Minute))
		add("a", morning)
		add("b", morning.Add(time.Minute))
		for i := range 500 {
			add(fmt.Sprintf("n%03d", i), morning.Add(8*time.Hour+time.Duration(i)*time.Second))
		}
		tr.Build()
		tr.Moments[0].CoverID = "b"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tr := a.trip(trip.ID)
	one, two := tr.OrderedMoments()[0], tr.OrderedMoments()[1]

	slides := a.slides("/trips/big/show")
	if len(slides) != 2 || slides[0].Count != 3 || slides[1].Count != 500 || slides[0].Image.URL != "/uploads/b.jpg" {
		t.Fatalf("%+v", slides)
	}
	var list []SlidePhoto
	if err := json.Unmarshal([]byte(a.get("/trips/big/moments/"+one.ID+"/photos", 200)), &list); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, p := range list {
		order = append(order, p.ID)
	}
	if fmt.Sprint(order) != "[b a c]" {
		t.Fatal("cover first, then by time:", order)
	}
	a.get("/trips/big/moments/nope/photos", 404)

	link := func(m, p string) string {
		q := "?m=" + m
		if p != "" {
			q += "&p=" + p
		}
		return `href="` + q + `"`
	}
	for _, try := range []struct{ query, src, count, prev, next string }{
		{"", "b", "1 of 3", "", link(one.ID, "a")},
		{"?m=" + one.ID + "&p=a", "a", "2 of 3", link(one.ID, ""), link(one.ID, "c")},
		{"?m=" + one.ID + "&p=c", "c", "3 of 3", link(one.ID, "a"), link(two.ID, "")},
		{"?m=" + two.ID, "n000", "1 of 500", link(one.ID, "c"), link(two.ID, "n001")},
		{"?m=" + two.ID + "&p=gone", "n000", "1 of 500", link(one.ID, "c"), link(two.ID, "n001")},
	} {
		for _, page := range []string{"play", "show"} {
			body := a.get("/trips/big/"+page+try.query, 200)
			text := html.UnescapeString(body)
			for _, want := range []string{`src="/uploads/` + try.src + `.jpg"`, ">" + try.count + "<", try.prev, try.next} {
				if !strings.Contains(text, want) {
					t.Error(page, try.query, "lacks", want)
				}
			}
			// The other photos are fetched, not written into the page.
			if len(body) > 20000 || strings.Contains(body, "n300") {
				t.Error(page, "is heavy:", len(body))
			}
		}
	}
	// One photo a moment: nothing is counted, and no new controls without script.
	body := a.get("/trips/portugal/show", 200)
	if !strings.Contains(body, `class="show-count" hidden`) || strings.Contains(body, "<noscript>") || !strings.Contains(body, `aria-label="Next moment"`) {
		t.Error("the sample trip changed")
	}
}

// Every full-screen view has a way to the trip list and to the timeline, without
// script.
func TestWayOut(t *testing.T) {
	a := newApp(t)
	for page, close := range map[string]string{"show": "Back to the timeline", "open": "Back to the timeline", "play": "Close slideshow"} {
		body := a.get("/trips/portugal/"+page, 200)
		for _, want := range []string{`href="/" aria-label="My trips"`, `href="/trips/portugal" aria-label="` + close + `"`} {
			if strings.Count(body, want) != 1 {
				t.Error(page, "wants once:", want)
			}
		}
		if strings.Contains(body, "show-close") {
			t.Error(page, "has a second way to the timeline")
		}
	}
}
