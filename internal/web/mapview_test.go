package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"travel-album/internal/album"
)

// mapStops is the ids of the map's data, and how many are of each day.
func (a app) mapStops(p string) ([]string, map[int]int) {
	a.t.Helper()
	m := regexp.MustCompile(`(?s)id="stops">(.*?)</script>`).FindStringSubmatch(a.get(p, 200))
	if m == nil {
		a.t.Fatal("no map data:", p)
	}
	var raw [][4]any
	if err := json.Unmarshal([]byte(m[1]), &raw); err != nil {
		a.t.Fatal(err)
	}
	var ids []string
	days := map[int]int{}
	for _, s := range raw {
		days[int(s[0].(float64))]++
		ids = append(ids, s[3].(string))
	}
	return ids, days
}

var mapCard = regexp.MustCompile(`id="s-([^"]+)"`)

func cardIDs(body string) (out []string) {
	for _, m := range mapCard.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestMapDay(t *testing.T) {
	a := newApp(t)
	const u = "/trips/portugal/map"
	trip := a.trip("portugal")
	first, second := trip.Days[0].Date, trip.Days[1].Date
	ids := func(ms []album.Moment) (out []string) {
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return out
	}

	body := a.get(u, 200)
	if got, want := fmt.Sprint(cardIDs(body)), fmt.Sprint(ids(trip.DayMoments(first))); got != want {
		t.Fatal("first day by default:", got, want)
	}
	for _, want := range []string{`aria-current="page">Map</a>`, "/static/js/mapview.js", "/static/js/map-lib.js", `data-keep hidden`, `href="` + u + `?view=trip"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q", want)
		}
	}
	if strings.Contains(body, "/static/js/map.js") {
		t.Error("the slideshow's map script is not needed here")
	}
	// The data holds every located moment of the trip, and nothing of photos.
	stops, days := a.mapStops(u)
	if len(stops) != len(trip.Moments) || days[0] != len(trip.DayMoments(first)) {
		t.Fatal("stops:", stops, days)
	}
	if got, want := fmt.Sprint(cardIDs(a.get(u+"?day="+second, 200))), fmt.Sprint(ids(trip.DayMoments(second))); got != want {
		t.Fatal("chosen day:", got, want)
	}

	// A moment names its day, is marked and is carried to the other tabs.
	body = a.get(u+"?m=pena-palace", 200)
	day := trip.Moment("pena-palace").Day
	for _, want := range []string{
		`class="stop active" id="s-pena-palace"`,
		`href="/trips/portugal/map?day=` + day + `&amp;m=pena-palace" aria-current="page">Map<`,
		`href="/trips/portugal/gallery?day=` + day + `&amp;m=pena-palace"`,
		`href="/trips/portugal/show?day=` + day + `&amp;m=pena-palace">Open in slideshow`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q", want)
		}
	}
	for _, q := range []string{"?day=bad&m=bad&p=bad&view=bad", "?m=%00&p=%ff", "?day=2030-01-01"} {
		if got := a.get(u+q, 200); !strings.Contains(got, `data-date="`+first+`"`) || strings.Contains(got, "stop active") {
			t.Error("unknown position is not dropped:", q)
		}
	}
	a.get("/trips/nope/map", 404)

	body = a.get(u+"?view=trip&m=pena-palace", 200)
	if len(cardIDs(body)) != 0 || strings.Count(body, "data-swap><strong>") != len(trip.Days) || !strings.Contains(body, `data-view="trip"`) {
		t.Fatal("whole trip lists the days")
	}
	if !strings.Contains(body, "/gallery?day="+day+"&amp;m=pena-palace") {
		t.Error("whole trip loses the position")
	}

	csp := a.do(httptest.NewRequest("GET", u, nil)).Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, tileOrigin) {
		t.Error("policy:", csp)
	}
}

func TestMapWithoutLocations(t *testing.T) {
	a := newApp(t)
	// One day of the trip loses its positions: it keeps its list.
	trip := a.trip("portugal")
	first := trip.Days[0].Date
	for _, m := range trip.DayMoments(first) {
		a.post("/trips/portugal/moments/"+m.ID, url.Values{"lat": {""}, "lng": {""}}, 303)
	}
	body := a.get("/trips/portugal/map?day="+first, 200)
	if len(cardIDs(body)) != len(trip.DayMoments(first)) || strings.Contains(body, "data-lat=") ||
		!strings.Contains(body, `/edit">Set location`) || !strings.Contains(body, `class="mapbox"`) {
		t.Fatal("day without locations")
	}
	if _, days := a.mapStops("/trips/portugal/map"); days[0] != 0 {
		t.Fatal("stops of that day are still sent")
	}
	if body := a.get("/trips/portugal/map?view=trip", 200); !strings.Contains(body, "without a location") {
		t.Error("the whole trip does not say what is missing")
	}
	// A trip with none at all gets no map, and no leave to reach the tiles.
	for _, q := range []string{"", "?view=trip"} {
		w := a.do(httptest.NewRequest("GET", "/trips/lake-bled/map"+q, nil))
		if w.Code != 200 || strings.Contains(w.Body.String(), "mapbox") || strings.Contains(w.Body.String(), "map-lib.js") ||
			strings.Contains(w.Header().Get("Content-Security-Policy"), tileOrigin) {
			t.Error("map on a trip with no positions", q, w.Code)
		}
	}
}

func TestPlacesByDay(t *testing.T) {
	a := newApp(t)
	const u = "/trips/portugal/places"
	trip := a.trip("portugal")
	rows := func(body string) int { return strings.Count(body, "<article>") }
	count := func(day string, c album.Category) (n int) {
		for _, m := range trip.Moments {
			if m.Verdict != album.VerdictNone && (day == "" || m.Day == day) && (c == "" || m.Place.Category == c) {
				n++
			}
		}
		return n
	}
	first, second := trip.Days[0].Date, trip.Days[1].Date
	for _, c := range []album.Category{"", album.CategoryFood, album.CategorySights} {
		q := "?category=" + string(c)
		for _, x := range []struct{ query, day string }{{q, first}, {q + "&day=" + second, second}, {q + "&days=all", ""}} {
			if got, want := rows(a.get(u+x.query, 200)), count(x.day, c); got != want {
				t.Errorf("%s: %d places, want %d", x.query, got, want)
			}
		}
	}
	body := a.get(u+"?days=all&day="+second, 200)
	for _, want := range []string{
		u + "?category=Food&amp;days=all&amp;day=" + second, // the filter keeps the scope
		`href="` + u + "?day=" + first + `"`,                // a day leaves all days
		"/trips/portugal/map?day=" + second,
		`aria-label="All days" aria-current="true"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q", want)
		}
	}
	// The drawn map counts what is listed, whatever the category.
	if !strings.Contains(a.get(u+"?days=all", 200), "in Porto") || strings.Contains(a.get(u+"?day="+first, 200), "in Porto") {
		t.Error("map pins do not follow the days")
	}
	a.get("/trips/nope/places", 404)
}

// The Map tab, Saved places and Drive read one day, not the trip's photos.
func TestMapDataScope(t *testing.T) {
	a := newApp(t)
	trip, small, large := bigTrip(t, a)
	err := a.store.Update(context.Background(), trip.ID, func(tr *album.Trip) error {
		lat, lng := 38.7, -9.1
		for i := range tr.Moments {
			tr.Moments[i].Place.Lat, tr.Moments[i].Place.Lng = &lat, &lng
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	d, err := a.store.AlbumMap(context.Background(), trip.ID, album.Where{Day: "2026-05-13"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 1 || d.Items[0].ID != large.ID || len(d.Items[0].Photos) != 1 || d.Items[0].Stored != 1000 || len(d.Stops) != 2 {
		t.Fatalf("day: %d items, %d stops", len(d.Items), len(d.Stops))
	}
	if d, err = a.store.AlbumMap(context.Background(), trip.ID, album.Where{}, true); err != nil || len(d.Items) != 0 || len(d.Stops) != 2 {
		t.Fatal("whole trip reads no day:", len(d.Items), err)
	}
	body := a.get("/trips/"+trip.ID+"/map?day=2026-05-13", 200)
	if strings.Contains(body, small.ID+`" data-id`) || len(body) > 20_000 {
		t.Fatal("too much sent:", len(body))
	}
	a.get("/trips/"+trip.ID+"/drive", 200)
	a.get("/trips/nope/drive", 404)
}
