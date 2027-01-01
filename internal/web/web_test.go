package web

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/blob/blobtest"
	"travel-album/internal/testdb"

	"github.com/jackc/pgx/v5"
)

type app struct {
	t     *testing.T
	blobs *blobtest.Memory
	url   string // database
	store *album.Store
	h     http.Handler
}

func newApp(t *testing.T) app {
	blobs := &blobtest.Memory{}
	a := newAppWith(t, blobs)
	a.blobs = blobs
	return a
}

func newAppWith(t *testing.T, blobs blob.Store) app {
	url := testdb.URL(t)
	store, err := album.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	h, err := New(store, blobs)
	if err != nil {
		t.Fatal(err)
	}
	return app{t: t, url: url, store: store, h: h}
}

func (a app) do(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

func (a app) get(path string, want int) string {
	a.t.Helper()
	w := a.do(httptest.NewRequest("GET", path, nil))
	if w.Code != want {
		a.t.Fatalf("GET %s: %d, want %d: %s", path, w.Code, want, w.Body)
	}
	return w.Body.String()
}

func (a app) post(path string, form url.Values, want int) string {
	a.t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := a.do(r)
	if w.Code != want {
		a.t.Fatalf("POST %s: %d, want %d: %s", path, w.Code, want, w.Body)
	}
	return w.Header().Get("Location")
}

func (a app) multipart(path string, fields map[string]string, files ...[]byte) *httptest.ResponseRecorder {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for k, v := range fields {
		m.WriteField(k, v)
	}
	for _, f := range files {
		p, _ := m.CreateFormFile("photos", "../../evil.html")
		p.Write(f)
	}
	m.Close()
	r := httptest.NewRequest("POST", path, &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	return a.do(r)
}

func (a app) trip(id string) album.Trip {
	a.t.Helper()
	tr, err := a.store.Trip(context.Background(), id)
	if err != nil {
		a.t.Fatal(id, err)
	}
	return tr
}

func (a app) uploads() int { return a.blobs.Len() }

var png = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)

func gets(id string) []string {
	u := "/trips/" + id
	return []string{u, u + "/import", u + "/places", u + "/places?category=Food", u + "/places?days=all", u + "/map", u + "/map?view=trip", u + "/moments/new", u + "/open", u + "/show", u + "/theme"}
}

func TestPages(t *testing.T) {
	a := newApp(t)
	a.get("/", 200)
	a.get("/trips/new", 200)
	for _, id := range []string{"portugal", "lake-bled", "merzouga-dunes"} {
		for _, p := range gets(id) {
			a.get(p, 200)
		}
	}
	a.get("/trips/portugal/moments/pena-palace/edit", 200)
	for _, p := range []string{"/nope", "/trips/nope", "/trips/nope/show", "/trips/portugal/moments/nope/edit", "/static/", "/static/css/"} {
		a.get(p, 404)
	}
	a.get("/healthz", 200)
	a.get("/trips/%00", 404)
	a.get("/trips/%ff", 404)
	a.get("/static/css/base.css", 200)
	a.get("/static/photos/tram.jpg", 200)
	if body := a.get("/trips/portugal/import", 200); !strings.Contains(body, "58 photos sorted into five days") || !strings.Contains(body, "6 photos have no date") {
		t.Fatal("import screen does not match the design")
	}
	if body := a.get("/trips/portugal/show?m=pena-palace", 200); !regexp.MustCompile(`id="slides">\[\{"index":0,`).MatchString(body) || !regexp.MustCompile(`<h1>Pena Palace in the fog</h1>`).MatchString(body) {
		t.Fatal("slide data missing:", body)
	}
	if body := a.get("/trips/portugal/places?category=Food&days=all", 200); strings.Contains(body, "Pena Palace") || !strings.Contains(body, "Manteigaria") {
		t.Fatal("category filter")
	}
}

// Every POST answers for unknown trips and moments.
func TestUnknownPosts(t *testing.T) {
	a := newApp(t)
	for _, p := range []string{"/trips/nope/build", "/trips/nope/import/assign", "/trips/nope/moments", "/trips/portugal/moments/nope"} {
		a.post(p, nil, 404)
	}
}

func TestTripFlow(t *testing.T) {
	a := newApp(t)
	w := a.multipart("/trips/new", map[string]string{"name": "New"}, png, append(png[:len(png):len(png)], 1))
	if w.Code != 303 || w.Header().Get("Location") != "/trips/new-2/import" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	for _, p := range gets("new-2") { // photos but no dates or moments
		a.get(p, 200)
	}
	tr := a.trip("new-2")
	if len(tr.Photos) != 2 || a.uploads() != 2 {
		t.Fatal("photos not saved")
	}
	up := a.do(httptest.NewRequest("GET", tr.Photos[0].URL, nil))
	if up.Code != 200 || up.Header().Get("Content-Type") != "image/png" || up.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(up.Code, up.Header())
	}
	ids := []string{tr.Photos[0].ID, tr.Photos[1].ID}
	a.post("/trips/new-2/import/assign", url.Values{"photo": ids, "newday": {"2026-06-01"}}, 303)
	a.post("/trips/new-2/import/assign", url.Values{"day_" + ids[0]: {"bad"}}, 400)
	a.post("/trips/new-2/import/assign", url.Values{"day_zzz": {"2026-06-01"}}, 400)
	a.post("/trips/new-2/build", nil, 303)
	a.post("/trips/new-2/build", nil, 303)
	if tr = a.trip("new-2"); len(tr.Moments) != 1 {
		t.Fatal("want one moment", tr.Moments)
	}
	a.post("/trips/new-2/import/assign", url.Values{"day_" + ids[0]: {"2026-06-02"}}, 303)
	if tr = a.trip("new-2"); tr.Photo(ids[0]).Day != "2026-06-02" || tr.Photo(ids[0]).MomentID != "" {
		t.Fatal("not moved")
	}
	for _, p := range gets("new-2") {
		a.get(p, 200)
	}

	empty := a.multipart("/trips/new", map[string]string{"name": "Empty"}, nil...)
	if empty.Code != 303 {
		t.Fatal(empty.Code)
	}
	for _, p := range append(gets("empty"), "/") {
		a.get(p, 200)
	}
	if w := a.multipart("/trips/new", map[string]string{"name": " "}); w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func TestMoments(t *testing.T) {
	a := newApp(t)
	form := url.Values{"title": {"Gelato <script>"}, "day": {"2026-05-16"}, "time": {"15:00"}, "category": {"Food"}, "verdict": {"skip"}, "place": {"Cais"}}
	a.post("/trips/portugal/moments", form, 303)
	tr := a.trip("portugal")
	if len(tr.Moments) != 10 {
		t.Fatal("not created")
	}
	id := tr.Moments[9].ID
	if body := a.get("/trips/portugal/show", 200); strings.Contains(body, "<script>\"") || strings.Contains(body, "Gelato <script>") {
		t.Fatal("unescaped")
	}
	for _, bad := range []url.Values{{"title": {""}}, {"day": {"x"}}, {"time": {"25:00"}}, {"verdict": {"meh"}}, {"lat": {"1"}}} {
		a.post("/trips/portugal/moments/"+id, bad, 400)
	}
	w := a.multipart("/trips/portugal/moments/pena-palace", map[string]string{"place": "Moorish Castle"}, png)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	tr = a.trip("portugal")
	m := tr.Moment("pena-palace")
	if m.Place.Name != "Moorish Castle" || m.Map != nil || m.PlaceFromPhoto || m.Title != "Pena Palace in the fog" || tr.MomentCount(*m) != 10 {
		t.Fatalf("saved %+v count %d", m, tr.MomentCount(*m))
	}
	added := tr.MomentPhotos(m.ID)[1]
	a.post("/trips/portugal/moments/pena-palace", url.Values{"cover": {added.ID}}, 303)
	tr = a.trip("portugal")
	if img, _ := tr.MomentCover(*tr.Moment("pena-palace")); img.URL != added.URL {
		t.Fatal("cover not changed", img)
	}
}

func TestRejects(t *testing.T) {
	a := newApp(t)
	for _, f := range [][]byte{[]byte("<html><script>alert(1)</script>"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), []byte("MZ")} {
		if w := a.multipart("/trips/new", map[string]string{"name": "Bad"}, png, f); w.Code != 400 {
			t.Fatal("non-image accepted", w.Code)
		}
		if w := a.multipart("/trips/portugal/moments/alfama", nil, f); w.Code != 400 {
			t.Fatal("non-image accepted", w.Code)
		}
	}
	if a.uploads() != 0 {
		t.Fatal("files left behind")
	}
	a.get("/trips/bad", 404)

	// Nothing but a generated name is looked up, even if such a key exists.
	for _, key := range []string{"album.json", "../secret.jpg", "secret.jpg"} {
		if err := a.blobs.Put(context.Background(), key, strings.NewReader("secret"), 6, "image/jpeg"); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/uploads/..%2falbum.json", "/uploads/..%2Fsecret.jpg", "/uploads/%2e%2e%2fsecret.jpg", "/uploads/../secret.jpg", "/uploads/..%5csecret.jpg", "/uploads/album.json", "/uploads/secret.jpg", "/uploads/"} {
		w := a.do(httptest.NewRequest("GET", p, nil))
		body, _ := io.ReadAll(w.Body)
		if w.Code == 200 || string(body) == "secret" {
			t.Fatal("traversal", p, w.Code)
		}
	}

	r := httptest.NewRequest("POST", "/trips/portugal/build", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if w := a.do(r); w.Code != 403 {
		t.Fatal("cross-origin allowed", w.Code)
	}
	r = httptest.NewRequest("POST", "/trips/portugal/build", nil)
	r.Header.Set("Origin", "https://evil.example")
	if w := a.do(r); w.Code != 403 {
		t.Fatal("cross-origin allowed", w.Code)
	}

	defer func(n int64) { maxRequest = n }(maxRequest)
	maxRequest = 1024
	if w := a.multipart("/trips/new", map[string]string{"name": "Big"}, append(png, make([]byte, 4096)...)); w.Code != 413 {
		t.Fatal("size cap", w.Code)
	}
}

func TestBadText(t *testing.T) {
	a := newApp(t)
	a.post("/trips/portugal/moments/alfama", url.Values{"title": {"a\x00b"}}, 400)
	a.post("/trips/portugal/moments/alfama", url.Values{"caption": {"\xff"}}, 400)
}

// Files written for a change the database rejects must not stay behind.
func TestFailedChangeRemovesFiles(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	c, err := pgx.Connect(ctx, a.url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	_, err = c.Exec(ctx, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'refused'; END $$;
		CREATE TRIGGER refuse BEFORE INSERT ON photos FOR EACH ROW EXECUTE FUNCTION refuse()`)
	if err != nil {
		t.Fatal(err)
	}
	if w := a.multipart("/trips/new", map[string]string{"name": "Doomed"}, png); w.Code != 500 {
		t.Fatal(w.Code)
	}
	if w := a.multipart("/trips/portugal/moments/alfama", map[string]string{"title": "x"}, png); w.Code != 500 {
		t.Fatal(w.Code)
	}
	if a.uploads() != 0 {
		t.Fatal("files left behind")
	}
	a.get("/trips/doomed", 404)
	if tr := a.trip("portugal"); tr.Moment("alfama").Title == "x" {
		t.Fatal("half a change was kept")
	}
}

func TestHealthWithoutDatabase(t *testing.T) {
	a := newApp(t)
	a.store.Close()
	a.get("/healthz", 503)
}
