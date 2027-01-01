package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"path"
	"regexp"
	"strings"
	"testing"

	"travel-album/internal/album"
)

func TestMapPolicy(t *testing.T) {
	a := newApp(t)
	header := func(p, name string) string {
		t.Helper()
		w := a.do(httptest.NewRequest("GET", p, nil))
		if w.Code != 200 {
			t.Fatalf("GET %s: %d", p, w.Code)
		}
		return w.Header().Get(name)
	}
	withMap := []string{"/trips/portugal/show", "/trips/portugal/play", "/trips/portugal/moments/alfama/edit", "/trips/lake-bled/moments/new", mapWorker}
	for _, p := range withMap {
		csp := header(p, "Content-Security-Policy")
		if !strings.Contains(csp, "connect-src 'self' "+tileOrigin+";") || !strings.Contains(csp, "worker-src 'self'") {
			t.Errorf("%s: %s", p, csp)
		}
		if strings.Contains(csp, "unsafe-eval") || strings.Contains(csp, "worker-src 'self' blob") || !strings.Contains(csp, "script-src 'self';") {
			t.Errorf("%s: too wide: %s", p, csp)
		}
	}
	for _, p := range []string{"/", "/trips/portugal", "/trips/portugal/open", "/trips/portugal/places", "/trips/lake-bled/show", "/trips/lake-bled/play", "/static/js/map.js"} {
		if csp := header(p, "Content-Security-Policy"); strings.Contains(csp, "openfreemap") {
			t.Errorf("%s allows the tile service: %s", p, csp)
		}
	}
	// Trip addresses never leave the app as a referrer.
	if got := header("/trips/portugal/show", "Referrer-Policy"); got != "same-origin" {
		t.Error("Referrer-Policy", got)
	}
	if got := header(mapWorker, "Content-Type"); !strings.HasPrefix(got, "text/javascript") {
		t.Error("worker type", got)
	}
	lib := a.get("/static/js/map-lib.js", 200)
	if !strings.Contains(lib, "'"+path.Dir(mapWorker)+"/'") || !strings.Contains(lib, path.Base(mapWorker)) {
		t.Error("map-lib.js and map.go name different versions")
	}
}

func TestVendoredMapLibre(t *testing.T) {
	dir := "static/vendor/maplibre/6.23.1/"
	sums, err := assets.ReadFile(dir + "SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(sums)), "\n")
	if len(lines) != 4 {
		t.Fatal(len(lines), "files listed")
	}
	for _, line := range lines {
		want, name, _ := strings.Cut(line, "  ")
		b, err := assets.ReadFile(dir + name)
		if err != nil {
			t.Fatal(err)
		}
		if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != want {
			t.Error(name, "does not match its checksum")
		}
	}
}

func (a app) slides(p string) []Slide {
	a.t.Helper()
	m := regexp.MustCompile(`(?s)id="slides">(.*?)</script>`).FindStringSubmatch(a.get(p, 200))
	if m == nil {
		a.t.Fatal("no slide data")
	}
	var out []Slide
	if err := json.NewDecoder(bytes.NewReader([]byte(m[1]))).Decode(&out); err != nil {
		a.t.Fatal(err)
	}
	return out
}

func TestSlideMapData(t *testing.T) {
	a := newApp(t)
	for _, page := range []string{"show", "play"} {
		body := a.get("/trips/portugal/"+page+"?m=pena-palace", 200)
		for _, want := range []string{`class="map-corner" data-start="4"`, `aria-label="Expand map"`, `<dialog class="map-dialog"`, "/static/js/map.js", "© OpenStreetMap"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: no %q", page, want)
			}
		}
		for _, s := range a.slides("/trips/portugal/" + page) {
			if _, _, ok := album.Position(s.Lat, s.Lng); !ok {
				t.Errorf("%s: %s has no position", page, s.ID)
			}
		}
		// A trip without positions gets no map at all.
		body = a.get("/trips/lake-bled/"+page, 200)
		if strings.Contains(body, "map-corner") || strings.Contains(body, "map-dialog") || strings.Contains(body, "map.js") || strings.Contains(body, `"lat"`) {
			t.Errorf("%s: map on a trip with no positions", page)
		}
	}
	// A cleared position, or 0,0 left in the database, is not sent.
	a.post("/trips/portugal/moments/alfama", url.Values{"lat": {""}, "lng": {""}}, 303)
	err := a.store.Update(t.Context(), "portugal", func(tr *album.Trip) error {
		zero := 0.0
		m := tr.Moment("tram-28")
		m.Place.Lat, m.Place.Lng = &zero, &zero
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range a.slides("/trips/portugal/show") {
		if want := s.ID != "alfama" && s.ID != "tram-28"; (s.Lat != nil) != want || (s.Lng != nil) != want {
			t.Errorf("%s: position sent = %v", s.ID, s.Lat != nil)
		}
	}
}

func TestSavePosition(t *testing.T) {
	a := newApp(t)
	const edit = "/trips/portugal/moments/alfama"
	place := func() album.Place {
		tr := a.trip("portugal")
		return tr.Moment("alfama").Place
	}
	position := func() (float64, float64, bool) {
		p := place()
		return album.Position(p.Lat, p.Lng)
	}
	is := func(step string, lat, lng float64) {
		t.Helper()
		if a, b, ok := position(); !ok || a != lat || b != lng {
			t.Fatalf("%s: %v %v %v", step, a, b, ok)
		}
	}
	none := func(step string) {
		t.Helper()
		if p := place(); p.Lat != nil || p.Lng != nil {
			t.Fatalf("%s: position kept: %v %v", step, *p.Lat, *p.Lng)
		}
	}
	body := a.get(edit+"/edit", 200)
	for _, want := range []string{`name="lat" value="38.71177"`, `name="lng" value="-9.12838"`, `name="pin" id="pin" value=""`, `data-near="`, "Set on map"} {
		if !strings.Contains(body, want) {
			t.Errorf("edit page: no %q", want)
		}
	}
	// The form posts the unchanged fields with a new place: the position goes.
	form := func(name, lat, lng, pin string) url.Values {
		return url.Values{"place": {name}, "lat": {lat}, "lng": {lng}, "pin": {pin}}
	}
	a.post(edit, form("Alfama", "38.71177", "-9.12838", ""), 303)
	is("same place", 38.71177, -9.12838)
	a.post(edit, form("Baixa", "38.71177", "-9.12838", ""), 303)
	none("place changed")
	a.post(edit, form("Chiado", "38.7105", "-9.142", ""), 303)
	is("typed with a new place", 38.7105, -9.142)
	a.post(edit, form("Carmo", "38.7105", "-9.142", "set"), 303)
	is("picked with a new place", 38.7105, -9.142)
	a.post(edit, form("Carmo", "38.712", "-9.14", "set"), 303)
	is("moved pin", 38.712, -9.14)
	a.post(edit, form("Carmo", "", "", "set"), 303)
	none("cleared")
	a.post(edit, form("Carmo", "0", "0", "set"), 303)
	none("0,0")
	for _, bad := range [][2]string{{"91", "0"}, {"1", "181"}, {"NaN", "1"}, {"Inf", "1"}, {"38", ""}} {
		a.post(edit, form("Carmo", bad[0], bad[1], "set"), 400)
	}
	none("after invalid input")
}
