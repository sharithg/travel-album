package web

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"travel-album/internal/album"
)

// bigTrip has two days: a moment of 3 photos on the first, and on the second a
// moment of 1000 and 2 photos in no moment.
func bigTrip(t *testing.T, a app) (trip album.Trip, small, large album.Moment) {
	t.Helper()
	ctx := context.Background()
	trip, err := a.store.Create(ctx, album.Trip{Name: "Big"})
	if err != nil {
		t.Fatal(err)
	}
	err = a.store.Update(ctx, trip.ID, func(tr *album.Trip) error {
		add := func(id string, at time.Time) {
			tr.AddPhoto(album.Photo{ID: id, URL: "/uploads/" + id + ".jpg", TakenAt: &at})
		}
		first := time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)
		for i := range 3 {
			add(fmt.Sprintf("s%d", i), first.Add(time.Duration(i)*time.Second))
		}
		for i := range 1000 {
			add(fmt.Sprintf("n%04d", i), first.Add(24*time.Hour+time.Duration(i)*time.Second))
		}
		tr.Build()
		for i := range 2 {
			at := first.Add(30 * time.Hour)
			tr.AddPhoto(album.Photo{ID: fmt.Sprintf("loose%d", i), URL: fmt.Sprintf("/uploads/loose%d.jpg", i), TakenAt: &at})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	trip = a.trip(trip.ID)
	ms := trip.OrderedMoments()
	if len(ms) != 2 {
		t.Fatal(len(ms), "moments")
	}
	return trip, ms[0], ms[1]
}

func TestAlbumDayScope(t *testing.T) {
	a := newApp(t)
	trip, small, large := bigTrip(t, a)
	u := "/trips/" + trip.ID
	d, err := a.store.AlbumDay(context.Background(), trip.ID, album.DayRequest{Tiles: 6, PageSize: 48})
	if err != nil {
		t.Fatal(err)
	}
	if d.Photos != 1005 || len(d.Days) != 2 || d.Days[0].Photos != 3 || d.Days[1].Photos != 1002 || d.Moments != 2 || d.Pending != 2 {
		t.Fatalf("counts: %+v", d.Index)
	}
	if d.At.Day != "2026-05-12" || d.Named || len(d.Items) != 1 || d.Items[0].ID != small.ID {
		t.Fatalf("first day by default: %+v %d", d.At, len(d.Items))
	}

	body := a.get(u, 200)
	if !strings.Contains(body, "/show?day=2026-05-12&amp;m="+small.ID) || strings.Contains(body, large.ID) {
		t.Fatal("the timeline shows only the first day")
	}
	if !strings.Contains(body, `href="`+u+`/gallery"`) {
		t.Fatal("no position asked for, so tabs carry none")
	}
	body = a.get(u+"?day=2026-05-13", 200)
	if !strings.Contains(body, large.ID) || strings.Contains(body, small.ID) || !strings.Contains(body, "1000 photos") {
		t.Fatal("the timeline shows the chosen day")
	}
	for _, link := range []string{u + "/gallery?day=2026-05-13", u + "/places?day=2026-05-13", u + "/drive?day=2026-05-13", u + "/playback?day=2026-05-13"} {
		if !strings.Contains(body, `href="`+link+`"`) {
			t.Error("missing", link)
		}
	}
	// A moment names its day, and is marked.
	body = a.get(u+"?m="+large.ID, 200)
	if !strings.Contains(body, `card active" id="m-`+large.ID) {
		t.Fatal("the moment in the address is marked")
	}
	for _, tab := range []string{"/places", "/drive"} {
		if body := a.get(u+tab+"?m="+large.ID, 200); !strings.Contains(body, u+"/gallery?day=2026-05-13&amp;m="+large.ID) {
			t.Error("the position is lost on", tab)
		}
	}
	for _, q := range []string{"?day=bad&m=bad&p=bad", "?m=%00&p=%ff", "?day=2030-01-01", "?page=-1&loose=99999999999999999999"} {
		a.get(u+q, 200)
		a.get(u+"/gallery"+q, 200)
	}
	a.get("/trips/nope/gallery", 404)
}

func TestGalleryPages(t *testing.T) {
	a := newApp(t)
	trip, _, large := bigTrip(t, a)
	u := "/trips/" + trip.ID + "/gallery"
	count := func(body string) int { return strings.Count(body, `class="thumb`) }

	body := a.get(u+"?day=2026-05-13", 200)
	if count(body) != 5+2 || !strings.Contains(body, "995 photos</a>") {
		t.Fatal("collapsed:", count(body))
	}
	body = a.get(u+"?day=2026-05-13&m="+large.ID+"&page=2", 200)
	if count(body) != galleryPage+2 || !strings.Contains(body, "49 to 96 of 1000") ||
		!strings.Contains(body, "p=n0048") || strings.Contains(body, "p=n0047") {
		t.Fatal("second page:", count(body))
	}
	body = a.get(u+"?m="+large.ID+"&page=999", 200)
	if count(body) != 1000%galleryPage+2 || !strings.Contains(body, "961 to 1000 of 1000") {
		t.Fatal("pages past the end show the last:", count(body))
	}
	// A photo deep in a moment opens its page and is marked.
	body = a.get(u+"?p=n0500", 200)
	if count(body) != galleryPage+2 || !strings.Contains(body, `class="thumb selected" href="/trips/big/show?day=2026-05-13&amp;m=`+large.ID+`&amp;p=n0500"`) {
		t.Fatal("photo's page:", count(body))
	}
	if body := a.get(u+"?day=2026-05-13&loose=1", 200); !strings.Contains(body, "1 to 2 of 2") {
		t.Fatal("loose photos page")
	}
}
