package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"travel-album/internal/album"
)

// shot is a JPEG saying it was taken at a time ("" = not saying).
func shot(taken string) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(1, 1, color.Black)
	var b bytes.Buffer
	jpeg.Encode(&b, img, nil)
	if taken == "" {
		return b.Bytes()
	}
	// A TIFF block: an EXIF directory holding DateTimeOriginal.
	tiff := []byte("II*\x00\x08\x00\x00\x00" + "\x01\x00" + "\x69\x87\x04\x00\x01\x00\x00\x00\x1a\x00\x00\x00" + "\x00\x00\x00\x00" +
		"\x01\x00" + "\x03\x90\x02\x00\x14\x00\x00\x00\x2c\x00\x00\x00" + "\x00\x00\x00\x00" + taken + "\x00")
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := append([]byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}, seg...)
	return append(append([]byte{0xFF, 0xD8}, app1...), b.Bytes()[2:]...)
}

// upload posts files to a trip as the page's script does, or as a plain form.
func upload(a app, trip string, keys []string, script bool, files ...[]byte) *httptest.ResponseRecorder {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for _, k := range keys {
		m.WriteField("key", k)
	}
	for _, f := range files {
		p, _ := m.CreateFormFile("photos", "a.jpg")
		p.Write(f)
	}
	m.Close()
	r := httptest.NewRequest("POST", "/trips/"+trip+"/photos", &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	if script {
		r.Header.Set("Accept", "application/json")
	}
	return a.do(r)
}

func TestAddPhotosToTrip(t *testing.T) {
	a := newApp(t)
	for _, path := range []string{"/trips/portugal", "/trips/portugal/import", "/trips/lake-bled"} {
		if body := a.get(path, 200); !strings.Contains(body, "/add\"") {
			t.Error(path, "offers no way to add photos")
		}
	}
	if body := a.get("/trips/portugal/add", 200); !strings.Contains(body, "From this device") || !strings.Contains(body, `href="/trips/portugal/drive"`) {
		t.Fatal("add page")
	}
	before := a.trip("portugal")
	count := before.PhotoCount()

	// One day inside the trip, one before, one after, and one undated.
	w := upload(a, "portugal", nil, false, shot("2026:05:12 09:25:00"), shot("2026:05:10 10:00:00"), shot("2026:05:18 11:00:00"), shot(""))
	if w.Code != 303 || w.Header().Get("Location") != "/trips/portugal/import?added=4&undated=1" {
		t.Fatal(w.Code, w.Header().Get("Location"), w.Body)
	}
	if body := a.get(w.Header().Get("Location"), 200); !strings.Contains(body, "4 photos added. 1 has no date") || !strings.Contains(body, "Sun 10 May") {
		t.Fatal("import screen does not report the upload")
	}
	after := a.trip("portugal")
	if after.PhotoCount() != count+4 || after.DateRange() != "10 to 18 May 2026" || after.Days[0].Date != "2026-05-10" {
		t.Fatal(after.PhotoCount(), after.DateRange())
	}
	unchanged := func() {
		t.Helper()
		now := a.trip("portugal")
		for _, p := range before.Photos {
			if q := now.Photo(p.ID); q == nil || q.Day != p.Day || q.MomentID != p.MomentID {
				t.Fatal("a photo moved", p.ID)
			}
		}
		for _, m := range before.Moments {
			if n := now.Moment(m.ID); n == nil || n.Day != m.Day || n.Time != m.Time || n.Title != m.Title || n.CoverID != m.CoverID {
				t.Fatal("a moment changed", m.ID)
			}
		}
	}
	unchanged()
	a.post("/trips/portugal/build", nil, 303)
	built := a.trip("portugal")
	unchanged()
	a.post("/trips/portugal/build", nil, 303)
	if again := a.trip("portugal"); len(again.Moments) != len(built.Moments) || len(built.Moments) <= len(before.Moments) {
		t.Fatal("moments", len(before.Moments), len(built.Moments), len(again.Moments))
	}
}

func TestAddPhotosPartialFailureAndRetry(t *testing.T) {
	a := newApp(t)
	keys := []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}
	send := func(files ...[]byte) (out added) {
		t.Helper()
		w := upload(a, "lake-bled", keys, true, files...)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	good := shot("2025:09:03 10:00:00")
	out := send(good, []byte("<html>"))
	if out.Added != 1 || len(out.Failed) != 1 || out.Failed[0].Index != 1 || out.Failed[0].Retry {
		t.Fatalf("%+v", out)
	}
	tr := a.trip("lake-bled")
	// The written month still fits the new day.
	if tr.DateRange() != "September 2025" || tr.PhotoCount() != 42 {
		t.Fatal(tr.DateRange(), tr.PhotoCount())
	}
	// Sent again, say after a lost answer, it is added once.
	objects := a.uploads()
	if out := send(good); out.Added != 1 || len(out.Failed) != 0 {
		t.Fatalf("%+v", out)
	}
	if a.trip("lake-bled").PhotoCount() != 42 || a.uploads() != objects {
		t.Fatal("added twice")
	}
	a.blobs.Fail(errors.New("down"))
	keys = []string{strings.Repeat("c", 32)}
	if out := send(shot("2025:10:01 10:00:00")); out.Added != 0 || len(out.Failed) != 1 || !out.Failed[0].Retry {
		t.Fatalf("%+v", out)
	}
	a.blobs.Fail(nil)
	if out := send(shot("2025:10:01 10:00:00")); out.Added != 1 {
		t.Fatalf("%+v", out)
	}
	if got := a.trip("lake-bled").DateRange(); got != "3 September to 1 October 2025" {
		t.Fatal(got)
	}
	// A plain form lists what failed and links to what did not.
	w := upload(a, "lake-bled", nil, false, shot(""), []byte("nope"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "1 file could not be added") || !strings.Contains(w.Body.String(), "added=1&amp;undated=1") {
		t.Fatal(w.Code, w.Body)
	}
}

func TestAddPhotosLimits(t *testing.T) {
	a := newApp(t)
	oldRequest, oldFiles := maxRequest, maxFiles
	defer func() { maxRequest, maxFiles = oldRequest, oldFiles }()
	maxFiles = 2
	if w := upload(a, "portugal", nil, false, png, png, png); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "nothing was added") {
		t.Fatal(w.Code)
	}
	maxRequest = 1000
	if w := upload(a, "portugal", nil, false, shot("")); w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "nothing was added") {
		t.Fatal(w.Code)
	}
	if a.uploads() != 0 {
		t.Fatal("stored something")
	}
	if w := upload(a, "nope", nil, false, png); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

// A trip with a timeline takes uploads onto it after the last batch; one without
// is checked first.
func TestUploadJoinsTheTimeline(t *testing.T) {
	a := newApp(t)
	tr, err := a.store.Create(context.Background(), album.Trip{Name: "New"})
	if err != nil {
		t.Fatal(err)
	}
	placed := func() (n int) {
		for _, p := range a.trip(tr.ID).Photos {
			if p.MomentID != "" {
				n++
			}
		}
		return n
	}
	upload(a, tr.ID, nil, false, shot("2026:05:12 09:00:00"), shot(""))
	if placed() != 0 {
		t.Fatal("built before the first review")
	}
	a.post("/trips/new-2/build", nil, 303)
	if placed() != 1 {
		t.Fatal("not built")
	}
	first := a.trip(tr.ID).Moments[0]
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	m.WriteField("more", "1")
	p, _ := m.CreateFormFile("photos", "a.jpg")
	p.Write(shot("2026:05:12 09:10:00"))
	m.Close()
	r := httptest.NewRequest("POST", "/trips/"+tr.ID+"/photos", &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	a.do(r)
	if placed() != 1 {
		t.Fatal("built before the last batch")
	}
	upload(a, tr.ID, nil, true, shot("2026:05:13 18:00:00"))
	now := a.trip(tr.ID)
	if placed() != 3 || len(now.Moments) != 2 || len(now.MomentPhotos(first.ID)) != 2 {
		t.Fatalf("placed %d, moments %+v", placed(), now.Moments)
	}
	if body := a.get("/trips/new-2/import", 200); !strings.Contains(body, "Photos with a date are on the timeline") || !strings.Contains(body, "1 photo has no date") {
		t.Fatal("import screen")
	}
	// Giving the last one a day puts it there too.
	for _, p := range now.Photos {
		if p.Day == "" {
			a.post("/trips/new-2/import/assign", url.Values{"day_" + p.ID: {"2026-05-13"}}, 303)
		}
	}
	if placed() != 4 {
		t.Fatal("a photo given a day is still waiting")
	}
}

func TestAddHEIC(t *testing.T) {
	a := newApp(t)
	file, err := os.ReadFile("../intake/testdata/tram.heic")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/trips/new", "/trips/portugal/add"} {
		if body := a.get(path, 200); !strings.Contains(body, "image/heic,image/heif,.heic,.heif") {
			t.Error(path, "does not offer HEIC")
		}
	}
	trip := a.newTrip("Heic")
	var out added
	if err := json.Unmarshal(upload(a, trip, nil, true, file, file[:len(file)/2]).Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Added != 1 || len(out.Failed) != 1 || out.Failed[0].Error != "This HEIC photo could not be read" || out.Failed[0].Retry {
		t.Fatalf("%+v", out)
	}
	p := a.trip(trip).Photos[0]
	if p.Day != "2026-05-14" || !strings.HasSuffix(p.URL, ".jpg") || p.Lat == nil || a.uploads() != 2 {
		t.Fatal(p, a.uploads())
	}
	if out := a.send(trip, file); len(out.Skipped) != 1 || out.Skipped[0].Why != "The same file is already here" {
		t.Fatalf("%+v", out)
	}

	// A new trip takes all its photos or none.
	w := a.multipart("/trips/new", map[string]string{"name": "Broken"}, file, file[:len(file)/2])
	if w.Code != 400 || !strings.Contains(w.Body.String(), "could not be read as a HEIC photo") || a.uploads() != 2 {
		t.Fatal(w.Code, a.uploads(), w.Body)
	}
}
