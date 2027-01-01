package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob/blobtest"
	"travel-album/internal/drive"
	"travel-album/internal/drive/drivetest"
	"travel-album/internal/testdb"
)

const callback = "/api/v1/auth/google/callback"

func newDriveApp(t *testing.T) (app, *drivetest.Google, *drive.Service) {
	dbURL := testdb.URL(t)
	store, err := album.Open(context.Background(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	g := drivetest.New(t)
	blobs := &blobtest.Memory{}
	redirect, _ := url.Parse("http://localhost:8080" + callback)
	s := drive.New(drive.Config{
		ClientID: drivetest.ClientID, ClientSecret: drivetest.ClientSecret, RedirectURL: redirect,
		Key: bytes.Repeat([]byte{3}, 32), Endpoints: g.Endpoints(),
	}, store, blobs)
	s.Backoff = time.Millisecond
	h, err := New(store, blobs, s)
	if err != nil {
		t.Fatal(err)
	}
	return app{t: t, url: dbURL, store: store, h: h, blobs: blobs}, g, s
}

// signIn walks the whole redirect dance as a browser would.
func signIn(a app, back string) *httptest.ResponseRecorder {
	t := a.t
	t.Helper()
	request := func(u string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", u, nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return a.do(r)
	}
	// Opened at 127.0.0.1, the browser is moved to the redirect address's host
	// before any cookie is set.
	w := request("http://127.0.0.1:8080/drive/connect?return=" + url.QueryEscape(back))
	to := w.Header().Get("Location")
	if w.Code != 303 || !strings.HasPrefix(to, "http://localhost:8080/drive/connect?") || len(w.Result().Cookies()) != 0 {
		t.Fatal(w.Code, to)
	}
	w = request(to)
	cookies := w.Result().Cookies()
	if w.Code != 303 || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != callback {
		t.Fatal(w.Code, cookies)
	}
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Get(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return request(resp.Header.Get("Location"), cookies[0])
}

func TestDriveFlow(t *testing.T) {
	a, g, s := newDriveApp(t)
	g.Add(
		drivetest.File{ID: "folder-japan-1", Name: "Japan <photos>", Mime: drivetest.Folder},
		drivetest.File{ID: "a1", Name: "a.jpg", Mime: "image/jpeg", Parent: "folder-japan-1", Time: "2026:05:12 09:00:00"},
		drivetest.File{ID: "a2", Name: "b.heic", Mime: "image/heic", Parent: "folder-japan-1"},
	)
	if body := a.get("/trips/new", 200); !strings.Contains(body, `value="drive"`) {
		t.Fatal("no Drive choice on the new trip screen")
	}
	w := a.multipart("/trips/new", map[string]string{"name": "Japan", "next": "drive"})
	if w.Code != 303 || w.Header().Get("Location") != "/drive/folders?trip=japan" {
		t.Fatal(w.Code, w.Header())
	}
	if body := a.get("/drive/folders?trip=japan", 200); !strings.Contains(body, "Connect Google Drive") {
		t.Fatal("no way to connect")
	}
	w = signIn(a, "/drive/folders?trip=japan")
	if w.Code != 303 || w.Header().Get("Location") != "/drive/folders?msg=connected&trip=japan" {
		t.Fatal(w.Code, w.Header().Get("Location"), w.Body)
	}
	body := a.get(w.Header().Get("Location"), 200)
	for _, want := range []string{drivetest.Email, "Japan &lt;photos&gt;", "Google Drive is connected."} {
		if !strings.Contains(body, want) {
			t.Error("folder page lacks", want)
		}
	}
	if loc := a.post("/trips/japan/drive/link", url.Values{"link": {"https://drive.google.com/drive/folders/folder-japan-1"}}, 303); loc != "/trips/japan/drive?msg=linked" {
		t.Fatal(loc)
	}
	if loc := a.post("/trips/japan/drive/link", url.Values{"link": {"https://example.com/x"}}, 303); !strings.Contains(loc, "msg=badlink") {
		t.Fatal(loc)
	}
	if loc := a.post("/trips/japan/drive/link", url.Values{"folder": {"gone-folder-1"}}, 303); !strings.Contains(loc, "msg=notfolder") {
		t.Fatal(loc)
	}
	a.post("/trips/japan/drive/link", url.Values{"folder": {"a' or '1"}}, 400)
	status := func() (v SyncStatus) {
		if err := json.Unmarshal([]byte(a.get("/trips/japan/drive/status", 200)), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := status(); !v.Running || v.Label != "Waiting to start" {
		t.Fatalf("%+v", v)
	}
	if err := s.SyncTrip(context.Background(), "japan"); err != nil {
		t.Fatal(err)
	}
	if v := status(); v.Running || v.Added != 2 || v.Found != 2 || v.Done != 2 || v.Last != "just now" {
		t.Fatalf("%+v", v)
	}
	body = a.get("/trips/japan/drive", 200)
	for _, want := range []string{"Up to date", "Sync now", "Unlink folder", "Check sorted photos"} {
		if !strings.Contains(body, want) {
			t.Error("sync page lacks", want)
		}
	}
	if body := a.get("/trips/japan", 200); !strings.Contains(body, "1 photo not on the timeline yet") || !strings.Contains(body, "Tuesday morning") {
		t.Error("the dated photo is not on the timeline, or the other not waiting")
	}
	if body := a.get("/trips/japan/import", 200); !strings.Contains(body, "1 photo sorted into one day") || !strings.Contains(body, "1 photo has no date") {
		t.Error("import screen")
	}
	if loc := a.post("/trips/japan/drive/sync", nil, 303); loc != "/trips/japan/drive?msg=queued" {
		t.Fatal(loc)
	}
	// Other sites cannot act.
	for _, path := range []string{"/trips/japan/drive/sync", "/trips/japan/drive/unlink", "/drive/disconnect", "/trips/japan/drive/link"} {
		r := httptest.NewRequest("POST", path, nil)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		if w := a.do(r); w.Code != 403 {
			t.Error(path, w.Code)
		}
	}
	if body := a.get("/drive", 200); !strings.Contains(body, drivetest.Email) || !strings.Contains(body, "Linked trips") {
		t.Error("account page")
	}
	g.Set(func() { g.Revoked = true })
	s.SyncTrip(context.Background(), "japan")
	if body := a.get("/trips/japan/drive", 200); !strings.Contains(body, "Reconnect Google Drive") {
		t.Error("no reconnect offer")
	}
	g.Set(func() { g.Revoked = false })
	a.post("/drive/disconnect", nil, 303)
	if body := a.get("/trips/japan/drive", 200); !strings.Contains(body, "Connect first") || !strings.Contains(body, "Unlink folder") {
		t.Error("after disconnecting")
	}
	a.post("/trips/japan/drive/unlink", nil, 303)
	if tr := a.trip("japan"); len(tr.Photos) != 2 {
		t.Fatal("photos lost")
	}
	a.get("/trips/japan/drive/status", 404)
}

func TestCallbackRefusals(t *testing.T) {
	a, g, _ := newDriveApp(t)
	// No cookie: nothing happens, and no open redirect.
	w := a.do(httptest.NewRequest("GET", "http://localhost:8080"+callback+"?code=x&state=y", nil))
	if w.Header().Get("Location") != "/drive?msg=state" {
		t.Fatal(w.Code, w.Header())
	}
	if w := signIn(a, "https://evil.example/trips/x"); w.Header().Get("Location") != "/drive?msg=connected" {
		t.Fatal("return address", w.Header().Get("Location"))
	}
	g.Set(func() { g.Deny = true })
	if w := signIn(a, "/drive"); w.Header().Get("Location") != "/drive?msg=denied" {
		t.Fatal(w.Header().Get("Location"))
	}
	for _, bad := range []string{"//evil.example", `/\evil.example`, "/trips/../../x", "http://evil"} {
		if got := localReturn(bad); strings.Contains(got, "evil") && !strings.HasPrefix(got, "/trips/") {
			t.Error(bad, got)
		}
	}
}

func TestDriveNotConfigured(t *testing.T) {
	a := newApp(t)
	for _, path := range []string{"/drive", "/trips/portugal/drive", "/drive/folders?trip=portugal"} {
		if body := a.get(path, 200); !strings.Contains(body, "GOOGLE_CLIENT_ID") {
			t.Error(path, "does not say what is missing")
		}
	}
	a.get(callback, 404)
	w := a.do(httptest.NewRequest("GET", "/drive/connect", nil))
	if w.Code != 303 || w.Header().Get("Location") != "/drive" {
		t.Fatal(w.Code)
	}
	a.post("/trips/portugal/drive/link", url.Values{"folder": {"abcdefghijkl"}}, 400)
}

// Pages stay small however many photos a trip holds.
func TestLargeTripPages(t *testing.T) {
	a := newApp(t)
	tr, err := a.store.Create(context.Background(), album.Trip{Name: "Big"})
	if err != nil {
		t.Fatal(err)
	}
	err = a.store.Update(context.Background(), tr.ID, func(tr *album.Trip) error {
		for i := range 3000 {
			p := album.Photo{ID: fmt.Sprintf("p%04d", i), URL: fmt.Sprintf("/uploads/full%d", i), Thumb: fmt.Sprintf("/uploads/small%d", i)}
			if i < 2000 {
				at := time.Date(2026, 5, 10+i/500, 8, i%500, 0, 0, time.UTC)
				p.TakenAt = &at
			}
			tr.AddPhoto(p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	images := func(body string) int { return strings.Count(body, "<img ") }
	check := func(path string, most int) string {
		t.Helper()
		start := time.Now()
		body := a.get(path, 200)
		t.Logf("%s: %d ms, %d KB, %d images", path, time.Since(start).Milliseconds(), len(body)/1024, images(body))
		if images(body) > most || strings.Contains(body, `src="/uploads/full`) && path != "/trips/big/show" {
			t.Errorf("%s: %d images", path, images(body))
		}
		return body
	}
	body := check("/trips/big/import", 30)
	if !strings.Contains(body, "/trips/big/import/photos?day=2026-05-10&amp;page=1") || !strings.Contains(body, "/trips/big/import/photos?day=none&amp;page=1") || strings.Count(body, "<select") != 0 {
		t.Error("no links to the pages")
	}
	body = check("/trips/big/import/photos?day=2026-05-10&page=2", pageSize)
	if !strings.Contains(body, "Photos 49 to 96 of 500") {
		t.Error("paging")
	}
	check("/trips/big/import/photos?day=none&page=99", pageSize)
	a.get("/trips/big/import/photos?day=1999-01-01", 404)
	back := "/trips/big/import/photos?day=2026-05-10&page=2"
	if loc := a.post("/trips/big/import/assign", url.Values{"photo": {"p0050"}, "newday": {"2026-05-11"}, "back": {back}}, 303); loc != back {
		t.Error(loc)
	}
	if loc := a.post("/trips/big/import/assign", url.Values{"back": {"https://evil.example"}}, 303); loc != "/trips/big/import" {
		t.Error(loc)
	}
	start := time.Now()
	a.post("/trips/big/build", nil, 303)
	t.Logf("build: %d ms, %d moments", time.Since(start).Milliseconds(), len(a.trip("big").Moments))
	check("/trips/big", 60)
	check("/", 10)
	check("/trips/big/show", stripPage+24)
	built := a.trip("big")
	largest := built.Moments[0]
	for _, m := range built.Moments {
		if built.MomentCount(m) > built.MomentCount(largest) {
			largest = m
		}
	}
	edit := "/trips/big/moments/" + largest.ID + "/edit"
	body = check(edit, momentPhotos)
	if !strings.Contains(body, "?photos=2") || !strings.Contains(body, " checked") {
		t.Error("moment paging")
	}
	check(edit+"?photos=2", momentPhotos)
}
