package album

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// HasPhoto reports whether a trip already holds a photo.
func (s *Store) HasPhoto(ctx context.Context, tripID, id string) (has bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM photos WHERE trip_id = $1 AND id = $2)`, tripID, id).Scan(&has)
	return has, err
}

// AddPhoto adds one photo, sorted into the day it was taken, without touching
// any other. It reports false if the trip already holds it.
func (s *Store) AddPhoto(ctx context.Context, tripID string, p Photo) (added bool, err error) {
	if p.TakenAt != nil {
		p.Day = p.TakenAt.Format(DateLayout)
	}
	err = s.write(ctx, func(tx pgx.Tx) error {
		// The trip row is locked, as Update does.
		var id string
		if err := tx.QueryRow(ctx, `SELECT id FROM trips WHERE id = $1 FOR UPDATE`, tripID).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		added, err = insertPhoto(ctx, tx, tripID, p)
		return err
	})
	return added, err
}

// insertPhoto writes a new photo after the others, adding its day if need be.
// The caller holds the trip row.
func insertPhoto(ctx context.Context, tx pgx.Tx, tripID string, p Photo) (bool, error) {
	if p.Day != "" {
		if err := addDay(ctx, tx, tripID, p.Day); err != nil {
			return false, err
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO photos (trip_id, id, position, url, thumb_url, alt, taken_at, lat, lng, day)
		VALUES ($1, $2, (SELECT coalesce(max(position), -1) + 1 FROM photos WHERE trip_id = $1), $3, $4, $5, $6, $7, $8,
			NULLIF($9::text, '')::date) ON CONFLICT (trip_id, id) DO NOTHING`,
		tripID, p.ID, p.URL, p.Thumb, p.Alt, p.TakenAt, p.Lat, p.Lng, p.Day)
	return tag.RowsAffected() == 1, err
}

// addDay adds a day if it is new. A day that the trip's written date label does
// not cover drops the label, so the dates shown follow the days.
func addDay(ctx context.Context, tx pgx.Tx, tripID, day string) error {
	rows, err := tx.Query(ctx, `SELECT date::text FROM days WHERE trip_id = $1 ORDER BY date`, tripID)
	if err != nil {
		return err
	}
	days, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || slices.Contains(days, day) {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO days (trip_id, date) VALUES ($1, $2::text::date) ON CONFLICT DO NOTHING`, tripID, day); err != nil {
		return err
	}
	if len(days) > 0 && day > days[0] && day < days[len(days)-1] {
		return nil
	}
	date, err := time.Parse(DateLayout, day)
	if err != nil {
		return err
	}
	// With no days yet, a label naming the photo's month still holds.
	month := ""
	if len(days) == 0 {
		month = date.Format("January 2006")
	}
	_, err = tx.Exec(ctx, `UPDATE trips SET date_label = '' WHERE id = $1 AND date_label <> $2`, tripID, month)
	return err
}
