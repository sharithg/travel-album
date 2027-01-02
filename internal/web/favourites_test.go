package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"travel-album/internal/intake"
)

func (a app) favourites(trip string) (ids []string) {
	a.t.Helper()
	for _, p := range a.trip(trip).Photos {
		if p.Favourite {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

func TestFavouriteToggle(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	a.send(id, camera(1, "2026:05:12 10:00:00"), camera(2, "2026:05:12 10:05:00"))
	photo := a.trip(id).Photos[0].ID
	action := favouriteURL(id, photo)

	// A plain form goes back where it came from, and nowhere else.
	back := "/trips/" + id + "/gallery?day=2026-05-12&mark=1#p-" + photo
	if to := a.post(action, url.Values{"favourite": {"1"}, "back": {back}}, 303); to != back {
		t.Error("back:", to)
	}
	for _, bad := range []string{"https://evil.example/trips/" + id + "/gallery", "//evil.example/x", "/trips/other/gallery", "/", ""} {
		if to := a.post(action, url.Values{"favourite": {"1"}, "back": {bad}}, 303); to != "/trips/"+id+"/gallery" {
			t.Error(bad, "->", to)
		}
	}
	if got := a.favourites(id); len(got) != 1 || got[0] != photo {
		t.Fatal("sent twice, marked once:", got)
	}
	send := func(site, value string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", action, strings.NewReader("favourite="+value))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Sec-Fetch-Site", site)
		return a.do(r)
	}
	if w := send("cross-site", "0"); w.Code != 403 || len(a.favourites(id)) != 1 {
		t.Error("another site changed a mark:", w.Code)
	}
	if w := send("same-origin", "0"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"favourite":false}` || len(a.favourites(id)) != 0 {
		t.Error(w.Code, w.Body)
	}
	a.post(action, url.Values{"favourite": {"yes"}}, 400)
	a.post(favouriteURL(id, "nope"), url.Values{"favourite": {"1"}}, 404)
	a.post(favouriteURL("portugal", photo), url.Values{"favourite": {"1"}}, 404)
	if w := a.do(httptest.NewRequest(http.MethodGet, action, nil)); w.Code == 200 {
		t.Error("marked by GET")
	}

	// The mark shows in the gallery, the slideshow and what the show fetches,
	// and saving the trip leaves it.
	send("same-origin", "1")
	a.post("/trips/"+id+"/build", nil, 303)
	if len(a.favourites(id)) != 1 {
		t.Fatal("lost in a save")
	}
	gallery := a.get("/trips/"+id+"/gallery", 200)
	if !strings.Contains(gallery, ", favourite\"") || strings.Contains(gallery, "aria-pressed") {
		t.Error("gallery badge")
	}
	if marking := a.get("/trips/"+id+"/gallery?mark=1", 200); strings.Count(marking, `aria-pressed="true"`) != 1 || strings.Count(marking, `aria-pressed="false"`) != 1 {
		t.Error("marking")
	}
	show := a.get("/trips/"+id+"/show?p="+photo, 200)
	if !strings.Contains(show, `action="`+action+`"`) || !strings.Contains(show, `aria-pressed="true" aria-label="Favourite"`) {
		t.Error("slideshow heart")
	}
	moment := a.trip(id).Moments[0].ID
	if got := a.get("/trips/"+id+"/moments/"+moment+"/photos", 200); strings.Count(got, `"Favourite":true`) != 1 {
		t.Error(got)
	}
}

func TestFavouriteFilter(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	a.send(id, camera(1, "2026:05:12 10:00:00"), camera(2, "2026:05:13 10:00:00"))
	a.post("/trips/"+id+"/build", nil, 303)
	if got := a.get("/trips/"+id+"/gallery?fav=trip", 200); !strings.Contains(got, "No favourites yet") {
		t.Error("empty")
	}
	// 60 more favourites on the first day, copied from what is there.
	a.exec(`INSERT INTO photos (trip_id, id, position, url, thumb_url, day, moment_id, taken_at, favourite)
		SELECT trip_id, 'f' || lpad(n::text, 3, '0'), 100 + n, url, thumb_url, day, moment_id, taken_at + n * interval '1 minute', true
		FROM photos, generate_series(1, 60) n WHERE trip_id = $1 AND day = '2026-05-12'`, id)
	a.exec(`UPDATE photos SET favourite = true WHERE trip_id = $1 AND day = '2026-05-13'`, id)
	tiles := func(page string) int { return strings.Count(page, `<li id="p-`) }
	base := "/trips/" + id + "/gallery"
	first := a.get(base+"?fav=trip", 200)
	if tiles(first) != galleryPage || !strings.Contains(first, "1 to 48 of 61") || !strings.Contains(first, "fp=2") {
		t.Error("first page:", tiles(first))
	}
	for _, page := range []string{"2", "99"} {
		if got := a.get(base+"?fav=trip&fp="+page, 200); tiles(got) != 13 || !strings.Contains(got, "49 to 61 of 61") {
			t.Error(page, tiles(got))
		}
	}
	if got := a.get(base+"?fav=day&day=2026-05-13", 200); tiles(got) != 1 {
		t.Error("day:", tiles(got))
	}
	// Marking and the position hold across the filter's own links.
	got := a.get(base+"?fav=day&day=2026-05-12&mark=1", 200)
	if tiles(got) != galleryPage || !strings.Contains(got, "fav=day&amp;fp=2&amp;mark=1") && !strings.Contains(got, "fav=day&amp;mark=1&amp;day=2026-05-12&amp;fp=2") {
		t.Error("marking page:", tiles(got))
	}
	if !strings.Contains(got, `href="`+base+`?day=2026-05-12&amp;fav=trip&amp;mark=1"`) {
		t.Error("position lost")
	}
}

func TestDuplicatesKeepFavourite(t *testing.T) {
	a := newApp(t)
	// A better copy takes the place of a favourite: it stays one.
	id := a.newTrip("One")
	a.send(id, whatsapp(1))
	photo := a.trip(id).Photos[0].ID
	a.post(favouriteURL(id, photo), url.Values{"favourite": {"1"}}, 303)
	was := a.trip(id).Photos[0].URL
	a.send(id, camera(1, "2026:05:12 10:00:00"))
	if now := a.trip(id).Photos; len(now) != 1 || now[0].URL == was || !now[0].Favourite {
		t.Fatal("replaced:", now)
	}
	// The user keeps one of a pair: the mark of the other passes to it.
	id = a.newTrip("Two")
	a.send(id, camera(2, "2026:05:12 10:00:00"), camera(2, "2026:05:12 10:00:09"))
	if pairs, _ := a.counts(id); pairs != 1 {
		t.Fatal("no pair", pairs)
	}
	p := a.trip(id).Photos
	a.post(favouriteURL(id, p[1].ID), url.Values{"favourite": {"1"}}, 303)
	a.post("/trips/"+id+"/duplicates/remove", url.Values{"keep": {p[0].ID}, "drop": {p[1].ID}}, 303)
	if got := a.favourites(id); len(got) != 1 || got[0] != p[0].ID {
		t.Fatal("mark lost:", got)
	}
}

func TestSharpnessBackfill(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	id := a.newTrip("One")
	a.send(id, camera(1, ""), camera(2, ""), camera(3, ""))
	looks := func() (out []float64) {
		got, err := a.store.Looks(ctx, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range a.trip(id).Photos {
			out = append(out, got[p.ID].Sharpness)
		}
		return out
	}
	added := looks()
	for _, v := range added {
		if v <= 0 {
			t.Fatal("not measured on the way in:", added)
		}
	}
	a.exec(`UPDATE photo_prints SET sharpness = NULL`)
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	intake.Backfill(stop, a.store, &stopping{Store: a.blobs, left: 2, stop: cancel}, 0)
	left, err := a.store.Unmeasured(ctx, "", "", 100)
	if err != nil || len(left) == 0 || len(left) == 3 {
		t.Fatal("part way:", len(left), err)
	}
	intake.Backfill(ctx, a.store, a.blobs, 0)
	if left, err := a.store.Unmeasured(ctx, "", "", 100); err != nil || len(left) != 0 {
		t.Fatal(len(left), err)
	}
	// From the small copy it comes to much the same.
	for i, v := range looks() {
		if v < added[i]*.85 || v > added[i]*1.15 {
			t.Error("small copy measures otherwise:", fmt.Sprint(v), added[i])
		}
	}
	// A photo without a print is printed and measured in one go.
	a.exec(`DELETE FROM photo_prints`)
	intake.Backfill(ctx, a.store, a.blobs, 0)
	if left, err := a.store.Unmeasured(ctx, "", "", 100); err != nil || len(left) != 0 || looks()[0] <= 0 {
		t.Fatal(len(left), err)
	}
}
