package album

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/testdb"
)

// Migration 0003 fills the seeded moments an existing database has no position
// for, and leaves edited ones alone. Filled values match a fresh install.
func TestSeedCoordinatesMigration(t *testing.T) {
	ctx := context.Background()
	url := testdb.URL(t)
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	// Back to how version 2 left a database, with some moments edited since.
	for _, sql := range []string{
		`DELETE FROM schema_migrations WHERE version = 3`,
		`UPDATE moments SET lat = NULL, lng = NULL`,
		`UPDATE moments SET place_name = 'Somewhere else' WHERE id = 'alfama'`,
		`UPDATE moments SET city = 'Another city' WHERE id = 'the-bridge'`,
		`UPDATE moments SET lat = 1, lng = 2 WHERE id = 'pena-palace'`,
		`UPDATE moments SET lat = 3 WHERE id = 'last-lunch'`,
	} {
		if _, err := c.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	s, err = Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Trip(ctx, "portugal")
	if err != nil {
		t.Fatal(err)
	}
	fresh := Seed()[0]
	if len(got.Moments) != 9 || len(fresh.Moments) != 9 {
		t.Fatalf("%d moments, %d seeded", len(got.Moments), len(fresh.Moments))
	}
	for _, m := range got.Moments {
		lat, lng, ok := Position(m.Place.Lat, m.Place.Lng)
		switch m.ID {
		case "alfama", "the-bridge":
			if m.Place.Lat != nil || m.Place.Lng != nil {
				t.Errorf("%s: moved moment was filled", m.ID)
			}
		case "pena-palace":
			if lat != 1 || lng != 2 {
				t.Errorf("%s: own position replaced with %v, %v", m.ID, lat, lng)
			}
		case "last-lunch":
			if m.Place.Lng != nil || *m.Place.Lat != 3 {
				t.Errorf("%s: partial position changed", m.ID)
			}
		default:
			want := fresh.Moment(m.ID)
			if !ok || lat != *want.Place.Lat || lng != *want.Place.Lng {
				t.Errorf("%s: %v %v, fresh install has %v %v", m.ID, m.Place.Lat, m.Place.Lng, want.Place.Lat, want.Place.Lng)
			}
		}
	}
}
