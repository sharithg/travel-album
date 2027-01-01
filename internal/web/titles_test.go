package web

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"travel-album/internal/album"
)

func TestSuggestedTitle(t *testing.T) {
	a := newApp(t)
	lat, lng := 31.6258, -7.9891
	trip, err := a.store.Create(context.Background(), album.Trip{Name: "Suggest", Days: []album.Day{{Date: "2026-05-12"}},
		Moments: []album.Moment{{ID: "m", Day: "2026-05-12", Time: "09:00", Title: "Tuesday morning", TitleSource: album.TitleAuto,
			Place: album.Place{Category: album.CategorySights, Lat: &lat, Lng: &lng}, PlaceFromPhoto: true}}})
	if err != nil {
		t.Fatal(err)
	}
	path := "/trips/" + trip.ID + "/moments/m"
	if body := a.get(path+"/edit", 200); !strings.Contains(body, "Use suggested title") || !strings.Contains(body, "Morning in Marrakesh") {
		t.Fatal("no suggestion")
	}

	// Asking for it fills the form, keeps what was typed and saves nothing.
	form := url.Values{"title": {"Tuesday morning"}, "day": {"2026-05-12"}, "time": {"09:00"}, "caption": {"Mint tea"}, "suggest": {"1"}}
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := a.do(r)
	body := w.Body.String()
	if !strings.Contains(body, `value="Morning in Marrakesh"`) || !strings.Contains(body, "Mint tea") || strings.Contains(body, "Use suggested title") {
		t.Fatal("suggestion not filled in", w.Code, body)
	}
	if m := a.trip(trip.ID).Moments[0]; m.Title != "Tuesday morning" || m.Caption != "" {
		t.Fatalf("saved: %+v", m)
	}

	// Saving the same title leaves its origin; a changed one is a person's.
	form.Del("suggest")
	a.post(path, form, 303)
	if m := a.trip(trip.ID).Moments[0]; m.TitleSource != album.TitleAuto {
		t.Fatalf("%+v", m)
	}
	form.Set("title", "Tea on the roof")
	a.post(path, form, 303)
	if m := a.trip(trip.ID).Moments[0]; m.TitleSource != album.TitleUser || m.Title != "Tea on the roof" {
		t.Fatalf("%+v", m)
	}
	a.post("/trips/"+trip.ID+"/moments", url.Values{"title": {"Mine"}, "day": {"2026-05-12"}}, 303)
	for _, m := range a.trip(trip.ID).Moments {
		if m.TitleSource != album.TitleUser {
			t.Fatalf("new moment: %+v", m)
		}
	}
}
