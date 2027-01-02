package album_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/album"
	"travel-album/internal/testdb"
)

var ctx = context.Background()

func open(t *testing.T, url string) *album.Store {
	t.Helper()
	s, err := album.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func get(t *testing.T, s *album.Store, id string) album.Trip {
	t.Helper()
	tr, err := s.Trip(ctx, id)
	if err != nil {
		t.Fatal(id, err)
	}
	return tr
}

func count(t *testing.T, url, table string) (n int) {
	t.Helper()
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if err := c.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{table}.Sanitize()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSeedRoundTrip(t *testing.T) {
	s := open(t, testdb.URL(t))
	trips, err := s.Trips(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := album.Seed()
	if len(trips) != len(want) {
		t.Fatalf("%d trips", len(trips))
	}
	for i := range want {
		if !reflect.DeepEqual(trips[i], want[i]) {
			t.Errorf("%s changed in the database:\n got %+v\nwant %+v", want[i].ID, trips[i], want[i])
		}
	}
}

// Concurrent and repeated starts must migrate and seed exactly once.
func TestMigrateAndSeedTwice(t *testing.T) {
	url := testdb.URL(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			s, err := album.Open(ctx, url)
			if err != nil {
				t.Error(err)
				return
			}
			s.Close()
		})
	}
	wg.Wait()
	before := count(t, url, "photos")
	open(t, url)
	for table, want := range map[string]int{"schema_migrations": 8, "seeds": 1, "trips": 3, "moments": 9, "photos": before} {
		if got := count(t, url, table); got != want {
			t.Errorf("%s: %d rows, want %d", table, got, want)
		}
	}
}

func TestEditsSurviveRestart(t *testing.T) {
	url := testdb.URL(t)
	s := open(t, url)
	taken := time.Date(2026, 7, 1, 23, 30, 0, 0, time.UTC)
	lat, lng := 38.5, -9.25
	made, err := s.Create(ctx, album.Trip{Name: "New"})
	if err != nil || made.ID != "new-2" {
		t.Fatal(made.ID, err)
	}
	err = s.Update(ctx, made.ID, func(tr *album.Trip) error {
		tr.AddPhoto(album.Photo{ID: "a", URL: "/uploads/a", TakenAt: &taken, Lat: &lat, Lng: &lng})
		tr.Build()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, "portugal", func(tr *album.Trip) error { tr.Moment("alfama").Title = "Edited"; return nil }); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s = open(t, url)
	edited := get(t, s, "portugal")
	if got := edited.Moment("alfama").Title; got != "Edited" {
		t.Fatal("seed overwrote an edit:", got)
	}
	tr := get(t, s, made.ID)
	if len(tr.Moments) != 1 || !tr.Photos[0].TakenAt.Equal(taken) || tr.Days[0].Date != "2026-07-01" || tr.Moments[0].Time != "23:30" || *tr.Moments[0].Place.Lng != lng {
		t.Fatalf("%+v", tr)
	}
}

func TestUpdateIsAtomic(t *testing.T) {
	s := open(t, testdb.URL(t))
	boom := errors.New("boom")
	if err := s.Update(ctx, "portugal", func(tr *album.Trip) error { tr.Name = "x"; return boom }); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	// A constraint violation part way through must roll everything back.
	if err := s.Update(ctx, "portugal", func(tr *album.Trip) error {
		tr.Name = "x"
		tr.Moments[0].Verdict = "meh"
		return nil
	}); err == nil {
		t.Fatal("bad verdict accepted")
	}
	if get(t, s, "portugal").Name != "Portugal" {
		t.Fatal("partial write")
	}
	if err := s.Update(ctx, "nope", func(*album.Trip) error { return nil }); !errors.Is(err, album.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.Trip(ctx, "a\x00"); !errors.Is(err, album.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestConcurrentBuild(t *testing.T) {
	s := open(t, testdb.URL(t))
	tr := album.Trip{Name: "Busy"}
	for i, h := range []int{9, 9, 14, 20} {
		v := time.Date(2026, 7, 1, h, i, 0, 0, time.UTC)
		tr.AddPhoto(album.Photo{ID: album.NewID(), URL: "/uploads/x", TakenAt: &v})
	}
	tr, err := s.Create(ctx, tr)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := s.Update(ctx, tr.ID, func(tr *album.Trip) error { tr.Build(); return nil }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(get(t, s, tr.ID).Moments); n != 3 {
		t.Fatalf("%d moments, want 3", n)
	}
}

func TestConcurrentCreate(t *testing.T) {
	s := open(t, testdb.URL(t))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.Create(ctx, album.Trip{Name: "Same"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	trips, err := s.Trips(ctx)
	if err != nil || len(trips) != 11 {
		t.Fatal(len(trips), err)
	}
}

func TestUpgradeTitles(t *testing.T) {
	url := testdb.URL(t)
	s := open(t, url)
	lat, lng := 31.6258, -7.9891
	moment := func(id, title string) album.Moment {
		return album.Moment{ID: id, Day: "2026-05-12", Time: "09:00", Title: title,
			Place: album.Place{Category: album.CategorySights, Lat: &lat, Lng: &lng}, PlaceFromPhoto: true}
	}
	tr, err := s.Create(ctx, album.Trip{Name: "Old", Days: []album.Day{{Date: "2026-05-12"}},
		Moments: []album.Moment{moment("a", "Tuesday morning"), moment("b", "Breakfast")}})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.UpgradeTitles(ctx); err != nil {
			t.Fatal(err)
		}
		got := get(t, s, tr.ID)
		a, b := got.Moment("a"), got.Moment("b")
		if a.Title != "Morning in Marrakech" || a.TitleSource != album.TitleAuto || b.Title != "Breakfast" || b.TitleSource != album.TitleUser {
			t.Fatalf("%+v %+v", a, b)
		}
	}
	// The seeded trips' titles were all written by people.
	for _, seeded := range album.Seed() {
		for _, m := range get(t, s, seeded.ID).Moments {
			if m.TitleSource != album.TitleUser || m.Title != seeded.Moment(m.ID).Title {
				t.Errorf("seed %s: %q %q", seeded.ID, m.Title, m.TitleSource)
			}
		}
	}
}
