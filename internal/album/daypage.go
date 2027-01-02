package album

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
)

// The album's pages show one day at a time, so they read that day and a summary
// of the others, never the whole trip.

// DayCount is a day as the day selector shows it. Photos includes the counted
// photos that have no image (seed data).
type DayCount struct {
	Date, City      string
	Photos, Moments int
}

// Index is what the trip header and day selector need.
type Index struct {
	Name, Accent, DateRange string
	Days                    []DayCount
	Photos                  int // the whole trip, dated or not
	Moments                 int
	Pending                 int // photos in no moment
}

// Where is a position in a trip: a day, a moment of it and a photo of that.
// Any part may be empty.
type Where struct{ Day, Moment, Photo string }

// Locate checks a wanted position against what the trip holds and returns the
// one to show. momentDay is the wanted moment's day, photoDay and photoMoment
// the wanted photo's; "" means unknown. A day that exists wins; otherwise the
// day follows the moment, then the photo, then is the first. A moment or photo
// that is not on that day is dropped. named reports whether anything wanted was
// usable, so that links between views only carry a position that was asked for.
func Locate(days []string, want Where, momentDay, photoDay, photoMoment string) (at Where, named bool) {
	has := func(d string) bool { return d != "" && slices.Contains(days, d) }
	switch {
	case has(want.Day):
		at.Day, named = want.Day, true
	case has(momentDay):
		at.Day, named = momentDay, true
	case has(photoDay):
		at.Day, named = photoDay, true
	case len(days) > 0:
		at.Day = days[0]
	}
	if at.Day == "" {
		return Where{}, false
	}
	if momentDay == at.Day {
		at.Moment = want.Moment
	}
	if photoDay == at.Day && (at.Moment == "" || at.Moment == photoMoment) {
		at.Photo, at.Moment = want.Photo, photoMoment
	}
	return at, named
}

// DayMoment is a moment of the selected day with the first of its photos.
type DayMoment struct {
	Moment
	Stored int     // photos with an image
	Photos []Photo // from Start: the cover first, then as taken
	Start  int
}

// DayRequest says what of a day to read.
type DayRequest struct {
	Want      Where
	Tiles     int // photos to read of each group that is not paged
	PageSize  int
	Page      int // page of the wanted moment; 0 = not paged
	LoosePage int // page of the day's photos in no moment; 0 = not paged
}

// DayData is the header, the position and the selected day.
type DayData struct {
	Index
	At      Where
	Named   bool
	Items   []DayMoment
	Loose   DayMoment // the day's photos in no moment
	Page    int       // page of At.Moment shown, or 0
	InLoose int       // page of Loose shown, or 0
}

// AlbumIndex reads the header and resolves a position, without the day itself.
func (s *Store) AlbumIndex(ctx context.Context, trip string, want Where) (d DayData, err error) {
	if !possible(trip) {
		return d, ErrNotFound
	}
	err = s.read(ctx, func(tx pgx.Tx) error {
		d, err = locate(ctx, tx, trip, want)
		return err
	})
	return d, err
}

// AlbumDay reads the header, the position and what the selected day shows.
func (s *Store) AlbumDay(ctx context.Context, trip string, req DayRequest) (d DayData, err error) {
	if !possible(trip) {
		return d, ErrNotFound
	}
	err = s.read(ctx, func(tx pgx.Tx) error {
		if d, err = locate(ctx, tx, trip, req.Want); err != nil || d.At.Day == "" {
			return err
		}
		return readDay(ctx, tx, trip, req, &d)
	})
	return d, err
}

