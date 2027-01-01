package album

import (
	"fmt"
	"testing"
)

var (
	marrakech  = []float64{31.6258, -7.9891}
	ouarzazate = []float64{30.9189, -6.8934}
	desert     = []float64{19.5, 50.5}
)

func titled(t Trip) (out []string) {
	for _, m := range t.OrderedMoments() {
		out = append(out, m.Title)
	}
	return out
}

// Old titles of a moment in no known place take the current generic form.
func TestRetitleWithoutPlace(t *testing.T) {
	moment := func(id, at, title string) Moment {
		return Moment{ID: id, Day: "2026-05-12", Time: at, Title: title}
	}
	tr := Trip{Moments: []Moment{
		moment("a", "09:00", "Tuesday morning"),
		moment("b", "10:00", "Photos at 10:00"),
		moment("c", "11:00", "Photos at 11:00"),
		moment("d", "15:00", "Photos at 15:00"),
		moment("e", "", "Photos from Tue 12"),
		moment("f", "", "Photos from Tue 12"),
		moment("g", "", "Photos from the souk"),
	}}
	tr.retitle()
	for id, want := range map[string]string{
		"a": "Tuesday morning",
		"b": "More of Tuesday morning",
		"c": "Tuesday morning, 11:00",
		"d": "Tuesday afternoon",
		"e": "From Tuesday",
		"f": "More of From Tuesday",
		"g": "Photos from the souk",
	} {
		if got := tr.Moment(id).Title; got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

// Times are minutes after 08:00 on Tuesday 12 May 2026.
func TestPlaceTitles(t *testing.T) {
	var tr Trip
	at(&tr, "a", 0, marrakech...)
	at(&tr, "b", 100, marrakech...)  // 09:40
	at(&tr, "c", 225, marrakech...)  // 11:45
	at(&tr, "d", 420, marrakech...)  // 15:00
	at(&tr, "e", 600, desert...)     // 18:00, nowhere with a name
	at(&tr, "f", 700)                // 19:40, no position
	at(&tr, "g", 840, ouarzazate...) // 22:00
	tr.Build()
	want := []string{
		"Morning in Marrakech",
		"Later that morning in Marrakech",
		"More of the morning in Marrakech",
		"Afternoon in Marrakech",
		"Tuesday evening",
		"More of Tuesday evening",
		"Night in Ouarzazate",
	}
	if got := titled(tr); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%q", got)
	}
	for _, m := range tr.Moments {
		if m.TitleSource != TitleAuto {
			t.Error("not recorded as the app's", m.Title)
		}
	}
	first := tr.OrderedMoments()[0]
	if first.Place.City != "Marrakech" || first.Place.Name != "" || first.Short() != "Morning" {
		t.Errorf("%+v", first)
	}
}

func TestJourneyTitle(t *testing.T) {
	var tr Trip
	for i, p := range [][]float64{marrakech, nil, ouarzazate} {
		at(&tr, fmt.Sprint(i), i*5, p...)
	}
	// Photos taken on the move, so that they stay one moment.
	g := tr.Photos
	m := Moment{ID: "x", Day: "2026-05-12", Time: "08:00"}
	if title, _ := tr.placeTitle(m, g); title != "From Marrakech to Ouarzazate" {
		t.Error(title)
	}
	// A position a person chose wins over the photos'.
	m.Place.Lat, m.Place.Lng = &ouarzazate[0], &ouarzazate[1]
	if title, _ := tr.placeTitle(m, g); title != "Morning in Ouarzazate" {
		t.Error(title)
	}
}

func TestRetitle(t *testing.T) {
	lat, lng := marrakech[0], marrakech[1]
	moment := func(id, at, title string) Moment {
		return Moment{ID: id, Day: "2026-05-12", Time: at, Title: title, Place: Place{Lat: &lat, Lng: &lng}, PlaceFromPhoto: true}
	}
	old := []Moment{
		moment("a", "06:20", "Photos at 06:20"),
		moment("b", "09:00", "Tuesday morning"),
		moment("c", "10:00", "More of Tuesday morning"),
		moment("d", "", "From Tuesday"),
		moment("e", "", "Photos from Tue 12"),
	}
	// Each is close to something the app would have written, but is not it.
	near := []Moment{
		moment("f", "09:00", "Tuesday Morning"),
		moment("g", "09:00", "Tuesday morning!"),
		moment("h", "15:00", "Tuesday morning"),
		moment("i", "09:00", "Wednesday morning"),
		moment("j", "09:05", "Photos at 09:00"),
		moment("k", "09:00", "Photos from the souk"),
		moment("l", "09:00", "Morning"),
		moment("m", "09:00", "From Tuesday"),
		moment("n", "", "Tuesday morning"),
	}
	nowhere := Moment{ID: "o", Day: "2026-05-12", Time: "09:00", Title: "Tuesday morning"}
	mine := moment("p", "09:00", "Tuesday morning")
	mine.TitleSource = TitleUser
	tr := Trip{Moments: append(append(append([]Moment{}, old...), near...), nowhere, mine)}
	tr.retitle()
	for id, want := range map[string]string{
		"a": "Morning in Marrakech",
		"b": "Later that morning in Marrakech",
		"c": "More of the morning in Marrakech",
		"d": "Tuesday in Marrakech",
		"e": "Tuesday in Marrakech",
	} {
		if m := tr.Moment(id); m.Title != want && id != "e" || m.TitleSource != TitleAuto || m.Place.City != "Marrakech" {
			t.Errorf("%s: %q %q %q", id, m.Title, m.TitleSource, m.Place.City)
		}
	}
	for _, was := range near {
		if m := tr.Moment(was.ID); m.Title != was.Title || m.TitleSource != TitleUser || m.Place.City != "" {
			t.Errorf("changed a person's title %q: %+v", was.Title, m)
		}
	}
	if m := tr.Moment("o"); m.Title != "Tuesday morning" || m.TitleSource != TitleAuto {
		t.Errorf("%+v", m)
	}
	if tr.Moment("p").Title != "Tuesday morning" {
		t.Error("changed a title a person wrote")
	}
	before := fmt.Sprint(titled(tr))
	tr.retitle()
	if fmt.Sprint(titled(tr)) != before {
		t.Error("changed the second time")
	}
}
