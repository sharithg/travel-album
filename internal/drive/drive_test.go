package drive_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/album"
	"travel-album/internal/blob"
	"travel-album/internal/blob/blobtest"
	"travel-album/internal/drive"
	"travel-album/internal/drive/drivetest"
	"travel-album/internal/testdb"
)

var ctx = context.Background()

type env struct {
	t     *testing.T
	g     *drivetest.Google
	url   string
	store *album.Store
	blobs *blobtest.Memory
	s     *drive.Service
	trip  string
}

func config(g *drivetest.Google) drive.Config {
	redirect, _ := url.Parse("http://localhost:8080/api/v1/auth/google/callback")
	return drive.Config{
		ClientID: drivetest.ClientID, ClientSecret: drivetest.ClientSecret, RedirectURL: redirect,
		Key: bytes.Repeat([]byte{7}, 32), Endpoints: g.Endpoints(),
	}
}

func service(g *drivetest.Google, store *album.Store, blobs blob.Store) *drive.Service {
	s := drive.New(config(g), store, blobs)
	s.Backoff, s.Tick = time.Millisecond, 20*time.Millisecond
	return s
}

// setup returns an app with one empty trip and a folder "trip-folder".
func setup(t *testing.T) env {
	url := testdb.URL(t)
	store, err := album.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	trip, err := store.Create(ctx, album.Trip{Name: "Japan"})
	if err != nil {
		t.Fatal(err)
	}
	g := drivetest.New(t)
	g.MaxSide = 640 // still large enough to need a small copy
	g.Add(drivetest.File{ID: "trip-folder", Name: "Japan photos", Mime: drivetest.Folder})
	blobs := &blobtest.Memory{}
	return env{t: t, g: g, url: url, store: store, blobs: blobs, s: service(g, store, blobs), trip: trip.ID}
}

// ready is setup, signed in and linked.
func ready(t *testing.T) env {
	e := setup(t)
	e.connect()
	e.link("trip-folder")
	return e
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// consent visits the fake's consent screen and returns the callback's query.
func consent(t *testing.T, address string) url.Values {
	t.Helper()
	resp, err := noRedirect.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatal(resp.Status, err)
	}
	return u.Query()
}

func (e env) signIn() error {
	e.t.Helper()
	address, cookie, err := e.s.Begin("/drive")
	if err != nil {
		e.t.Fatal(err)
	}
	_, err = e.s.Finish(ctx, cookie, consent(e.t, address))
	return err
}

func (e env) connect() {
	e.t.Helper()
	if err := e.signIn(); err != nil {
		e.t.Fatal(err)
	}
}

func (e env) link(folder string) {
	e.t.Helper()
	if err := e.store.LinkDrive(ctx, e.trip, folder, "Japan photos", ""); err != nil {
		e.t.Fatal(err)
	}
}

func (e env) sync() {
	e.t.Helper()
	if err := e.s.SyncTrip(ctx, e.trip); err != nil {
		e.t.Fatal(err)
	}
}

func (e env) state() (album.DriveLink, album.Trip) {
	e.t.Helper()
	l, err := e.store.DriveLink(ctx, e.trip)
	if err != nil {
		e.t.Fatal(err)
	}
	return l, e.photos()
}

func (e env) photos() album.Trip {
	e.t.Helper()
	tr, err := e.store.Trip(ctx, e.trip)
	if err != nil {
		e.t.Fatal(err)
	}
	return tr
}

func (e env) exec(sql string) {
	e.t.Helper()
	c, err := pgx.Connect(ctx, e.url)
	if err != nil {
		e.t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, sql); err != nil {
		e.t.Fatal(err)
	}
}

func (e env) text(sql string, args ...any) (out string) {
	e.t.Helper()
	c, err := pgx.Connect(ctx, e.url)
	if err != nil {
		e.t.Fatal(err)
	}
	defer c.Close(ctx)
	if err := c.QueryRow(ctx, sql, args...).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func photo(id, at string) drivetest.File {
	return drivetest.File{ID: id, Name: id + ".jpg", Mime: "image/jpeg", Parent: "trip-folder", Time: at}
}

func (e env) addPhotos(n int) {
	for i := range n {
		e.g.Add(photo("p"+strconv.Itoa(i), time.Date(2026, 5, 12, 8, i, 0, 0, time.UTC).Format("2006:01:02 15:04:05")))
	}
}

// size reads a stored object's dimensions.
func (e env) size(u string) (int, int) {
	e.t.Helper()
	r, _, err := e.blobs.Get(ctx, strings.TrimPrefix(u, "/uploads/"))
	if err != nil {
		e.t.Fatal(u, err)
	}
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		e.t.Fatal(err)
	}
	return cfg.Width, cfg.Height
}

