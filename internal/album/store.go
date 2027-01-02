package album

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is returned for an unknown trip.
var ErrNotFound = errors.New("not found")

// ErrCommitUnknown wraps a failed commit whose outcome is not known, such as a
// lost connection. Any other error from a change means nothing was saved.
var ErrCommitUnknown = errors.New("commit outcome unknown")

// Accents are given to new trips in turn.
var Accents = []string{"#F6B91A", "#2A8C9C", "#C8562B"}

// NewID returns a random 128-bit hex identifier.
func NewID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Store keeps trips in Postgres. Everything returned is a fresh copy.
type Store struct{ pool *pgxpool.Pool }

const (
	// connectWait bounds how long Open waits for the database.
	connectWait = 60 * time.Second
	// maxConns keeps us modest on a server shared with other projects.
	maxConns = 8
)

// Open connects, waiting for the database if need be, then migrates and seeds
// it. Errors never include the password.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("invalid database URL")
	}
	cfg.MaxConns = min(cfg.MaxConns, maxConns)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	wait, cancel := context.WithTimeout(ctx, connectWait)
	defer cancel()
	for {
		if err = pool.Ping(wait); err == nil {
			break
		}
		select {
		case <-wait.Done():
			pool.Close()
			return nil, fmt.Errorf("database not reachable: %w", err)
		case <-time.After(500 * time.Millisecond):
		}
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return setup(ctx, tx) }); err != nil {
		pool.Close()
		return nil, fmt.Errorf("database setup: %w", err)
	}
	return &Store{pool}, nil
}