func locate(ctx context.Context, tx pgx.Tx, trip string, want Where) (DayData, error) {
	var d DayData
	var label string
	var extra, listDots int
	err := tx.QueryRow(ctx, `SELECT name, accent, date_label, extra_photos, list_dots FROM trips WHERE id = $1`, trip).
		Scan(&d.Name, &d.Accent, &label, &extra, &listDots)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	} else if err != nil {
		return d, err
	}
	// Seed trips without moments only hold cover art, which is not waiting.
	err = tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE moment_id IS NULL AND ($2 = 0 OR url LIKE '/uploads/%'))
		FROM photos WHERE trip_id = $1`, trip, listDots).Scan(&d.Photos, &d.Pending)
	if err != nil {
		return d, err
	}
	d.Photos += extra
	rows, err := tx.Query(ctx, `SELECT d.date::text, d.city, coalesce(p.n, 0), coalesce(m.n, 0), coalesce(m.extra, 0)
		FROM days d
		LEFT JOIN (SELECT day, count(*) AS n FROM photos WHERE trip_id = $1 GROUP BY day) p ON p.day = d.date
		LEFT JOIN (SELECT day, count(*) AS n, sum(extra_photos) AS extra FROM moments WHERE trip_id = $1 GROUP BY day) m ON m.day = d.date
		WHERE d.trip_id = $1 ORDER BY d.date`, trip)
	if err != nil {
		return d, err
	}
	var day DayCount
	var counted int
	var dates []string
	shape := Trip{DateLabel: label}
	_, err = pgx.ForEachRow(rows, []any{&day.Date, &day.City, &day.Photos, &day.Moments, &counted}, func() error {
		c := day
		c.Photos += counted
		d.Days = append(d.Days, c)
		d.Photos += counted
		d.Moments += c.Moments
		dates = append(dates, c.Date)
		shape.Days = append(shape.Days, Day{Date: c.Date})
		return nil
	})
	if err != nil {
		return d, err
	}
	d.DateRange = shape.DateRange()

	var momentDay, photoDay, photoMoment string
	if want.Moment != "" && possible(want.Moment) {
		err = tx.QueryRow(ctx, `SELECT day::text FROM moments WHERE trip_id = $1 AND id = $2`, trip, want.Moment).Scan(&momentDay)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return d, err
		}
	}
	if want.Photo != "" && possible(want.Photo) {
		err = tx.QueryRow(ctx, `SELECT coalesce(day::text, ''), coalesce(moment_id, '') FROM photos WHERE trip_id = $1 AND id = $2`,
			trip, want.Photo).Scan(&photoDay, &photoMoment)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return d, err
		}
	}
	d.At, d.Named = Locate(dates, want, momentDay, photoDay, photoMoment)
	return d, nil
}

// ranked numbers the photos of the selected day within their moment, in the
// order the slideshow shows them: the cover, then as taken. $1 is the trip and
// $2 the day. Photos in no moment have an empty group.
const ranked = `WITH ranked AS (
	SELECT coalesce(p.moment_id, '') AS grp, p.id, p.url, p.thumb_url, p.alt, p.object_position, p.favourite,
		count(*) OVER (PARTITION BY p.moment_id) AS n,
		row_number() OVER (PARTITION BY p.moment_id
			ORDER BY coalesce(p.id = m.cover_id, false) DESC, p.taken_at NULLS LAST, p.position) - 1 AS i
	FROM photos p LEFT JOIN moments m ON m.trip_id = p.trip_id AND m.id = p.moment_id
	WHERE p.trip_id = $1 AND p.day = $2::text::date
) `

func readDay(ctx context.Context, tx pgx.Tx, trip string, req DayRequest, d *DayData) error {
	var m Moment
	rows, err := tx.Query(ctx, `SELECT id, day::text, time, title, caption, place_name, city, lat, lng, verdict, tip,
			coalesce(cover_id, ''), alt, object_position, extra_photos
		FROM moments WHERE trip_id = $1 AND day = $2::text::date ORDER BY time COLLATE "C", position`, trip, d.At.Day)
	if err != nil {
		return err
	}
	at := map[string]int{}
	_, err = pgx.ForEachRow(rows, []any{&m.ID, &m.Day, &m.Time, &m.Title, &m.Caption, &m.Place.Name, &m.Place.City,
		&m.Place.Lat, &m.Place.Lng, &m.Verdict, &m.Tip, &m.CoverID, &m.Alt, &m.ObjectPosition, &m.ExtraPhotos}, func() error {
		at[m.ID] = len(d.Items)
		c := m
		c.Place.Lat, c.Place.Lng = copyOf(m.Place.Lat), copyOf(m.Place.Lng)
		d.Items = append(d.Items, DayMoment{Moment: c})
		return nil
	})
	if err != nil {
		return err
	}

	var grp string
	var n, i int
	var p Photo
	scan := []any{&grp, &p.ID, &p.URL, &p.Thumb, &p.Alt, &p.ObjectPosition, &p.Favourite, &n, &i}
	group := func() *DayMoment {
		if grp == "" {
			return &d.Loose
		}
		if j, ok := at[grp]; ok {
			return &d.Items[j]
		}
		return nil
	}
	add := func() error {
		if g := group(); g != nil {
			c := p
			c.Day, c.MomentID = d.At.Day, grp
			g.Stored = n
			g.Photos = append(g.Photos, c)
		}
		return nil
	}
	rows, err = tx.Query(ctx, ranked+`SELECT grp, id, url, thumb_url, alt, object_position, favourite, n, i FROM ranked WHERE i < $3 ORDER BY grp, i`,
		trip, d.At.Day, req.Tiles)
	if err != nil {
		return err
	}
	if _, err := pgx.ForEachRow(rows, scan, add); err != nil {
		return err
	}
	if req.PageSize <= 0 {
		return nil
	}

	// A photo beyond the first tiles opens the page that holds it.
	if d.At.Photo != "" && req.Page == 0 && req.LoosePage == 0 {
		var index int
		err := tx.QueryRow(ctx, ranked+`SELECT i, n FROM ranked WHERE id = $3`, trip, d.At.Day, d.At.Photo).Scan(&index, &n)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if index >= req.Tiles-1 && n > req.Tiles {
			if d.At.Moment == "" {
				req.LoosePage = index/req.PageSize + 1
			} else {
				req.Page = index/req.PageSize + 1
			}
		}
	}
	// page replaces a group's first tiles with one page of it.
	page := func(id string, g *DayMoment, number int) (int, error) {
		if number <= 0 || g.Stored == 0 {
			return 0, nil
		}
		number = min(number, (g.Stored+req.PageSize-1)/req.PageSize)
		g.Start, g.Photos = (number-1)*req.PageSize, nil
		rows, err := tx.Query(ctx, ranked+`SELECT grp, id, url, thumb_url, alt, object_position, favourite, n, i FROM ranked
			WHERE grp = $3 AND i >= $4 AND i < $5 ORDER BY i`, trip, d.At.Day, id, g.Start, g.Start+req.PageSize)
		if err != nil {
			return 0, err
		}
		_, err = pgx.ForEachRow(rows, scan, add)
		return number, err
	}
	if j, ok := at[d.At.Moment]; ok {
		if d.Page, err = page(d.At.Moment, &d.Items[j], req.Page); err != nil {
			return err
		}
	}
	d.InLoose, err = page("", &d.Loose, req.LoosePage)
	return err
}