func TestSignIn(t *testing.T) {
	e := setup(t)
	address, cookie, err := e.s.Begin("/trips/japan/drive")
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.Parse(address)
	for k, want := range map[string]string{
		"scope": drive.Scope, "access_type": "offline", "code_challenge_method": "S256", "response_type": "code",
		"redirect_uri": "http://localhost:8080/api/v1/auth/google/callback",
	} {
		if got := q.Query().Get(k); got != want {
			t.Errorf("%s = %q", k, got)
		}
	}
	if q.Query().Get("state") == "" || q.Query().Get("code_challenge") == "" || strings.Contains(address, drivetest.ClientSecret) {
		t.Fatal("bad sign-in address")
	}
	callback := consent(t, address)
	_, other, _ := e.s.Begin("/drive")
	for name, try := range map[string]struct {
		cookie string
		q      url.Values
	}{
		"no cookie":              {"", callback},
		"another browser's":      {other, callback},
		"tampered":               {cookie[:len(cookie)-4] + "AAAA", callback},
		"wrong state":            {cookie, url.Values{"state": {"x"}, "code": callback["code"]}},
		"not base64, not sealed": {"%%%", callback},
	} {
		if back, err := e.s.Finish(ctx, try.cookie, try.q); !errors.Is(err, drive.ErrState) || back != "" {
			t.Errorf("%s: %q %v", name, back, err)
		}
	}
	if _, err := e.store.DriveAccount(ctx); !errors.Is(err, album.ErrNotFound) {
		t.Fatal("connected without a valid state")
	}
	// The fake checks the PKCE verifier against the challenge.
	back, err := e.s.Finish(ctx, cookie, callback)
	if err != nil || back != "/trips/japan/drive" {
		t.Fatal(back, err)
	}
	a, err := e.store.DriveAccount(ctx)
	if err != nil || a.Email != drivetest.Email || a.Problem != "" {
		t.Fatal(a.Email, a.Problem, err)
	}
	if bytes.Contains(a.Token, []byte("fake-refresh-token")) {
		t.Fatal("refresh token stored in the clear")
	}
	// A code works once.
	if _, err := e.s.Finish(ctx, cookie, callback); !errors.Is(err, drive.ErrExchange) {
		t.Fatal(err)
	}
}

func TestSignInRefused(t *testing.T) {
	for name, try := range map[string]struct {
		knob func(*drivetest.Google)
		want error
	}{
		"consent denied":   {func(g *drivetest.Google) { g.Deny = true }, drive.ErrDenied},
		"scope unticked":   {func(g *drivetest.Google) { g.Scope = "openid email" }, drive.ErrNoScope},
		"no refresh token": {func(g *drivetest.Google) { g.NoRefresh = true }, drive.ErrNoToken},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.g.Set(func() { try.knob(e.g) })
			if err := e.signIn(); !errors.Is(err, try.want) {
				t.Fatal(err)
			}
			if _, err := e.store.DriveAccount(ctx); !errors.Is(err, album.ErrNotFound) {
				t.Fatal("stored an unusable connection")
			}
		})
	}
}

