package album

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// The Map tab and Saved places read a position, one day or the saved moments,
// and never the photos of the whole trip.

// Stop is a moment with a usable position.
type Stop struct {
	ID       string
	Day      int // index into Index.Days
	Lat, Lng float64
}

// MapData is what the Map tab shows.
type MapData struct {
	DayData        // Items holds the selected day, unless the whole trip was asked for
	Stops   []Stop // every located moment of the trip, in time order
	Theme   Theme
}

// AlbumMap reads the header, the position, where the trip's moments are and,
// unless wholeTrip, the moments of the selected day with their covers.
func (s *Store) AlbumMap(ctx context.Context, trip string, want Where, wholeTrip bool) (d MapData, err error) {
	if !possible(trip) {
		return d, ErrNotFound
	}
	err = s.read(ctx, func(tx pgx.Tx) error {
		if d.DayData, err = locate(ctx, tx, trip, want); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT theme_bg, theme_line, theme_lettering FROM trips WHERE id = $1`, trip).
			Scan(&d.Theme.Bg, &d.Theme.Line, &d.Theme.Lettering)
		if err != nil {
			return err
		}
		if d.Stops, err = readStops(ctx, tx, trip, d.Days); err != nil {
			return err
		}
		if wholeTrip || d.At.Day == "" {
			return nil
		}
		return readDay(ctx, tx, trip, DayRequest{Tiles: 1}, &d.DayData)
	})
	return d, err
}

func readStops(ctx context.Context, tx pgx.Tx, trip string, days []DayCount) ([]Stop, error) {
	dayNo := map[string]int{}
	for i, d := range days {
		dayNo[d.Date] = i
	}
	rows, err := tx.Query(ctx, `SELECT id, day::text, lat, lng FROM moments
		WHERE trip_id = $1 AND lat IS NOT NULL AND lng IS NOT NULL
		ORDER BY day, time COLLATE "C", position`, trip)
	if err != nil {
		return nil, err
	}
	var out []Stop
	var id, day string
	var lat, lng *float64
	_, err = pgx.ForEachRow(rows, []any{&id, &day, &lat, &lng}, func() error {
		if a, b, ok := Position(lat, lng); ok {
			out = append(out, Stop{ID: id, Day: dayNo[day], Lat: a, Lng: b})
		}
		return nil
	})
	return out, err
}

// SavedPlaces is what the Saved places page shows.
type SavedPlaces struct {
	DayData
	// Moments have a verdict, in trip order. Only what a row shows is set.
	Moments []SavedMoment
	Map     *TripMap // the drawn map, if the trip has one
}

// SavedMoment is a moment with a verdict and its cover.
type SavedMoment struct {
	Moment
	Cover Photo // zero if the moment has no photo
}

// SavedPlaces reads the header, the position and the saved moments of the
// selected day, or of every day.
func (s *Store) SavedPlaces(ctx context.Context, trip string, want Where, allDays bool) (d SavedPlaces, err error) {
	if !possible(trip) {
		return d, ErrNotFound
	}
	err = s.read(ctx, func(tx pgx.Tx) error {
		if d.DayData, err = locate(ctx, tx, trip, want); err != nil {
			return err
		}
		var artwork []byte
		if err := tx.QueryRow(ctx, `SELECT map FROM trips WHERE id = $1`, trip).Scan(&artwork); err != nil {
			return err
		}
		if artwork != nil {
			if err := json.Unmarshal(artwork, &d.Map); err != nil {
				return fmt.Errorf("trip %s map: %w", trip, err)
			}
		}
		day := d.At.Day
		if allDays {
			day = ""
		}
		d.Moments, err = readSaved(ctx, tx, trip, day)
		return err
	})
	return d, err
}

// readSaved reads the moments with a verdict, of one day or, for "", all.
func readSaved(ctx context.Context, tx pgx.Tx, trip, day string) ([]SavedMoment, error) {
	rows, err := tx.Query(ctx, `SELECT m.id, m.title, m.place_name, m.city, m.list_name, m.category, m.verdict, m.tip,
			m.object_position, coalesce(m.map_cluster, ''), coalesce(c.url, ''), coalesce(c.thumb_url, '')
		FROM moments m LEFT JOIN LATERAL (
			SELECT url, thumb_url FROM photos p WHERE p.trip_id = m.trip_id AND p.moment_id = m.id
			ORDER BY coalesce(p.id = m.cover_id, false) DESC, p.position LIMIT 1
		) c ON true
		WHERE m.trip_id = $1 AND m.verdict <> '' AND ($2 = '' OR m.day = NULLIF($2, '')::date)
		ORDER BY m.day, m.time COLLATE "C", m.position`, trip, day)
	if err != nil {
		return nil, err
	}
	var out []SavedMoment
	var m SavedMoment
	var cluster string
	_, err = pgx.ForEachRow(rows, []any{&m.ID, &m.Title, &m.Place.Name, &m.Place.City, &m.Place.ListName, &m.Place.Category,
		&m.Verdict, &m.Tip, &m.ObjectPosition, &cluster, &m.Cover.URL, &m.Cover.Thumb}, func() error {
		c := m
		if cluster != "" {
			c.Map = &MapPoint{Cluster: cluster}
		}
		out = append(out, c)
		return nil
	})
	return out, err
}