// Close releases the connections.
func (s *Store) Close() { s.pool.Close() }

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// read runs fn against one consistent snapshot.
func (s *Store) read(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

// write runs fn in a transaction and commits it.
func (s *Store) write(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if err := fn(tx); err != nil {
		return err
	}
	err = tx.Commit(ctx)
	// A reply from the server, or a commit never sent, is a definite failure.
	var refused *pgconn.PgError
	if err != nil && !errors.As(err, &refused) && !errors.Is(err, pgx.ErrTxCommitRollback) && !pgconn.SafeToRetry(err) {
		return fmt.Errorf("%w: %w", ErrCommitUnknown, err)
	}
	return err
}

// Trips returns all trips, newest first.
func (s *Store) Trips(ctx context.Context) ([]Trip, error) {
	var out []Trip
	err := s.read(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM trips ORDER BY seq`)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, id := range ids {
			t, err := loadTrip(ctx, tx, id)
			if err != nil {
				return err
			}
			out = append(out, t)
		}
		return nil
	})
	slices.SortStableFunc(out, func(a, b Trip) int { return strings.Compare(b.Start(), a.Start()) })
	return out, err
}

// possible reports whether id could be stored at all; Postgres rejects NUL and
// invalid UTF-8.
func possible(id string) bool { return utf8.ValidString(id) && !strings.ContainsRune(id, 0) }

// Trip returns one trip, or ErrNotFound.
func (s *Store) Trip(ctx context.Context, id string) (t Trip, err error) {
	if !possible(id) {
		return Trip{}, ErrNotFound
	}
	err = s.read(ctx, func(tx pgx.Tx) error {
		t, err = loadTrip(ctx, tx, id)
		return err
	})
	return t, err
}

// Create stores a new trip, assigning its ID and accent.
func (s *Store) Create(ctx context.Context, t Trip) (Trip, error) {
	t, _, err := s.CreateAdmit(ctx, t, nil)
	return t, err
}

// CreateAdmit is Create with photos arriving in the same change, each sorted
// into the day it was taken.
func (s *Store) CreateAdmit(ctx context.Context, t Trip, in []Incoming) (Trip, []Admission, error) {
	var out []Admission
	err := s.write(ctx, func(tx pgx.Tx) error {
		// Serialise creation so two trips cannot pick the same ID.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(setupLock)); err != nil {
			return err
		}
		base := slug(t.Name)
		t.ID = base
		// "new" would collide with the /trips/new route.
		for n := 2; ; n++ {
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM trips WHERE id = $1)`, t.ID).Scan(&taken); err != nil {
				return err
			}
			if !taken && t.ID != "new" {
				break
			}
			t.ID = fmt.Sprintf("%s-%d", base, n)
		}
		if t.Accent == "" {
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM trips`).Scan(&count); err != nil {
				return err
			}
			t.Accent = Accents[count%len(Accents)]
		}
		if t.Theme == (Theme{}) {
			t.Theme = DefaultTheme
		}
		if err := saveTrip(ctx, tx, t); err != nil {
			return err
		}
		out = out[:0]
		for _, i := range in {
			i.Photo.sortByDate()
			a, err := admit(ctx, tx, t.ID, i, true)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		return nil
	})
	if err != nil {
		return Trip{}, nil, err
	}
	return t, out, nil
}

// Update loads a trip, applies fn and saves the result, all in one transaction.
// The trip row is locked, so updates of one trip run one at a time. Nothing is
// saved if fn fails.
func (s *Store) Update(ctx context.Context, id string, fn func(*Trip) error) error {
	if !possible(id) {
		return ErrNotFound
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		var locked string
		err := tx.QueryRow(ctx, `SELECT id FROM trips WHERE id = $1 FOR UPDATE`, id).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		t, err := loadTrip(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := fn(&t); err != nil {
			return err
		}
		return saveTrip(ctx, tx, t)
	})
}

func loadTrip(ctx context.Context, tx pgx.Tx, id string) (Trip, error) {
	t := Trip{ID: id}
	var artwork []byte
	err := tx.QueryRow(ctx, `SELECT name, summary, accent, cover_url, cover_alt, cover_position,
			date_label, coalesce(sort_date::text, ''), extra_photos, list_dots, map, theme_bg, theme_line, theme_lettering
		FROM trips WHERE id = $1`, id).Scan(&t.Name, &t.Summary, &t.Accent, &t.Cover.URL, &t.Cover.Alt, &t.Cover.Position,
		&t.DateLabel, &t.SortDate, &t.ExtraPhotos, &t.ListDots, &artwork,
		&t.Theme.Bg, &t.Theme.Line, &t.Theme.Lettering)
	if errors.Is(err, pgx.ErrNoRows) {
		return Trip{}, ErrNotFound
	} else if err != nil {
		return Trip{}, err
	}
	if artwork != nil {
		if err := json.Unmarshal(artwork, &t.Map); err != nil {
			return Trip{}, fmt.Errorf("trip %s map: %w", id, err)
		}
	}

	var d Day
	rows, err := tx.Query(ctx, `SELECT date::text, city, short_city, summary, coalesce(cover_id, ''), cover_alt, cover_position
		FROM days WHERE trip_id = $1 ORDER BY date`, id)
	if err != nil {
		return Trip{}, err
	}
	_, err = pgx.ForEachRow(rows, []any{&d.Date, &d.City, &d.ShortCity, &d.Summary, &d.CoverID, &d.CoverAlt, &d.CoverPosition}, func() error {
		t.Days = append(t.Days, d)
		return nil
	})
	if err != nil {
		return Trip{}, err
	}

	var m Moment
	var x, y, miniX, miniY, refX, refY *int
	var aria, refName, cluster *string
	rows, err = tx.Query(ctx, `SELECT id, day::text, time, title, short_title, caption, place_name, city, list_name, phone_label,
			category, lat, lng, place_from_photo, verdict, tip, coalesce(cover_id, ''), alt, object_position, extra_photos,
			map_x, map_y, map_mini_x, map_mini_y, map_mini_aria, map_ref_name, map_ref_x, map_ref_y, map_cluster, title_source
		FROM moments WHERE trip_id = $1 ORDER BY position`, id)
	if err != nil {
		return Trip{}, err
	}
	_, err = pgx.ForEachRow(rows, []any{&m.ID, &m.Day, &m.Time, &m.Title, &m.ShortTitle, &m.Caption, &m.Place.Name, &m.Place.City,
		&m.Place.ListName, &m.Place.PhoneLabel, &m.Place.Category, &m.Place.Lat, &m.Place.Lng, &m.PlaceFromPhoto, &m.Verdict,
		&m.Tip, &m.CoverID, &m.Alt, &m.ObjectPosition, &m.ExtraPhotos,
		&x, &y, &miniX, &miniY, &aria, &refName, &refX, &refY, &cluster, &m.TitleSource}, func() error {
		c := m
		c.Place.Lat, c.Place.Lng = copyOf(m.Place.Lat), copyOf(m.Place.Lng)
		if x != nil {
			c.Map = &MapPoint{X: *x, Y: *y, MiniX: *miniX, MiniY: *miniY, MiniAria: *aria,
				RefName: *refName, RefX: *refX, RefY: *refY, Cluster: *cluster}
		}
		t.Moments = append(t.Moments, c)
		return nil
	})
	if err != nil {
		return Trip{}, err
	}

	var p Photo
	rows, err = tx.Query(ctx, `SELECT id, url, thumb_url, alt, object_position, taken_at, lat, lng, coalesce(day::text, ''), coalesce(moment_id, ''), day_chosen, favourite
		FROM photos WHERE trip_id = $1 ORDER BY position`, id)
	if err != nil {
		return Trip{}, err
	}
	_, err = pgx.ForEachRow(rows, []any{&p.ID, &p.URL, &p.Thumb, &p.Alt, &p.ObjectPosition, &p.TakenAt, &p.Lat, &p.Lng, &p.Day, &p.MomentID, &p.DayChosen, &p.Favourite}, func() error {
		c := p
		c.TakenAt, c.Lat, c.Lng = copyOf(p.TakenAt), copyOf(p.Lat), copyOf(p.Lng)
		t.Photos = append(t.Photos, c)
		return nil
	})
	return t, err
}

// copyOf detaches a scanned pointer from the reused scan target.
func copyOf[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// saveTrip writes the whole trip: it upserts what the trip holds and deletes the
// moments, photos and days it no longer does. Foreign keys are checked at commit.
func saveTrip(ctx context.Context, tx pgx.Tx, t Trip) error {
	var artwork []byte
	if t.Map != nil {
		var err error
		if artwork, err = json.Marshal(t.Map); err != nil {
			return err
		}
	}
	if t.Theme == (Theme{}) {
		t.Theme = DefaultTheme
	}
	b := &pgx.Batch{}
	b.Queue(`INSERT INTO trips (id, name, summary, accent, cover_url, cover_alt, cover_position,
			date_label, sort_date, extra_photos, list_dots, map, theme_bg, theme_line, theme_lettering)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9::text, '')::date, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (id) DO UPDATE SET (name, summary, accent, cover_url, cover_alt, cover_position,
			date_label, sort_date, extra_photos, list_dots, map, theme_bg, theme_line, theme_lettering)
		= (EXCLUDED.name, EXCLUDED.summary, EXCLUDED.accent, EXCLUDED.cover_url, EXCLUDED.cover_alt, EXCLUDED.cover_position,
			EXCLUDED.date_label, EXCLUDED.sort_date, EXCLUDED.extra_photos, EXCLUDED.list_dots, EXCLUDED.map,
			EXCLUDED.theme_bg, EXCLUDED.theme_line, EXCLUDED.theme_lettering)`,
		t.ID, t.Name, t.Summary, t.Accent, t.Cover.URL, t.Cover.Alt, t.Cover.Position,
		t.DateLabel, t.SortDate, t.ExtraPhotos, t.ListDots, artwork,
		t.Theme.Bg, t.Theme.Line, t.Theme.Lettering)

	dates := []string{}
	for _, d := range t.Days {
		dates = append(dates, d.Date)
		b.Queue(`INSERT INTO days (trip_id, date, city, short_city, summary, cover_id, cover_alt, cover_position)
			VALUES ($1, $2::text::date, $3, $4, $5, NULLIF($6::text, ''), $7, $8)
			ON CONFLICT (trip_id, date) DO UPDATE SET (city, short_city, summary, cover_id, cover_alt, cover_position)
			= (EXCLUDED.city, EXCLUDED.short_city, EXCLUDED.summary, EXCLUDED.cover_id, EXCLUDED.cover_alt, EXCLUDED.cover_position)`,
			t.ID, d.Date, d.City, d.ShortCity, d.Summary, d.CoverID, d.CoverAlt, d.CoverPosition)
	}

	momentIDs := []string{}
	for i, m := range t.Moments {
		momentIDs = append(momentIDs, m.ID)
		pin := make([]any, 9)
		if p := m.Map; p != nil {
			pin = []any{p.X, p.Y, p.MiniX, p.MiniY, p.MiniAria, p.RefName, p.RefX, p.RefY, p.Cluster}
		}
		args := append([]any{t.ID, m.ID, i, m.Day, m.Time, m.Title, m.ShortTitle, m.Caption, m.Place.Name, m.Place.City,
			m.Place.ListName, m.Place.PhoneLabel, string(m.Place.Category), m.Place.Lat, m.Place.Lng, m.PlaceFromPhoto,
			string(m.Verdict), m.Tip, m.CoverID, m.Alt, m.ObjectPosition, m.ExtraPhotos}, pin...)
		args = append(args, m.TitleSource)
		b.Queue(`INSERT INTO moments (trip_id, id, position, day, time, title, short_title, caption, place_name, city,
				list_name, phone_label, category, lat, lng, place_from_photo, verdict, tip, cover_id, alt, object_position,
				extra_photos, map_x, map_y, map_mini_x, map_mini_y, map_mini_aria, map_ref_name, map_ref_x, map_ref_y, map_cluster, title_source)
			VALUES ($1, $2, $3, $4::text::date, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18,
				NULLIF($19::text, ''), $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32)
			ON CONFLICT (trip_id, id) DO UPDATE SET (position, day, time, title, short_title, caption, place_name, city,
				list_name, phone_label, category, lat, lng, place_from_photo, verdict, tip, cover_id, alt, object_position,
				extra_photos, map_x, map_y, map_mini_x, map_mini_y, map_mini_aria, map_ref_name, map_ref_x, map_ref_y, map_cluster, title_source)
			= (EXCLUDED.position, EXCLUDED.day, EXCLUDED.time, EXCLUDED.title, EXCLUDED.short_title, EXCLUDED.caption,
				EXCLUDED.place_name, EXCLUDED.city, EXCLUDED.list_name, EXCLUDED.phone_label, EXCLUDED.category, EXCLUDED.lat,
				EXCLUDED.lng, EXCLUDED.place_from_photo, EXCLUDED.verdict, EXCLUDED.tip, EXCLUDED.cover_id, EXCLUDED.alt,
				EXCLUDED.object_position, EXCLUDED.extra_photos, EXCLUDED.map_x, EXCLUDED.map_y, EXCLUDED.map_mini_x,
				EXCLUDED.map_mini_y, EXCLUDED.map_mini_aria, EXCLUDED.map_ref_name, EXCLUDED.map_ref_x, EXCLUDED.map_ref_y,
				EXCLUDED.map_cluster, EXCLUDED.title_source)`, args...)
	}

	photoIDs := []string{}
	for i, p := range t.Photos {
		photoIDs = append(photoIDs, p.ID)
		b.Queue(`INSERT INTO photos (trip_id, id, position, url, alt, object_position, taken_at, lat, lng, day, moment_id, thumb_url, day_chosen)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10::text, '')::date, NULLIF($11::text, ''), $12, $13)
			ON CONFLICT (trip_id, id) DO UPDATE SET (position, url, alt, object_position, taken_at, lat, lng, day, moment_id, thumb_url, day_chosen)
			= (EXCLUDED.position, EXCLUDED.url, EXCLUDED.alt, EXCLUDED.object_position, EXCLUDED.taken_at, EXCLUDED.lat,
				EXCLUDED.lng, EXCLUDED.day, EXCLUDED.moment_id, EXCLUDED.thumb_url, EXCLUDED.day_chosen)`,
			t.ID, p.ID, i, p.URL, p.Alt, p.ObjectPosition, p.TakenAt, p.Lat, p.Lng, p.Day, p.MomentID, p.Thumb, p.DayChosen)
	}

	b.Queue(`DELETE FROM photos WHERE trip_id = $1 AND id <> ALL($2)`, t.ID, photoIDs)
	b.Queue(`DELETE FROM moments WHERE trip_id = $1 AND id <> ALL($2)`, t.ID, momentIDs)
	b.Queue(`DELETE FROM days WHERE trip_id = $1 AND date <> ALL($2::text[]::date[])`, t.ID, dates)
	return tx.SendBatch(ctx, b).Close()
}

func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			if b.Len() >= 48 {
				break
			}
		} else {
			dash = true
		}
	}
	if b.Len() == 0 {
		return "trip"
	}
	return b.String()
}