func TestSync(t *testing.T) {
	e := setup(t)
	e.g.Set(func() { e.g.PageSize = 2 })
	e.connect()
	in := func(f drivetest.File, parent string) drivetest.File { f.Parent = parent; return f }
	heic := photo("heic", "2026:05:13 10:00:00")
	heic.Name, heic.Mime, heic.Lat, heic.Lng = "IMG_1.HEIC", "image/heic", 35.01, 135.76
	undated := photo("undated", "")
	nowhere := photo("nowhere", "2026:05:12 11:00:00")
	nowhere.Lat, nowhere.Lng = 200, 10
	trashed := photo("trashed", "2026:05:12 12:00:00")
	trashed.Trashed = true
	e.g.Add(
		photo("one", "2026:05:12 09:00:00"), heic, undated, nowhere, trashed,
		drivetest.File{ID: "sub", Name: "Day two", Mime: drivetest.Folder, Parent: "trip-folder"},
		drivetest.File{ID: "deeper", Name: "Deeper", Mime: drivetest.Folder, Parent: "sub"},
		in(photo("deep", "2026:05:14 23:50:00"), "deeper"),
		// Shortcuts: back up the tree, to a folder elsewhere and to a photo twice.
		drivetest.File{ID: "loop", Name: "Loop", Mime: drivetest.Shortcut, Target: "trip-folder", Parent: "deeper"},
		drivetest.File{ID: "other", Name: "Elsewhere", Mime: drivetest.Folder},
		in(photo("linked", "2026:05:14 08:00:00"), "other"),
		drivetest.File{ID: "to-other", Name: "Link", Mime: drivetest.Shortcut, Target: "other", Parent: "trip-folder"},
		drivetest.File{ID: "again", Name: "Again", Mime: drivetest.Shortcut, Target: "one", Parent: "sub"},
		drivetest.File{ID: "film", Name: "a.mov", Mime: "video/quicktime", Parent: "sub"},
		drivetest.File{ID: "notes", Name: "notes.txt", Mime: "text/plain", Parent: "trip-folder"},
		drivetest.File{ID: "doc", Name: "Plan", Mime: "application/vnd.google-apps.document", Parent: "trip-folder"},
	)
	e.link("trip-folder")
	e.g.Set(func() { e.g.MaxSide = 0 }) // the stored sizes are checked below
	e.sync()
	l, tr := e.state()
	if l.Status != "done" || l.Found != 6 || l.Added != 6 || l.Failed != 0 || l.Skips["video"] != 1 || l.Skips["not a photo"] != 2 || l.LastSuccess == nil {
		t.Fatalf("%+v", l)
	}
	if len(tr.Photos) != 6 || len(tr.Days) != 3 {
		t.Fatal(len(tr.Photos), tr.Days)
	}
	byID := map[string]album.Photo{}
	for _, p := range tr.Photos {
		byID[e.text(`SELECT drive_id FROM drive_files WHERE photo_id = $1`, p.ID)] = p
	}
	h := byID["heic"]
	if !strings.HasSuffix(h.URL, ".jpg") || h.Thumb == "" || h.Day != "2026-05-13" || h.Lat == nil || *h.Lat != 35.01 ||
		h.TakenAt.Format("15:04 MST") != "10:00 UTC" {
		t.Fatalf("HEIC: %+v", h)
	}
	if w, _ := e.size(h.URL); w != 2560 {
		t.Fatal("screen copy is", w)
	}
	if w, h := e.size(h.Thumb); w != 480 || h != 360 {
		t.Fatal("small copy is", w, h)
	}
	if u := byID["undated"]; u.Day != "" || u.TakenAt != nil {
		t.Fatal("undated photo was given a date", u.Day)
	}
	if byID["nowhere"].Lat != nil {
		t.Fatal("impossible position kept")
	}
	if e.blobs.Len() != 12 {
		t.Fatal("objects:", e.blobs.Len())
	}
	if got := e.text(`SELECT size || ' ' || width || 'x' || height || ' ' || md5 FROM drive_files WHERE drive_id = 'heic'`); got != "1000 4032x3024 md5-heic" {
		t.Fatal("original's details:", got)
	}

	// Again: nothing new, nothing fetched twice, and deletions in Drive are kept.
	thumbs := e.g.Count("/thumb/")
	e.g.Remove("one")
	e.sync()
	l, tr = e.state()
	if len(tr.Photos) != 6 || e.g.Count("/thumb/") != thumbs || l.Added != 0 || l.Found != 5 || l.Present != 5 {
		t.Fatalf("second run: %d photos, %+v", len(tr.Photos), l)
	}
}

