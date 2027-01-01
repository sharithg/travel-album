package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/blob/blobtest"
)

// uploadOne creates a trip with one photo and returns its URL.
func uploadOne(a app, data []byte) string {
	a.t.Helper()
	w := a.multipart("/trips/new", map[string]string{"name": "Up"}, data)
	if w.Code != 303 {
		a.t.Fatal(w.Code, w.Body)
	}
	return a.trip("up").Photos[0].URL
}

// checkServing covers a stored image: whole, HEAD, ranges and revalidation.
func checkServing(a app, u string, data []byte) {
	t := a.t
	t.Helper()
	get := func(method string, headers ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, u, nil)
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		return a.do(r)
	}
	w := get("GET")
	h := w.Header()
	etag := h.Get("ETag")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) || h.Get("Content-Type") != "image/png" ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") == "" || etag == "" || h.Get("Last-Modified") == "" {
		t.Fatal(w.Code, h, w.Body.Len())
	}
	if w := get("HEAD"); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatal("HEAD", w.Code, w.Body.Len())
	}
	if w := get("GET", "Range", "bytes=1-3"); w.Code != 206 || w.Body.String() != "PNG" {
		t.Fatal("range", w.Code, w.Body)
	}
	if w := get("GET", "Range", "bytes=-4"); w.Code != 206 || !bytes.Equal(w.Body.Bytes(), data[len(data)-4:]) {
		t.Fatal("suffix range", w.Code, w.Body)
	}
	if w := get("GET", "Range", "bytes=100000-"); w.Code != 416 {
		t.Fatal("bad range", w.Code)
	}
	if w := get("GET", "If-None-Match", etag); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("etag", w.Code)
	}
	if w := get("GET", "If-Modified-Since", h.Get("Last-Modified")); w.Code != 304 {
		t.Fatal("modified since", w.Code)
	}
	a.get("/uploads/00000000000000000000000000000000.png", 404)
}

var sample = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("abcdefgh"), 512)...)

func TestServeUpload(t *testing.T) {
	a := newApp(t)
	u := uploadOne(a, sample)
	checkServing(a, u, sample)
	a.blobs.Fail(errors.New("secret detail"))
	if body := a.get(u, 503); bytes.Contains([]byte(body), []byte("secret detail")) {
		t.Fatal("error leaked")
	}
	a.get("/healthz", 503)
	if w := a.multipart("/trips/new", map[string]string{"name": "Down"}, png); w.Code != 500 {
		t.Fatal("upload with storage down", w.Code)
	}
	a.blobs.Fail(nil)
	a.get("/healthz", 200)
	a.get("/trips/down", 404)
}

// A request cancelled while the database change fails still removes its objects.
func TestCleanupAfterCancel(t *testing.T) {
	a := newApp(t)
	s := &server{blobs: a.blobs}
	if err := a.blobs.Put(context.Background(), "0123456789abcdef0123456789abcdef.png", bytes.NewReader(png), int64(len(png)), "image/png"); err != nil {
		t.Fatal(err)
	}
	photos := []album.Photo{{URL: "/uploads/0123456789abcdef0123456789abcdef.png"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.discardPhotos(ctx, photos, album.ErrCommitUnknown)
	if a.uploads() != 1 {
		t.Fatal("deleted though the rows may exist")
	}
	s.discardPhotos(ctx, photos, context.Canceled)
	if a.uploads() != 0 {
		t.Fatal("not deleted")
	}
}

// The routes against a real S3 server.
func TestRoutesWithS3(t *testing.T) {
	cfg := blobtest.S3Config(t)
	ctx := context.Background()
	blobs, err := blob.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	a := newAppWith(t, blobs)
	a.get("/healthz", 200)
	checkServing(a, uploadOne(a, sample), sample)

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
	for _, path := range []string{"/trips/new", "/trips/portugal/moments/alfama"} {
		if w := a.multipart(path, map[string]string{"name": "Doomed"}, png); w.Code != http.StatusInternalServerError {
			t.Fatal(w.Code)
		}
	}
	if keys := blobtest.Keys(t, cfg); len(keys) != 1 {
		t.Fatal("objects left after a failed change:", keys)
	}
}
