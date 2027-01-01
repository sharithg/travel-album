package album

import (
	"fmt"
	"testing"
	"time"
)

// at adds a photo taken minutes after 08:00 on 12 May 2026, a Tuesday.
func at(tr *Trip, id string, minutes int, position ...float64) {
	when := time.Date(2026, 5, 12, 8, minutes, 0, 0, time.UTC)
	p := Photo{ID: id, URL: "/uploads/" + id, TakenAt: &when}
	if len(position) == 2 {
		p.Lat, p.Lng = &position[0], &position[1]
	}
	tr.AddPhoto(p)
}

func sizes(tr Trip) (out []int) {
	for _, m := range tr.OrderedMoments() {
		out = append(out, len(tr.MomentPhotos(m.ID)))
	}
	return out
}

func TestBuildGrouping(t *testing.T) {
	for name, try := range map[string]struct {
		add  func(*Trip)
		want string
	}{
		"a pause": {func(tr *Trip) {
			at(tr, "a", 0)
			at(tr, "b", 5)
			at(tr, "c", 200)
		}, "[2 1]"},
		"a long run of photos is split": {func(tr *Trip) {
			for i := range 100 { // every five minutes for over eight hours
				at(tr, fmt.Sprint(i), i*5)
			}
		}, "[19 21 20 19 21]"},
		"at the longest pause": {func(tr *Trip) {
			for i, m := range []int{0, 10, 20, 30, 40, 85, 95, 105, 115, 125, 135} {
				at(tr, fmt.Sprint(i), m)
			}
		}, "[5 6]"},
		"a burst of hundreds stays together": {func(tr *Trip) {
			for i := range 300 {
				at(tr, fmt.Sprint(i), i/10)
			}
		}, "[300]"},
		"another place": {func(tr *Trip) {
			at(tr, "a", 0, 38.7, -9.13)
			at(tr, "b", 5, 38.7001, -9.13)
			at(tr, "c", 10)
			at(tr, "d", 40, 38.72, -9.13)
			at(tr, "e", 42, 38.72, -9.13)
			at(tr, "f", 44, 38.72, -9.13)
		}, "[3 3]"},
		"single photos on the road are gathered": {func(tr *Trip) {
			for i := range 4 {
				at(tr, fmt.Sprint(i), i*20, 38+float64(i)/10, -9)
			}
		}, "[3 1]"},
	} {
		var tr Trip
		try.add(&tr)
		total := len(tr.Photos)
		if n := tr.Build(); n != total {
			t.Errorf("%s: placed %d of %d", name, n, total)
		}
		if got := fmt.Sprint(sizes(tr)); got != try.want {
			t.Errorf("%s: %s, want %s", name, got, try.want)
		}
		if tr.Build() != 0 {
			t.Errorf("%s: built twice", name)
		}
	}
}

func TestBuildTitles(t *testing.T) {
	var tr Trip
	at(&tr, "a", 0)
	at(&tr, "b", 150)
	at(&tr, "c", 600)
	tr.Build()
	var got []string
	for _, m := range tr.OrderedMoments() {
		got = append(got, m.Title+"/"+m.Short())
		if !autoTitled(m) {
			t.Error("not known as made here", m.Title)
		}
	}
	want := "[Tuesday morning/Morning More of Tuesday morning/Morning Tuesday evening/Evening]"
	if fmt.Sprint(got) != want {
		t.Fatal(got)
	}
}

// Photos that arrive later join the moment they fall in, and a moment does not
// grow without end.
func TestBuildAsPhotosArrive(t *testing.T) {
	var tr Trip
	for i := range 100 {
		at(&tr, fmt.Sprint(i), i*5)
		tr.Build()
	}
	for _, n := range sizes(tr) {
		if n > 25 {
			t.Fatal("grew too long", sizes(tr))
		}
	}
	if len(tr.Moments) != 4 {
		t.Fatal(sizes(tr))
	}
	second := tr.Photo("30").MomentID
	at(&tr, "inside", 152)
	tr.Build()
	if tr.Photo("inside").MomentID != second {
		t.Fatal("a photo within a moment's time should join it")
	}
}

func TestBuildLeavesPlacedAlone(t *testing.T) {
	var tr Trip
	at(&tr, "mine", 0)
	tr.Moments = []Moment{
		{ID: "walk", Day: "2026-05-12", Time: "08:00", Title: "My walk", CoverID: "mine"},
		{ID: "lunch", Day: "2026-05-12", Time: "13:00", Title: "Lunch"},
	}
	tr.Photos[0].MomentID = "walk"
	at(&tr, "near", 310) // 13:10
	at(&tr, "later", 600)
	tr.Build()
	if tr.Photo("mine").MomentID != "walk" || tr.Photo("near").MomentID != "lunch" || tr.Moment("lunch").CoverID != "near" {
		t.Fatalf("%+v", tr.Moments)
	}
	if len(tr.Moments) != 3 || tr.Moment("walk").Title != "My walk" || tr.Moment("walk").CoverID != "mine" {
		t.Fatalf("%+v", tr.Moments)
	}
}
