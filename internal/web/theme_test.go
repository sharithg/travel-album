package web

import (
	"net/url"
	"strings"
	"testing"

	"travel-album/internal/album"
)

func TestTheme(t *testing.T) {
	a := newApp(t)
	const u = "/trips/portugal/theme"
	theme := func() album.Theme { return a.trip("portugal").Theme }
	accent := a.trip("portugal").Accent
	if theme() != album.DefaultTheme {
		t.Fatal("seeded theme", theme())
	}

	custom := url.Values{"bg": {"#17382F"}, "line": {"#FF7FA5"}, "lettering": {"clean"}}
	a.post(u, custom, 303)
	want := album.Theme{Bg: "#17382F", Line: "#FF7FA5", Lettering: "clean"}
	if theme() != want || a.trip("portugal").Accent != accent {
		t.Fatal("not saved", theme())
	}
	// A newly chosen preset replaces the settings, as a form without script posts it.
	custom.Set("preset", "desert")
	a.post(u, custom, 303)
	desert := album.Presets[1].Theme
	if theme() != desert {
		t.Fatal("preset", theme())
	}
	// The preset already in force leaves later choices to win.
	a.post(u, url.Values{"preset": {"desert"}, "was": {"desert"}, "bg": {desert.Bg}, "line": {"#0B6B78"}, "lettering": {"story"}}, 303)
	if theme().Line != "#0B6B78" {
		t.Fatal("changed line ignored", theme())
	}
	saved := theme()
	for _, bad := range []url.Values{
		{}, {"preset": {"nope"}},
		{"bg": {"#000000"}, "line": {"#F6B91A"}, "lettering": {"bold"}},
		{"bg": {"#10213D"}, "line": {"red; x: y"}, "lettering": {"bold"}},
		{"bg": {"#10213D"}, "line": {"#F6B91A"}, "lettering": {"comic"}},
	} {
		a.post(u, bad, 400)
	}
	if theme() != saved {
		t.Fatal("rejected post changed the theme")
	}
	a.post("/trips/nope/theme", custom, 404)
	// Other saves keep the theme.
	a.post("/trips/portugal/moments/alfama", url.Values{"time": {"9:05"}}, 303)
	tr := a.trip("portugal")
	if theme() != saved || tr.Moment("alfama").Time != "09:05" {
		t.Fatal("theme lost or time not normalised")
	}
	for _, p := range []string{"/trips/portugal/play", "/trips/portugal/theme", "/trips/lake-bled/play"} {
		if body := a.get(p, 200); !strings.Contains(body, "--t-bg: #") || strings.Contains(body, "ZgotmplZ") {
			t.Fatal("theme style missing or filtered on", p)
		}
	}
	if body := a.get("/trips/portugal/play", 200); !strings.Contains(body, "--t-font: &#39;Young Serif&#39;, serif") {
		t.Fatal("font filtered")
	}
}

// A rejected change of place must not be described with the old city.
func TestPlaceNoteAfterError(t *testing.T) {
	a := newApp(t)
	w := a.multipart("/trips/portugal/moments/pena-palace", map[string]string{"title": "", "place": "Bolhão", "city": "Porto"})
	page := w.Body.String()
	if w.Code != 400 || strings.Contains(page, "found from the photo") || strings.Contains(page, ">Sintra<") || !strings.Contains(page, `class="pnote">Porto<`) {
		t.Fatal(w.Code, "stale place note")
	}
}