func TestSkippedFilesStaySkipped(t *testing.T) {
	e := ready(t)
	e.addPhotos(2)
	e.exec(`INSERT INTO drive_files (trip_id, drive_id, state, skip_reason, object_base, thumb_base) VALUES ('japan', 'p0', 'skipped', 'duplicate', 'a', 'b')`)
	e.sync()
	l, tr := e.state()
	if len(tr.Photos) != 1 || l.Found != 2 || l.Added != 1 || l.Skips["duplicate"] != 1 || e.g.Count("/thumb/p0") != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestSyncBuildsTheTimeline(t *testing.T) {
	e := ready(t)
	e.addPhotos(3)
	e.g.Add(photo("undated", ""))
	e.sync()
	tr := e.photos()
	if len(tr.Moments) != 1 || len(tr.MomentPhotos(tr.Moments[0].ID)) != 3 {
		t.Fatalf("a first sync should build the timeline: %+v", tr.Moments)
	}
	for _, p := range tr.Photos {
		if (p.MomentID == "") != (p.TakenAt == nil) {
			t.Fatal("only undated photos wait", p.Day, p.MomentID)
		}
	}
}

func TestPhotosAlreadySortedStayPut(t *testing.T) {
	e := ready(t)
	e.addPhotos(3)
	e.sync()
	first := e.photos()
	err := e.store.Update(ctx, e.trip, func(tr *album.Trip) error {
		tr.MovePhoto(first.Photos[2].ID, "2026-05-20")
		tr.Build()
		tr.Moments[0].Title = "Morning walk"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	before := e.photos()
	e.g.Add(photo("late", "2026:05:12 08:30:00"), photo("evening", "2026:05:12 20:00:00"))
	e.sync()
	after := e.photos()
	for i, p := range before.Photos {
		q := after.Photos[i]
		if p.ID != q.ID || p.Day != q.Day || p.MomentID != q.MomentID {
			t.Fatal("a sorted photo moved", p, q)
		}
	}
	// "late" joins the morning; "evening" starts a moment, next to the one for
	// the photo moved to another day.
	if len(after.Moments) != 3 || len(after.MomentPhotos(before.Moments[0].ID)) != 3 {
		t.Fatalf("moments: %+v", after.Moments)
	}
	if m := after.Moment(before.Moments[0].ID); m.Title != "Morning walk" || m.CoverID != before.Moments[0].CoverID {
		t.Fatalf("the user's moment changed: %+v", m)
	}
}

// Photos left waiting by an earlier run are placed by the next one, even if it
// finds nothing new.
func TestWaitingPhotosArePickedUp(t *testing.T) {
	e := ready(t)
	e.addPhotos(3)
	e.sync()
	err := e.store.Update(ctx, e.trip, func(tr *album.Trip) error {
		for i := range tr.Photos {
			tr.Photos[i].MomentID = ""
		}
		tr.Moments = nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fetched := e.g.Count("/thumb/")
	e.sync()
	l, tr := e.state()
	if l.Added != 0 || e.g.Count("/thumb/") != fetched || len(tr.Moments) != 1 || len(tr.MomentPhotos(tr.Moments[0].ID)) != 3 {
		t.Fatalf("added %d, moments %+v", l.Added, tr.Moments)
	}
	e.sync()
	if again := e.photos(); len(again.Moments) != 1 || again.Moments[0].ID != tr.Moments[0].ID {
		t.Fatal("a moment was made twice")
	}
}

// A long run shows its photos as it goes.
func TestLongSyncBuildsAsItGoes(t *testing.T) {
	e := ready(t)
	e.s.BuildEvery, e.s.Workers = 0, 1
	e.addPhotos(8)
	var mu sync.Mutex
	var seen int
	e.g.Set(func() {
		e.g.Before = func(r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/thumb/p7") {
				return
			}
			tr, err := e.store.Trip(ctx, e.trip)
			if err != nil || len(tr.Moments) == 0 {
				return
			}
			mu.Lock()
			seen = max(seen, len(tr.MomentPhotos(tr.Moments[0].ID)))
			mu.Unlock()
		}
	})
	e.sync()
	mu.Lock()
	defer mu.Unlock()
	if seen < 5 {
		t.Fatal("photos on the timeline before the run ended:", seen)
	}
	if tr := e.photos(); len(tr.Moments) != 1 || len(tr.MomentPhotos(tr.Moments[0].ID)) != 8 {
		t.Fatalf("%+v", tr.Moments)
	}
}

func TestMissingThumbnail(t *testing.T) {
	e := ready(t)
	jpg := photo("jpg", "2026:05:12 09:00:00")
	jpg.NoThumb, jpg.Data = true, drivetest.JPEG(4000, 3000, 1)
	heic := photo("heic", "2026:05:12 09:05:00")
	heic.Mime, heic.NoThumb = "image/heic", true
	huge := photo("huge", "2026:05:12 09:10:00")
	huge.NoThumb, huge.Size = true, 26<<20
	e.g.Add(jpg, heic, huge)
	e.sync()
	l, tr := e.state()
	if len(tr.Photos) != 1 || l.Failed != 2 || l.Status != "done" {
		t.Fatalf("%+v", l)
	}
	if w, h := e.size(tr.Photos[0].URL); w != 2560 || h != 1920 {
		t.Fatal("original not reduced:", w, h)
	}
	failures, err := e.store.DriveFailures(ctx, e.trip, *l.RunStarted, 10)
	if err != nil || len(failures) != 2 || !strings.Contains(failures[0].Error, "no picture") || !strings.Contains(failures[1].Error, "25 MB") {
		t.Fatal(failures, err)
	}
	// Drive makes the preview later: the next run picks it up.
	heic.NoThumb = false
	e.g.Add(heic)
	e.sync()
	if l, tr := e.state(); len(tr.Photos) != 2 || l.Failed != 1 || l.Added != 1 {
		t.Fatalf("%+v", l)
	}
}

func TestRateLimitsAreRetried(t *testing.T) {
	e := ready(t)
	e.addPhotos(3)
	e.g.Set(func() { e.g.Limit = 4 })
	e.sync()
	if l, tr := e.state(); len(tr.Photos) != 3 || l.Failed != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestOneBadFileDoesNotStopTheRun(t *testing.T) {
	e := ready(t)
	e.addPhotos(5)
	e.g.Set(func() {
		e.g.Fail = func(path string) int {
			if path == "/drive/v3/files/p2" {
				return 500
			}
			return 0
		}
	})
	e.sync()
	l, tr := e.state()
	if len(tr.Photos) != 4 || l.Failed != 1 || l.Added != 4 || l.Status != "done" || e.g.Count("/drive/v3/files/p2") != 5 {
		t.Fatalf("%+v after %d tries", l, e.g.Count("/drive/v3/files/p2"))
	}
	e.g.Set(func() { e.g.Fail = nil })
	e.sync()
	if l, tr := e.state(); len(tr.Photos) != 5 || l.Failed != 0 {
		t.Fatalf("%+v", l)
	}
}

func TestRevokedAccess(t *testing.T) {
	e := ready(t)
	e.addPhotos(2)
	e.g.Set(func() { e.g.Revoked = true })
	if err := e.s.SyncTrip(ctx, e.trip); !errors.Is(err, drive.ErrReconnect) {
		t.Fatal(err)
	}
	a, _ := e.store.DriveAccount(ctx)
	l, _ := e.state()
	if a.Problem != album.ProblemReconnect || l.Status != "error" || !strings.Contains(l.Error, "Connect it again") {
		t.Fatal(a.Problem, l.Status, l.Error)
	}
	// Nothing more is asked of Google until the user reconnects.
	requests := e.g.Count("/")
	run, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	e.s.Every = time.Millisecond
	e.s.Run(run)
	if e.g.Count("/") != requests {
		t.Fatal("kept calling with a dead grant")
	}
	e.connect()
	e.sync()
	if _, tr := e.state(); len(tr.Photos) != 2 {
		t.Fatal(len(tr.Photos))
	}
}

func TestAPINotEnabled(t *testing.T) {
	e := setup(t)
	e.g.Set(func() { e.g.APIDisabled = true })
	e.connect() // the token is good; only the API is off
	a, _ := e.store.DriveAccount(ctx)
	if a.Problem != album.ProblemAPIDisabled || !strings.HasPrefix(a.ProblemURL, "https://console.developers.google.com/") {
		t.Fatal(a.Problem, a.ProblemURL)
	}
	e.link("trip-folder")
	var off *drive.APIDisabledError
	if err := e.s.SyncTrip(ctx, e.trip); !errors.As(err, &off) {
		t.Fatal(err)
	}
	if l, _ := e.state(); !strings.Contains(l.Error, "Drive API is not enabled") || !strings.Contains(l.Error, off.URL) {
		t.Fatal(l.Error)
	}
	e.g.Set(func() { e.g.APIDisabled = false })
	e.sync()
	a, _ = e.store.DriveAccount(ctx)
	if a.Problem != "" || a.Email != drivetest.Email {
		t.Fatal("not recovered:", a.Problem, a.Email)
	}
}

// A run cut off part way resumes, without losing or repeating photos.
func TestResumeAfterStop(t *testing.T) {
	e := ready(t)
	e.addPhotos(20)
	run, stop := context.WithCancel(ctx)
	var thumbs atomic.Int32
	e.g.Set(func() {
		e.g.Before = func(r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/thumb/") && thumbs.Add(1) == 8 {
				stop()
			}
		}
	})
	if err := e.s.SyncTrip(run, e.trip); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	l, tr := e.state()
	if l.Status != "queued" || len(tr.Photos) == 0 || len(tr.Photos) == 20 {
		t.Fatal(l.Status, len(tr.Photos))
	}
	e.g.Set(func() { e.g.Before = nil })
	// A new process, finding the queued trip by itself.
	next := service(e.g, e.store, e.blobs)
	run, stop = context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); next.Run(run) }()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if l, _ := e.state(); l.Status == "done" {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("not resumed: %+v", l)
		}
	}
	stop()
	<-done
	if tr := e.photos(); len(tr.Photos) != 20 || e.blobs.Len() != 40 {
		t.Fatal(len(tr.Photos), "photos,", e.blobs.Len(), "objects")
	}
}

// A crash leaves a lease behind; it is taken over once it expires.
func TestDeadLeaseExpires(t *testing.T) {
	e := ready(t)
	e.addPhotos(1)
	if _, err := e.store.ClaimDrive(ctx, e.trip, "dead-process", 300*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := e.s.SyncTrip(ctx, e.trip); !errors.Is(err, album.ErrLeaseLost) {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	e.sync()
	if _, tr := e.state(); len(tr.Photos) != 1 {
		t.Fatal(len(tr.Photos))
	}
}

// Stored objects whose row was never written are used again, not copied.
func TestCrashBetweenObjectAndRow(t *testing.T) {
	e := ready(t)
	e.addPhotos(3)
	e.exec(`CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'refused'; END $$;
		CREATE TRIGGER refuse BEFORE INSERT ON photos FOR EACH ROW EXECUTE FUNCTION refuse()`)
	e.sync()
	if l, tr := e.state(); len(tr.Photos) != 0 || l.Failed != 3 || e.blobs.Len() != 6 {
		t.Fatalf("%+v, %d objects", l, e.blobs.Len())
	}
	e.exec(`DROP TRIGGER refuse ON photos`)
	e.sync()
	if _, tr := e.state(); len(tr.Photos) != 3 || e.blobs.Len() != 6 {
		t.Fatal(len(tr.Photos), "photos,", e.blobs.Len(), "objects")
	}
}

func TestOneRunPerTripAcrossInstances(t *testing.T) {
	e := ready(t)
	e.addPhotos(12)
	second := service(e.g, e.store, e.blobs)
	var wg sync.WaitGroup
	var lost atomic.Int32
	for _, s := range []*drive.Service{e.s, second} {
		wg.Go(func() {
			switch err := s.SyncTrip(ctx, e.trip); {
			case errors.Is(err, album.ErrLeaseLost):
				lost.Add(1)
			case err != nil:
				t.Error(err)
			}
		})
	}
	wg.Wait()
	// Either one was turned away, or they ran one after the other.
	if tr := e.photos(); len(tr.Photos) != 12 || e.blobs.Len() != 24 {
		t.Fatal(len(tr.Photos), e.blobs.Len(), lost.Load())
	}
	// While one holds the trip, the other cannot start.
	block, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	e.g.Set(func() {
		e.g.Before = func(r *http.Request) {
			if r.URL.Path == "/drive/v3/files" {
				once.Do(func() { close(block); <-release })
			}
		}
	})
	done := make(chan error)
	go func() { done <- e.s.SyncTrip(ctx, e.trip) }()
	<-block
	if err := second.SyncTrip(ctx, e.trip); !errors.Is(err, album.ErrLeaseLost) {
		t.Error("two runs at once:", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestUnlink(t *testing.T) {
	e := ready(t)
	e.addPhotos(10)
	var thumbs atomic.Int32
	e.g.Set(func() {
		e.g.Before = func(r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/thumb/") && thumbs.Add(1) == 4 {
				e.store.UnlinkDrive(ctx, e.trip)
			}
		}
	})
	if err := e.s.SyncTrip(ctx, e.trip); !errors.Is(err, album.ErrLeaseLost) {
		t.Fatal(err)
	}
	kept := len(e.photos().Photos)
	if kept == 10 {
		t.Fatal("ran on after unlinking")
	}
	if _, err := e.store.DriveLink(ctx, e.trip); !errors.Is(err, album.ErrNotFound) {
		t.Fatal(err)
	}
	// Linking again does not repeat what is there.
	e.g.Set(func() { e.g.Before = nil })
	e.link("trip-folder")
	e.sync()
	if l, tr := e.state(); len(tr.Photos) != 10 || l.Present != kept {
		t.Fatal(len(tr.Photos), l.Present, kept)
	}
}

func TestDisconnect(t *testing.T) {
	e := ready(t)
	e.addPhotos(2)
	e.sync()
	revoked, err := e.s.Disconnect(ctx)
	if err != nil || !revoked {
		t.Fatal(revoked, err)
	}
	if _, err := e.store.DriveAccount(ctx); !errors.Is(err, album.ErrNotFound) {
		t.Fatal("token kept")
	}
	if len(e.g.Revocation) != 1 || e.g.Revocation[0] != "fake-refresh-token" {
		t.Fatal("not revoked")
	}
	if l, tr := e.state(); len(tr.Photos) != 2 || l.FolderID != "trip-folder" {
		t.Fatal("photos or link lost")
	}
	if err := e.s.SyncTrip(ctx, e.trip); !errors.Is(err, drive.ErrNotConnected) {
		t.Fatal(err)
	}
}

// The access token goes to Google only, whatever Drive says.
func TestTokenStaysWithGoogle(t *testing.T) {
	var leaked atomic.Int32
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Add(1)
		io.WriteString(w, "x")
	}))
	defer outside.Close()
	e := ready(t)
	away := photo("away", "2026:05:12 09:00:00")
	away.ThumbLink, away.Mime = outside.URL+"/thumb=s220", "image/heic"
	bounce := photo("bounce", "2026:05:12 09:05:00")
	bounce.Mime = "image/heic"
	redirector := http.NewServeMux()
	redirector.Handle("/", http.RedirectHandler(outside.URL+"/stolen", http.StatusFound))
	hop := httptest.NewServer(redirector)
	defer hop.Close()
	e.g.Add(away, bounce)
	// A trusted address that redirects elsewhere.
	cfg := config(e.g)
	trusted := cfg.Endpoints.Trusted
	cfg.Endpoints.Trusted = func(u *url.URL) bool { return trusted(u) || "http://"+u.Host == hop.URL }
	bounce.ThumbLink = hop.URL + "/t=s220"
	e.g.Add(bounce)
	s := drive.New(cfg, e.store, e.blobs)
	s.Backoff = time.Millisecond
	if err := s.SyncTrip(ctx, e.trip); err != nil {
		t.Fatal(err)
	}
	if l, _ := e.state(); leaked.Load() != 0 || l.Failed != 2 {
		t.Fatal("requests elsewhere:", leaked.Load(), "failed:", l.Failed)
	}
}

func TestBrowse(t *testing.T) {
	e := setup(t)
	e.g.Set(func() { e.g.Drives["shared1"] = "Family drive" })
	e.g.Add(
		drivetest.File{ID: "inner", Name: `Bob's \ trip`, Mime: drivetest.Folder, Parent: "trip-folder"},
		drivetest.File{ID: "given", Name: "From Ana", Mime: drivetest.Folder, Shared: true},
		drivetest.File{ID: "short", Name: "To Ana", Mime: drivetest.Shortcut, Target: "given"},
		drivetest.File{ID: "shared1", Name: "Drive", Mime: drivetest.Folder, DriveID: "shared1"},
		drivetest.File{ID: "root", Name: "My Drive", Mime: drivetest.Folder},
	)
	e.connect()
	browse := func(q drive.Query) drive.Listing {
		l, err := e.s.Browse(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	names := func(l drive.Listing) (s string) {
		for _, f := range l.Folders {
			s += f.ID + ","
		}
		return s
	}
	if got := names(browse(drive.Query{})); got != "trip-folder,given," {
		t.Error("my drive:", got)
	}
	if got := names(browse(drive.Query{Source: drive.SourceShared})); got != "given," {
		t.Error("shared:", got)
	}
	if got := browse(drive.Query{Source: drive.SourceDrives}); len(got.Folders) != 1 || got.Folders[0].Name != "Family drive" {
		t.Error("drives:", got)
	}
	in := browse(drive.Query{Folder: "inner"})
	if in.Source != drive.SourceMine || in.Current == nil || len(in.Crumbs) != 1 || in.Crumbs[0].ID != "trip-folder" {
		t.Errorf("crumbs: %+v", in)
	}
	if got := browse(drive.Query{Folder: "shared1"}); got.Current.Name != "Family drive" || got.Source != drive.SourceDrives {
		t.Errorf("shared drive: %+v", got)
	}
	found := browse(drive.Query{Search: `Bob's \`})
	if names(found) != "inner," {
		t.Error("search:", names(found))
	}
	last := e.g.Queries[len(e.g.Queries)-1]
	if !strings.HasPrefix(last, `name contains 'Bob\'s \\' and `) {
		t.Error("not escaped:", last)
	}
	for _, id := range []string{"nope", "x' or '1", "../about"} {
		if _, err := e.s.Browse(ctx, drive.Query{Folder: id}); err == nil {
			t.Error("browsed", id)
		}
	}
}

func TestParseFolder(t *testing.T) {
	const id = "1AbC_def-GHIjklMNOpqr"
	for in, want := range map[string][2]string{
		id: {id, ""},
		"https://drive.google.com/drive/folders/" + id:                                 {id, ""},
		"https://drive.google.com/drive/u/1/folders/" + id + "?usp=sharing":            {id, ""},
		" https://drive.google.com/drive/folders/" + id + "?resourcekey=0-abc ":        {id, "0-abc"},
		"https://drive.google.com/open?id=" + id:                                       {id, ""},
		"https://evil.example/drive/folders/" + id:                                     {},
		"https://drive.google.com/file/d/" + id + "/view":                              {},
		"https://drive.google.com/drive/folders/a%20b":                                 {},
		"https://drive.google.com/drive/folders/" + id + "?resourcekey=x%2Fy,other%2F": {},
		"holiday": {},
		"":        {},
	} {
		got, key, ok := drive.ParseFolder(in)
		if got != want[0] || key != want[1] || ok != (want[0] != "") {
			t.Errorf("%q: %q %q %v", in, got, key, ok)
		}
	}
}

func TestConfig(t *testing.T) {
	env := map[string]string{
		"GOOGLE_CLIENT_ID": "id", "GOOGLE_CLIENT_SECRET": "very-secret",
		"GOOGLE_REDIRECT_URL": "http://localhost:8080/api/v1/auth/google/callback",
		"TOKEN_KEY":           base64.StdEncoding.EncodeToString(make([]byte, 32)),
		// Nothing here can point the app away from Google.
		"GOOGLE_API_BASE": "http://evil.example", "GOOGLE_TOKEN_URL": "http://evil.example",
	}
	load := func() drive.Config { return drive.FromEnv(func(k string) string { return env[k] }) }
	c := load()
	if c.Unavailable != "" || c.Endpoints.API != "https://www.googleapis.com/drive/v3" || c.Endpoints.Token != "https://oauth2.googleapis.com/token" {
		t.Fatalf("%q %+v", c.Unavailable, c.Endpoints.API)
	}
	for address, ok := range map[string]bool{
		"https://lh3.googleusercontent.com/x=s220":   true,
		"https://www.googleapis.com/drive/v3/files":  true,
		"https://drive.google.com/thumbnail?id=1":    true,
		"http://lh3.googleusercontent.com/x":         false,
		"https://googleusercontent.com.evil.example": false,
		"https://evilgoogle.com/x":                   false,
		"https://lh3.googleusercontent.com:8443/x":   false,
		"https://a@lh3.googleusercontent.com/x":      false,
	} {
		u, _ := url.Parse(address)
		if c.Endpoints.Trusted(u) != ok {
			t.Error(address, !ok)
		}
	}
	for name, value := range map[string]string{
		"GOOGLE_CLIENT_ID": "", "GOOGLE_CLIENT_SECRET": "", "GOOGLE_REDIRECT_URL": "", "TOKEN_KEY": "",
	} {
		old := env[name]
		env[name] = value
		if msg := load().Unavailable; !strings.Contains(msg, name) || strings.Contains(msg, "very-secret") {
			t.Error(name, msg)
		}
		env[name] = old
	}
	for _, bad := range []string{"localhost:8080/cb", "http://localhost:8080", "http://localhost:8080/trips/x", "http://localhost:8080/drive/connect", "http://localhost:8080/a/{b}", "http://localhost:8080/cb?x=1"} {
		env["GOOGLE_REDIRECT_URL"] = bad
		if load().Unavailable == "" {
			t.Error("accepted", bad)
		}
	}
}
