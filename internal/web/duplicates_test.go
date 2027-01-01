package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/drive/drivetest"
	"travel-album/internal/intake"
	"travel-album/internal/match"
)

// view draws a detailed scene: the same seed is the same place.
func view(seed uint64) *image.RGBA {
	r := rand.New(rand.NewPCG(seed, 5))
	img := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	colour := func() [3]int { return [3]int{r.IntN(256), r.IntN(256), r.IntN(256)} }
	top, bottom := colour(), colour()
	for y := range 1200 {
		for x := range 1600 {
			i := img.PixOffset(x, y)
			for c := range 3 {
				img.Pix[i+c] = uint8((top[c]*(1200-y) + bottom[c]*y) / 1200)
			}
			img.Pix[i+3] = 255
		}
	}
	for range 70 {
		c := colour()
		box(img, r.IntN(1600), r.IntN(1200), 40+r.IntN(260), 40+r.IntN(220), c)
	}
	return img
}

func box(img *image.RGBA, x, y, w, h int, c [3]int) {
	for j := y; j < min(1200, y+h); j++ {
		for i := x; i < min(1600, x+w); i++ {
			copy(img.Pix[img.PixOffset(i, j):], []uint8{uint8(c[0]), uint8(c[1]), uint8(c[2])})
		}
	}
}

func encoded(img *image.RGBA, long, quality int) []byte {
	if w := img.Rect.Dx(); w != long {
		img = match.Average(img, long, img.Rect.Dy()*long/w)
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: quality})
	return b.Bytes()
}

// camera is a picture as a camera writes it; whatsapp as WhatsApp passes it on.
func camera(seed uint64, taken string) []byte { return tagged(encoded(view(seed), 1600, 92), taken, 0) }
func whatsapp(seed uint64) []byte             { return encoded(view(seed), 800, 70) }

// tagged adds an EXIF block with a capture time and an orientation.
func tagged(j []byte, taken string, orientation uint16) []byte {
	if taken == "" && orientation == 0 {
		return j
	}
	le := binary.LittleEndian
	entry := func(tag, typ uint16, count, value uint32) []byte {
		e := le.AppendUint16(le.AppendUint16(nil, tag), typ)
		return le.AppendUint32(le.AppendUint32(e, count), value)
	}
	tiff := []byte("II*\x00\x08\x00\x00\x00")
	tiff = le.AppendUint16(tiff, 2)
	tiff = append(tiff, entry(0x0112, 3, 1, uint32(max(orientation, 1)))...)
	tiff = append(tiff, entry(0x8769, 4, 1, 38)...)
	tiff = le.AppendUint32(tiff, 0)
	tiff = le.AppendUint16(tiff, 1)
	tiff = append(tiff, entry(0x9003, 2, 20, 56)...)
	tiff = le.AppendUint32(tiff, 0)
	if taken == "" {
		taken = strings.Repeat(" ", 19)
	}
	tiff = append(tiff, taken+"\x00"...)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := append([]byte{0xFF, 0xE1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}, seg...)
	return append(append([]byte{0xFF, 0xD8}, app1...), j[2:]...)
}

// trip makes an empty trip.
func (a app) newTrip(name string) string {
	a.t.Helper()
	tr, err := a.store.Create(context.Background(), album.Trip{Name: name})
	if err != nil {
		a.t.Fatal(err)
	}
	return tr.ID
}

