package album

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/match"
)

// The slideshow's reads: what choosing photos needs of their prints, and one day
// of a trip, so that stepping through a show never reads all of it.

// LooseID names, in place of a moment, the photos of a day that are in none.
func LooseID(day string) string { return loosePrefix + day }

const loosePrefix = "loose~"

// Look is what is known of a photo's picture.
type Look struct {
	Width, Height int
	Hashed        bool // the hashes tell something
	PHash, DHash  uint64
	Like          []string // photos it is paired with
	Sharpness     float64  // 0 = not known, or nothing to judge by
	Blank         bool     // measured, and there is nothing to see
}

// Looks reads the prints and pairs of a trip's photos, by photo ID: of those
// named, or of every photo when ids is nil.
func (s *Store) Looks(ctx context.Context, tripID string, ids []string) (map[string]Look, error) {
	out := map[string]Look{}
	err := s.read(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT photo_id, width, height, thumb IS NOT NULL AND NOT low_detail, phash, dhash, coalesce(sharpness, 0),
				CASE WHEN sharpness = 0 THEN thumb END
			FROM photo_prints WHERE trip_id = $1 AND ($2::text[] IS NULL OR photo_id = ANY($2))`, tripID, ids)
		if err != nil {
			return err
		}
		var id string
		var l Look
		var p, d int64
		var thumb []byte // only of a photo measured as 0
		if _, err := pgx.ForEachRow(rows, []any{&id, &l.Width, &l.Height, &l.Hashed, &p, &d, &l.Sharpness, &thumb}, func() error {
			c := l
			c.Blank = match.Blank(thumb)
			c.PHash, c.DHash = uint64(p), uint64(d)
			out[id] = c
			return nil
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT a, b FROM photo_pairs WHERE trip_id = $1 AND ($2::text[] IS NULL OR a = ANY($2))`, tripID, ids)
		if err != nil {
			return err
		}
		var a, b string
		_, err = pgx.ForEachRow(rows, []any{&a, &b}, func() error {
			l := out[a]
			l.Like = append(l.Like, b)
			out[a] = l
			return nil
		})
		return err
	})
	return out, err
}

// ShowDay is a trip holding only the day of one moment, or of a LooseID: that
// day's moments and photos.
func (s *Store) ShowDay(ctx context.Context, tripID, moment string) (Trip, error) {
	t := Trip{ID: tripID}
	if !possible(tripID) || !possible(moment) {
		return t, ErrNotFound
	}
	err := s.read(ctx, func(tx pgx.Tx) error {
		day, loose := strings.CutPrefix(moment, loosePrefix)
		var err error
		if loose {
			if _, bad := time.Parse(DateLayout, day); bad != nil {
				return ErrNotFound
			}
			err = tx.QueryRow(ctx, `SELECT list_dots FROM trips WHERE id = $1`, tripID).Scan(&t.ListDots)
		} else {
			err = tx.QueryRow(ctx, `SELECT m.day::text, t.list_dots FROM moments m JOIN trips t ON t.id = m.trip_id
				WHERE m.trip_id = $1 AND m.id = $2`, tripID, moment).Scan(&day, &t.ListDots)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		t.Days = []Day{{Date: day}}

		var m Moment
		rows, err := tx.Query(ctx, `SELECT id, day::text, time, title, coalesce(cover_id, ''), alt, object_position
			FROM moments WHERE trip_id = $1 AND day = $2::text::date ORDER BY position`, tripID, day)
		if err != nil {
			return err
		}
		if _, err := pgx.ForEachRow(rows, []any{&m.ID, &m.Day, &m.Time, &m.Title, &m.CoverID, &m.Alt, &m.ObjectPosition}, func() error {
			t.Moments = append(t.Moments, m)
			return nil
		}); err != nil {
			return err
		}
		var p Photo
		rows, err = tx.Query(ctx, `SELECT id, url, thumb_url, alt, object_position, taken_at, coalesce(day::text, ''), coalesce(moment_id, ''), favourite
			FROM photos WHERE trip_id = $1 AND day = $2::text::date ORDER BY position`, tripID, day)
		if err != nil {
			return err
		}
		_, err = pgx.ForEachRow(rows, []any{&p.ID, &p.URL, &p.Thumb, &p.Alt, &p.ObjectPosition, &p.TakenAt, &p.Day, &p.MomentID, &p.Favourite}, func() error {
			c := p
			c.TakenAt = copyOf(p.TakenAt)
			t.Photos = append(t.Photos, c)
			return nil
		})
		return err
	})
	return t, err
}
