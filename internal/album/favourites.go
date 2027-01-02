package album

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// SetFavourite marks or unmarks a photo of a trip.
func (s *Store) SetFavourite(ctx context.Context, tripID, id string, on bool) error {
	if !possible(tripID) || !possible(id) {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `UPDATE photos SET favourite = $3 WHERE trip_id = $1 AND id = $2`, tripID, id, on)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}

// Favourite is a marked photo, with where it is in the trip.
type Favourite struct {
	Photo
	Moment string // its moment's title; "" if in none
}

// Favourites returns one page, from 1, of the marked photos on the timeline: of
// a day, or of the whole trip with day "". They come by day, moment and time, as
// the gallery lists them. A page past the end gives the last one; number is the
// page returned and total counts them all.
func (s *Store) Favourites(ctx context.Context, tripID, day string, number, size int) (out []Favourite, page, total int, err error) {
	if !possible(tripID) || !possible(day) {
		return nil, 0, 0, ErrNotFound
	}
	const where = ` FROM photos p LEFT JOIN moments m ON m.trip_id = p.trip_id AND m.id = p.moment_id
		WHERE p.trip_id = $1 AND p.favourite AND p.day IS NOT NULL AND ($2 = '' OR p.day = NULLIF($2, '')::date)`
	err = s.read(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*)`+where, tripID, day).Scan(&total); err != nil {
			return err
		}
		page = min(max(number, 1), max(1, (total+size-1)/size))
		rows, err := tx.Query(ctx, `SELECT p.id, p.url, p.thumb_url, p.alt, p.object_position, p.day::text,
				coalesce(p.moment_id, ''), coalesce(m.title, '')`+where+`
			ORDER BY p.day, p.moment_id IS NULL, m.time COLLATE "C", m.position, p.taken_at NULLS LAST, p.position
			LIMIT $3 OFFSET $4`, tripID, day, size, (page-1)*size)
		if err != nil {
			return err
		}
		f := Favourite{Photo: Photo{Favourite: true}}
		_, err = pgx.ForEachRow(rows, []any{&f.ID, &f.URL, &f.Thumb, &f.Alt, &f.ObjectPosition, &f.Day, &f.MomentID, &f.Moment}, func() error {
			out = append(out, f)
			return nil
		})
		return err
	})
	return out, page, total, err
}

// Unmeasured is a fingerprinted photo whose sharpness is not known yet.
type Unmeasured struct {
	TripID, ID, URL string
	Small           string // the file to measure: the small copy, if there is one
}

// Unmeasured lists up to limit of them after (tripID, id).
func (s *Store) Unmeasured(ctx context.Context, tripID, id string, limit int) ([]Unmeasured, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.trip_id, p.id, p.url, coalesce(NULLIF(p.thumb_url, ''), p.url)
		FROM photo_prints r JOIN photos p ON p.trip_id = r.trip_id AND p.id = r.photo_id
		WHERE (r.trip_id, r.photo_id) > ($1, $2) AND r.sharpness IS NULL
		ORDER BY r.trip_id, r.photo_id LIMIT $3`, tripID, id, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Unmeasured])
}

// SetSharpness records a measurement, unless the photo's image has changed or it
// has one already.
func (s *Store) SetSharpness(ctx context.Context, u Unmeasured, sharpness float64) error {
	_, err := s.pool.Exec(ctx, `UPDATE photo_prints r SET sharpness = $4 FROM photos p
		WHERE r.trip_id = $1 AND r.photo_id = $2 AND r.sharpness IS NULL
			AND p.trip_id = r.trip_id AND p.id = r.photo_id AND p.url = $3`, u.TripID, u.ID, u.URL, sharpness)
	return err
}