// send uploads as the page's script does.
func (a app) send(trip string, files ...[]byte) added {
	a.t.Helper()
	w := upload(a, trip, nil, true, files...)
	var out added
	if w.Code != 200 {
		a.t.Fatal(w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		a.t.Fatal(err)
	}
	if len(out.Failed) > 0 {
		a.t.Fatalf("%+v", out.Failed)
	}
	return out
}

func (a app) counts(trip string) (pairs, skips int) {
	a.t.Helper()
	pairs, skips, err := a.store.ReviewCounts(context.Background(), trip)
	if err != nil {
		a.t.Fatal(err)
	}
	return pairs, skips
}

// expect checks the photos of a trip, the objects stored and what awaits review.
func (a app) expect(trip string, photos, objects, pairs, skips int) album.Trip {
	a.t.Helper()
	t := a.trip(trip)
	p, s := a.counts(trip)
	if len(t.Photos) != photos || a.uploads() != objects || p != pairs || s != skips {
		a.t.Fatalf("photos %d objects %d pairs %d skips %d, want %d %d %d %d", len(t.Photos), a.uploads(), p, s, photos, objects, pairs, skips)
	}
	return t
}

func (a app) exec(sql string, args ...any) {
	a.t.Helper()
	c, err := pgx.Connect(context.Background(), a.url)
	if err != nil {
		a.t.Fatal(err)
	}
	defer c.Close(context.Background())
	if _, err := c.Exec(context.Background(), sql, args...); err != nil {
		a.t.Fatal(err)
	}
}

func TestExactAndCopyAfterOriginal(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	original := camera(1, "2026:05:12 10:00:00")
	a.send(id, original)
	a.expect(id, 1, 2, 0, 0)
	out := a.send(id, original)
	if len(out.Skipped) != 1 || out.Skipped[0].Why != "The same file is already here" || out.Skipped[0].Match == "" || out.Added != 0 {
		t.Fatalf("%+v", out)
	}
	a.expect(id, 1, 2, 0, 1)
	out = a.send(id, whatsapp(1))
	if len(out.Skipped) != 1 || out.Skipped[0].Why != "The same picture is already here" {
		t.Fatalf("%+v", out)
	}
	a.expect(id, 1, 2, 0, 2)
	// The same file again is the same record.
	a.send(id, whatsapp(1))
	a.expect(id, 1, 2, 0, 2)
	body := a.get("/trips/"+id+"/duplicates", 200)
	for _, want := range []string{"2 files not added as new", "Add anyway", "the same file is already here", "800 × 600"} {
		if !strings.Contains(body, want) {
			t.Error("missing", want)
		}
	}
	for _, page := range []string{"/trips/" + id, "/trips/" + id + "/import"} {
		if !strings.Contains(a.get(page, 200), "/duplicates\"") {
			t.Error("no link on", page)
		}
	}
	a.post("/trips/"+id+"/duplicates/skips/dismiss", url.Values{}, 303)
	a.expect(id, 1, 2, 0, 0)
}

func TestBetterCopyReplaces(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	a.send(id, whatsapp(1))
	// The user sorts it, captions the moment and makes it every kind of cover.
	first := a.trip(id).Photos[0]
	a.post("/trips/"+id+"/import/assign", url.Values{"day_" + first.ID: {"2026-06-01"}}, 303)
	a.post("/trips/"+id+"/build", nil, 303)
	before := a.trip(id)
	moment := before.Moments[0]
	a.exec(`UPDATE photos SET alt = 'Our alt', object_position = '10% 20%' WHERE trip_id = $1`, id)
	a.exec(`UPDATE trips SET cover_url = $2 WHERE id = $1`, id, first.URL)
	a.exec(`UPDATE days SET cover_id = $2 WHERE trip_id = $1`, id, first.ID)

	out := a.send(id, camera(1, "2026:05:12 10:00:00"))
	if out.Improved != 1 || out.Added != 0 || len(out.Skipped) != 0 {
		t.Fatalf("%+v", out)
	}
	after := a.expect(id, 1, 2, 0, 1)
	p := after.Photos[0]
	if p.ID != first.ID || p.URL == first.URL || p.Thumb == first.Thumb || p.Alt != "Our alt" || p.ObjectPosition != "10% 20%" ||
		p.MomentID != moment.ID || p.Day != "2026-06-01" || p.TakenAt == nil {
		t.Fatalf("%+v", p)
	}
	if after.Moments[0].CoverID != p.ID || after.Days[0].CoverID != p.ID || after.Cover.URL != p.URL || len(after.Days) != 1 {
		t.Fatalf("%+v %+v", after.Cover, after.Days)
	}
	a.get(p.URL, 200)
	a.get(first.URL, 404)
	// The poorer copy, sent again, is known by its file.
	a.send(id, whatsapp(1))
	a.expect(id, 1, 2, 0, 2)
}

func TestPoorerCopyLendsDateAndUserDayStays(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	a.send(id, camera(1, ""), camera(2, ""))
	photos := a.trip(id).Photos
	// The user gave the second a day and took it away again.
	a.post("/trips/"+id+"/import/assign", url.Values{"day_" + photos[1].ID: {"2026-06-01"}}, 303)
	a.post("/trips/"+id+"/import/assign", url.Values{"day_" + photos[1].ID: {"none"}}, 303)
	small := func(seed uint64) []byte { return tagged(whatsapp(seed), "2026:05:12 10:00:00", 0) }
	out := a.send(id, small(1), small(2))
	if len(out.Skipped) != 2 {
		t.Fatalf("%+v", out)
	}
	tr := a.expect(id, 2, 4, 0, 2)
	one, two := tr.Photo(photos[0].ID), tr.Photo(photos[1].ID)
	if one.TakenAt == nil || one.Day != "2026-05-12" || two.TakenAt == nil || two.Day != "" {
		t.Fatalf("%+v %+v", one, two)
	}
}

func TestSameBatch(t *testing.T) {
	a := newApp(t)
	w := a.multipart("/trips/new", map[string]string{"name": "Batch"}, whatsapp(1), camera(1, "2026:05:12 10:00:00"), whatsapp(1))
	to := w.Header().Get("Location")
	if w.Code != 303 || !strings.Contains(to, "added=1") || !strings.Contains(to, "improved=1") || !strings.Contains(to, "skipped=1") {
		t.Fatal(w.Code, to, w.Body)
	}
	tr := a.expect("batch", 1, 2, 0, 2)
	if tr.Photos[0].TakenAt == nil || len(tr.Days) != 1 {
		t.Fatalf("%+v %+v", tr.Photos[0], tr.Days)
	}
	a.get(tr.Photos[0].URL, 200)
	if body := a.get(to, 200); !strings.Contains(body, "1 was skipped as already here. 1 replaced a poorer copy.") {
		t.Fatal("no notice")
	}
	w = upload(a, "batch", nil, false, camera(2, ""), camera(2, ""))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "1 file skipped") {
		t.Fatal(w.Code, w.Body)
	}
	a.expect("batch", 2, 4, 0, 3)
}

