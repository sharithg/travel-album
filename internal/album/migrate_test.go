package album

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/testdb"
)

// A database at version 1 gains themes without being reseeded or losing edits.
func TestUpgradeToThemes(t *testing.T) {
	ctx := context.Background()
	url := testdb.URL(t)
	c, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	first, err := migrations.ReadFile("migrations/0001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		string(first),
		`CREATE TABLE schema_migrations (version integer PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`,
		`INSERT INTO schema_migrations (version, name) VALUES (1, '0001_init.sql')`,
		`INSERT INTO seeds (name) VALUES ('design')`,
		`INSERT INTO trips (id, name, accent) VALUES ('portugal', 'Renamed by hand', '#2A8C9C')`,
	} {
		if _, err := c.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	trips, err := s.Trips(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(trips) != 1 || trips[0].Name != "Renamed by hand" || trips[0].Accent != "#2A8C9C" || trips[0].Theme != DefaultTheme {
		t.Fatalf("after upgrade: %+v", trips)
	}
}