func TestConcurrentIntake(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	files := [][]byte{camera(1, ""), whatsapp(1), camera(1, ""), whatsapp(1), camera(1, ""), whatsapp(1)}
	var wg sync.WaitGroup
	for _, f := range files {
		wg.Go(func() {
			if w := upload(a, id, nil, true, f); w.Code != 200 || strings.Contains(w.Body.String(), `"error"`) {
				t.Error(w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	tr := a.trip(id)
	if len(tr.Photos) != 1 || a.uploads() != 2 {
		t.Fatal(len(tr.Photos), a.uploads())
	}
	if up := a.do(httptest.NewRequest("GET", tr.Photos[0].URL, nil)); up.Code != 200 || !bytes.Equal(up.Body.Bytes(), files[0]) {
		t.Fatal("not the better copy")
	}
}

func TestKeptForTheUserToDecide(t *testing.T) {
	a := newApp(t)
	// A burst: two times, the same pixels but for the file.
	burst := a.newTrip("Burst")
	a.send(burst, camera(1, "2026:05:12 10:00:00"), camera(1, "2026:05:12 10:00:01"))
	a.expect(burst, 2, 4, 1, 0)
	// A subject that moved, with no times.
	moved := view(2)
	box(moved, 700, 600, 90, 200, [3]int{10, 10, 10})
	step := view(2)
	box(step, 800, 600, 90, 200, [3]int{10, 10, 10})
	walk := a.newTrip("Walk")
	a.send(walk, encoded(moved, 1600, 85), encoded(step, 1600, 85))
	a.expect(walk, 2, 8, 1, 0)
	// Flat pictures say too little.
	flat := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for i := range flat.Pix {
		flat.Pix[i] = 30
	}
	box(flat, 300, 900, 200, 60, [3]int{220, 200, 90}) // a few lights
	dark := a.newTrip("Dark")
	a.send(dark, encoded(flat, 1600, 90), encoded(flat, 800, 70))
	a.expect(dark, 2, 12, 1, 0)
	// The same place, framed differently.
	scene := a.newTrip("Scene")
	big := view(3)
	crop := image.NewRGBA(image.Rect(0, 0, 1400, 1050))
	for y := range 1050 {
		copy(crop.Pix[y*crop.Stride:][:1400*4], big.Pix[(y+60)*big.Stride+80*4:])
	}
	a.send(scene, encoded(big, 1600, 90), encoded(crop, 1400, 90))
	if tr := a.trip(scene); len(tr.Photos) != 2 {
		t.Fatal("a framing was dropped")
	}
}

func TestOrientationAndOtherTrips(t *testing.T) {
	a := newApp(t)
	one, two := a.newTrip("One"), a.newTrip("Two")
	// Stored sideways, with a tag to turn it; and a copy already turned.
	sideways := tagged(encoded(view(1), 1600, 92), "", 6)
	upright := match.Upright(view(1), 6)
	a.send(one, sideways)
	out := a.send(one, encoded(upright, 900, 75))
	if len(out.Skipped) != 1 {
		t.Fatalf("%+v", out)
	}
	a.send(two, sideways)
	a.expect(one, 1, 4, 0, 1)
	a.expect(two, 1, 4, 0, 0)
}

// anyway posts a file to "Add anyway".
func (a app) anyway(path string, file []byte) string {
	a.t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	if file != nil {
		p, _ := m.CreateFormFile("photo", "again.jpg")
		p.Write(file)
	}
	m.Close()
	r := httptest.NewRequest("POST", path, &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := a.do(r)
	if w.Code != 303 {
		a.t.Fatal(w.Code, w.Body)
	}
	return w.Header().Get("Location")
}

var addAction = regexp.MustCompile(`action="(/trips/[^"]+/skips/[^"]+/add)"`)

func TestAddAnyway(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	a.send(id, camera(1, ""), whatsapp(1))
	m := addAction.FindStringSubmatch(a.get("/trips/"+id+"/duplicates", 200))
	if m == nil {
		t.Fatal("no way to add it")
	}
	if to := a.anyway(m[1], whatsapp(2)); !strings.HasSuffix(to, "msg=wrong") {
		t.Fatal(to)
	}
	if to := a.anyway(m[1], nil); !strings.HasSuffix(to, "msg=nofile") {
		t.Fatal(to)
	}
	a.expect(id, 1, 2, 0, 1)
	if to := a.anyway(m[1], whatsapp(1)); !strings.HasSuffix(to, "msg=added") {
		t.Fatal(to)
	}
	a.expect(id, 2, 4, 0, 0)
	if to := a.anyway(m[1], whatsapp(1)); !strings.HasSuffix(to, "msg=gone") {
		t.Fatal(to)
	}
	a.send(id, whatsapp(1))
	a.expect(id, 2, 4, 0, 1)
	// The script sends the file again with "anyway".
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	mw.WriteField("anyway", "1")
	p, _ := mw.CreateFormFile("photos", "a.jpg")
	p.Write(camera(1, ""))
	mw.Close()
	r := httptest.NewRequest("POST", "/trips/"+id+"/photos", &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Accept", "application/json")
	if w := a.do(r); !strings.Contains(w.Body.String(), `"added":1`) {
		t.Fatal(w.Body)
	}
	a.expect(id, 3, 6, 0, 1)
	// Sending a skipped file again with "anyway" clears its record.
	b.Reset()
	mw = multipart.NewWriter(&b)
	mw.WriteField("anyway", "1")
	p, _ = mw.CreateFormFile("photos", "a.jpg")
	p.Write(whatsapp(1))
	mw.Close()
	r = httptest.NewRequest("POST", "/trips/"+id+"/photos", &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	a.do(r)
	a.expect(id, 4, 8, 0, 0)
}

func TestKeepBothAndKeepOne(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	first, second, third := camera(1, "2026:05:12 10:00:00"), camera(1, "2026:05:12 10:00:02"), camera(2, "2026:05:12 15:00:00")
	a.send(id, first, second, third, camera(2, "2026:05:12 15:00:03"))
	a.post("/trips/"+id+"/build", nil, 303)
	tr := a.expect(id, 4, 8, 2, 0)
	body := a.get("/trips/"+id+"/duplicates", 200)
	if !strings.Contains(body, "2 similar pairs") || !strings.Contains(body, "Keep both") || !strings.Contains(body, "12 May 2026, 10:00") {
		t.Fatal("pairs page")
	}
	pairs, err := a.store.Pairs(context.Background(), id, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	byTime := func(at string) string {
		for _, p := range tr.Photos {
			if p.TakenAt.Format("15:04:05") == at {
				return p.ID
			}
		}
		t.Fatal(at)
		return ""
	}
	a.post("/trips/"+id+"/duplicates/keep-both", url.Values{"a": {byTime("15:00:00")}, "b": {byTime("15:00:03")}}, 303)
	a.expect(id, 4, 8, 1, 0)
	if len(pairs) != 2 {
		t.Fatal(pairs)
	}
	// Removing is asked about first, and the cover goes to the one kept.
	keep, drop := byTime("10:00:02"), byTime("10:00:00")
	a.exec(`UPDATE moments SET cover_id = $2 WHERE trip_id = $1 AND cover_id IS NOT NULL AND id = (SELECT moment_id FROM photos WHERE trip_id = $1 AND id = $2)`, id, drop)
	gone := tr.Photo(drop)
	a.exec(`UPDATE trips SET cover_url = $2 WHERE id = $1`, id, gone.URL)
	q := url.Values{"keep": {keep}, "drop": {drop}}
	if body := a.get("/trips/"+id+"/duplicates/remove?"+q.Encode(), 200); !strings.Contains(body, "Remove the other photo") {
		t.Fatal("no question")
	}
	a.expect(id, 4, 8, 1, 0)
	if to := a.post("/trips/"+id+"/duplicates/remove", q, 303); !strings.HasSuffix(to, "msg=removed") {
		t.Fatal(to)
	}
	after := a.expect(id, 3, 6, 0, 0)
	m := after.Moment(after.Photo(keep).MomentID)
	if after.Photo(drop) != nil || m == nil || m.CoverID != keep || after.Cover.URL != after.Photo(keep).URL {
		t.Fatalf("%+v %+v", m, after.Cover)
	}
	a.get(gone.URL, 404)
	// Pressed twice, nothing more goes; and the removed file does not return.
	if to := a.post("/trips/"+id+"/duplicates/remove", q, 303); !strings.HasSuffix(to, "msg=gone") {
		t.Fatal(to)
	}
	a.send(id, first)
	a.expect(id, 3, 6, 0, 1)
}

func TestMomentEditorMatches(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	a.send(id, camera(1, ""), camera(2, "2026:05:12 09:00:00"))
	a.post("/trips/"+id+"/build", nil, 303)
	tr := a.trip(id)
	var loose, sorted album.Photo
	for _, p := range tr.Photos {
		if p.MomentID == "" {
			loose = p
		} else {
			sorted = p
		}
	}
	w := a.multipart("/trips/"+id+"/moments", map[string]string{"title": "Lunch", "day": "2026-05-13", "category": "Food"},
		whatsapp(1), whatsapp(2), camera(3, ""))
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "skipped=2") {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	after := a.expect(id, 3, 6, 0, 2)
	var lunch album.Moment
	for _, m := range after.Moments {
		if m.Title == "Lunch" {
			lunch = m
		}
	}
	if after.Photo(loose.ID).MomentID != lunch.ID || after.Photo(sorted.ID).MomentID != sorted.MomentID || len(after.MomentPhotos(lunch.ID)) != 2 {
		t.Fatalf("%+v", after.Photos)
	}
	if body := a.get(w.Header().Get("Location"), 200); !strings.Contains(body, "2 were skipped") {
		t.Fatal("no notice")
	}
}

func TestFailedReplacementKeepsTheOld(t *testing.T) {
	a := newApp(t)
	id := a.newTrip("One")
	a.send(id, whatsapp(1))
	before := a.trip(id).Photos[0]
	a.exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'refused'; END $$;
		CREATE TRIGGER refuse BEFORE UPDATE ON photos FOR EACH ROW EXECUTE FUNCTION refuse()`)
	w := upload(a, id, nil, true, camera(1, ""))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"retry":true`) {
		t.Fatal(w.Code, w.Body)
	}
	a.expect(id, 1, 2, 0, 0)
	if w := a.multipart("/trips/"+id+"/moments", map[string]string{"title": "x", "day": "2026-05-13", "category": "Food"}, camera(1, "")); w.Code != 500 {
		t.Fatal(w.Code)
	}
	if a.trip(id).Photos[0].URL != before.URL {
		t.Fatal("changed")
	}
	a.expect(id, 1, 2, 0, 0)
	a.get(before.URL, 200)
}

// stopping ends a run when its left-th file is asked for.
type stopping struct {
	blob.Store
	left int
	stop context.CancelFunc
}

func (s *stopping) Get(ctx context.Context, name string) (io.ReadSeekCloser, blob.Info, error) {
	if s.left--; s.left == 0 {
		s.stop()
		return nil, blob.Info{}, ctx.Err()
	}
	return s.Store.Get(ctx, name)
}

func TestBackfill(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	id := a.newTrip("One")
	a.send(id, camera(1, ""), camera(2, ""), camera(3, ""))
	// As the album was before: duplicates in it, and nothing fingerprinted.
	a.exec(`DELETE FROM photo_prints`)
	a.send(id, camera(1, ""), whatsapp(2))
	a.exec(`DELETE FROM photo_prints`)
	a.expect(id, 5, 10, 0, 0)
	a.exec(`UPDATE photos SET url = '/uploads/00000000000000000000000000000000.jpg' WHERE trip_id = $1 AND position = 2`, id)

	// Stopped part way, it carries on where it was.
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	intake.Backfill(stop, a.store, &stopping{Store: a.blobs, left: 3, stop: cancel}, 0)
	left, err := a.store.Unprinted(ctx, "", "", 100)
	if err != nil || len(left) == 0 || len(left) == 5 {
		t.Fatal(len(left), err)
	}
	intake.Backfill(ctx, a.store, a.blobs, 0)
	if left, err := a.store.Unprinted(ctx, "", "", 100); err != nil || len(left) != 0 {
		t.Fatal(len(left), err)
	}
	// Both duplicates are suggested; nothing is removed, and the sample trips'
	// repeating pictures are left alone.
	a.expect(id, 5, 10, 2, 0)
	if pairs, skips := a.counts("portugal"); pairs != 0 || skips != 0 {
		t.Fatal(pairs, skips)
	}
	pairs, err := a.store.Pairs(ctx, id, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	a.post("/trips/"+id+"/duplicates/keep-both", url.Values{"a": {pairs[0].A.ID}, "b": {pairs[0].B.ID}}, 303)
	a.exec(`DELETE FROM photo_prints`)
	intake.Backfill(ctx, a.store, a.blobs, 0)
	a.expect(id, 5, 10, 1, 0)
}

func TestDriveDuplicates(t *testing.T) {
	a, g, s := newDriveApp(t)
	ctx := context.Background()
	id := a.newTrip("One")
	original := camera(1, "2026:05:12 10:00:00")
	a.send(id, original, whatsapp(2))
	small := a.trip(id).Photos[1]
	g.Add(
		drivetest.File{ID: "folder-one-1", Name: "One", Mime: drivetest.Folder},
		// The first picture again, as Drive shows it; the second, better.
		drivetest.File{ID: "d1", Name: "one.jpg", Mime: "image/jpeg", Parent: "folder-one-1", Thumb: encoded(view(1), 1600, 80), Time: "2026:05:12 10:00:00"},
		drivetest.File{ID: "d2", Name: "two.jpg", Mime: "image/jpeg", Parent: "folder-one-1", Thumb: encoded(view(2), 1600, 85), Time: "2026:05:13 11:00:00"},
		drivetest.File{ID: "d3", Name: "three.jpg", Mime: "image/jpeg", Parent: "folder-one-1", Thumb: encoded(view(3), 1600, 85)},
	)
	signIn(a, "/drive")
	if err := a.store.LinkDrive(ctx, id, "folder-one-1", "One", ""); err != nil {
		t.Fatal(err)
	}
	sync := func() album.DriveLink {
		t.Helper()
		if err := s.SyncTrip(ctx, id); err != nil {
			t.Fatal(err)
		}
		l, err := a.store.DriveLink(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := sync()
	if l.Added != 1 || l.Skips["duplicate"] != 1 || l.Skips["improved"] != 1 || l.Failed != 0 {
		t.Fatalf("%+v", l)
	}
	tr := a.expect(id, 3, 6, 0, 2)
	if p := tr.Photo(small.ID); p.URL == small.URL || p.TakenAt == nil || p.Day != "2026-05-13" {
		t.Fatalf("%+v", p)
	}
	body := a.get("/trips/"+id+"/drive", 200)
	if !strings.Contains(body, "1 duplicate") || strings.Contains(body, "improved") || !strings.Contains(body, "/duplicates\"") {
		t.Fatal("drive page")
	}
	// It stays skipped, and "Add anyway" fetches it and survives later syncs.
	if l = sync(); l.Added != 0 || l.Skips["duplicate"] != 1 || l.Present != 2 {
		t.Fatalf("%+v", l)
	}
	m := addAction.FindStringSubmatch(a.get("/trips/"+id+"/duplicates", 200))
	if m == nil {
		t.Fatal("no way to add it")
	}
	if to := a.post(m[1], nil, 303); !strings.HasSuffix(to, "msg=fetching") {
		t.Fatal(to)
	}
	if l = sync(); l.Added != 1 {
		t.Fatalf("%+v", l)
	}
	a.expect(id, 4, 8, 0, 1)
	if l = sync(); l.Added != 0 || l.Present != 3 || len(l.Skips) != 0 {
		t.Fatalf("%+v", l)
	}
	a.expect(id, 4, 8, 0, 1)
	// A file whose checksum is already known is not even fetched.
	other := a.newTrip("Two")
	a.send(other, original)
	g.Add(drivetest.File{ID: "folder-two-1", Name: "Two", Mime: drivetest.Folder},
		drivetest.File{ID: "e1", Name: "e.jpg", Mime: "image/jpeg", Parent: "folder-two-1"})
	a.exec(`UPDATE photo_prints SET md5 = 'md5-e1' WHERE trip_id = $1`, other)
	if err := a.store.LinkDrive(ctx, other, "folder-two-1", "Two", ""); err != nil {
		t.Fatal(err)
	}
	fetched := g.Count("/thumb/e1")
	if err := s.SyncTrip(ctx, other); err != nil {
		t.Fatal(err)
	}
	if tr := a.trip(other); len(tr.Photos) != 1 || g.Count("/thumb/e1") != fetched {
		t.Fatal(len(tr.Photos))
	}
}
