package album

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Copy is a photo as shown beside a look-alike.
type Copy struct {
	ID, URL, Thumb string
	Width, Height  int // of the original; 0 = not known
	Bytes          int64
	TakenAt        *time.Time
	Source         string
	MomentID       string
	Moment         string // its title
}

// Pair is two photos that look alike, waiting for an answer.
type Pair struct{ A, B Copy }

// Skip is a file that did not become a new photo.
type Skip struct {
	ID, PhotoID   string
	Kind          string // exact, same or replaced
	Source        string
	DriveID, Name string
	SHA256        string
	Width, Height int
	Bytes         int64
	TakenAt       *time.Time
	MomentID      string
	Match         Copy // zero if that photo is gone
}

// ReviewCounts is what waits on a trip's duplicates page.
func (s *Store) ReviewCounts(ctx context.Context, tripID string) (pairs, skips int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM photo_pairs WHERE trip_id = $1 AND state = 'open'),
		(SELECT count(*) FROM photo_skips WHERE trip_id = $1)`, tripID).Scan(&pairs, &skips)
	return pairs, skips, err
}

const copyColumns = `p.id, p.url, p.thumb_url, coalesce(r.src_width, 0), coalesce(r.src_height, 0), coalesce(r.src_bytes, 0),
	p.taken_at, coalesce(r.source, ''), coalesce(p.moment_id, ''), coalesce(m.title, '')`

const copyJoins = ` JOIN photos p ON p.trip_id = x.trip_id AND p.id = x.id
	LEFT JOIN photo_prints r ON r.trip_id = p.trip_id AND r.photo_id = p.id
	LEFT JOIN moments m ON m.trip_id = p.trip_id AND m.id = p.moment_id`

func (c *Copy) targets() []any {
	return []any{&c.ID, &c.URL, &c.Thumb, &c.Width, &c.Height, &c.Bytes, &c.TakenAt, &c.Source, &c.MomentID, &c.Moment}
}

func (s *Store) copies(ctx context.Context, tripID string, ids []string) (map[string]Copy, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+copyColumns+` FROM (SELECT $1::text AS trip_id, unnest($2::text[]) AS id) x`+copyJoins, tripID, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]Copy{}
	var c Copy
	_, err = pgx.ForEachRow(rows, c.targets(), func() error {
		v := c
		v.TakenAt = copyOf(c.TakenAt)
		out[v.ID] = v
		return nil
	})
	return out, err
}

// Pairs returns a page of the open pairs, oldest first.
func (s *Store) Pairs(ctx context.Context, tripID string, limit, offset int) ([]Pair, error) {
	rows, err := s.pool.Query(ctx, `SELECT a, b FROM photo_pairs WHERE trip_id = $1 AND state = 'open'
		ORDER BY created_at, a, b LIMIT $2 OFFSET $3`, tripID, limit, offset)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ A, B string }])
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, k := range keys {
		ids = append(ids, k.A, k.B)
	}
	all, err := s.copies(ctx, tripID, ids)
	if err != nil {
		return nil, err
	}
	var out []Pair
	for _, k := range keys {
		out = append(out, Pair{all[k.A], all[k.B]})
	}
	return out, nil
}

const skipColumns = `id, photo_id, kind, source, drive_id, name, sha256, width, height, bytes, taken_at, moment_id`

func scanSkip(row pgx.CollectableRow) (k Skip, err error) {
	err = row.Scan(&k.ID, &k.PhotoID, &k.Kind, &k.Source, &k.DriveID, &k.Name, &k.SHA256, &k.Width, &k.Height, &k.Bytes, &k.TakenAt, &k.MomentID)
	return k, err
}

// Skips returns a page of what was left out or replaced, newest first.
func (s *Store) Skips(ctx context.Context, tripID string, limit, offset int) ([]Skip, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+skipColumns+` FROM photo_skips WHERE trip_id = $1
		ORDER BY created_at DESC, id LIMIT $2 OFFSET $3`, tripID, limit, offset)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanSkip)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, k := range out {
		ids = append(ids, k.PhotoID)
	}
	all, err := s.copies(ctx, tripID, ids)
	for i := range out {
		out[i].Match = all[out[i].PhotoID]
	}
	return out, err
}

// Skip returns one record, or ErrNotFound.
func (s *Store) Skip(ctx context.Context, tripID, id string) (Skip, error) {
	if !possible(id) {
		return Skip{}, ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `SELECT `+skipColumns+` FROM photo_skips WHERE trip_id = $1 AND id = $2`, tripID, id)
	if err != nil {
		return Skip{}, err
	}
	k, err := pgx.CollectExactlyOneRow(rows, scanSkip)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return k, err
}

// DismissSkips forgets records: one, or all with id "".
func (s *Store) DismissSkips(ctx context.Context, tripID, id string) error {
	if !possible(id) {
		return ErrNotFound
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM photo_skips WHERE trip_id = $1 AND ($2 = '' OR id = $2)`, tripID, id)
	return err
}

// KeepBoth records that two photos are different.
func (s *Store) KeepBoth(ctx context.Context, tripID, a, b string) error {
	if !possible(a) || !possible(b) {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `UPDATE photo_pairs SET state = 'different'
		WHERE trip_id = $1 AND a = least($2::text, $3::text) AND b = greatest($2::text, $3::text)`, tripID, a, b)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}

// KeepOne removes one photo of an open pair at the user's request, handing its
// roles to the other. It returns the URLs that may now be unused.
func (s *Store) KeepOne(ctx context.Context, tripID, keep, drop string) (old []string, err error) {
	if !possible(keep) || !possible(drop) {
		return nil, ErrNotFound
	}
	err = s.write(ctx, func(tx pgx.Tx) error {
		if err := lockTrip(ctx, tx, tripID); err != nil {
			return err
		}
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM photo_pairs WHERE trip_id = $1 AND state = 'open'
			AND a = least($2::text, $3::text) AND b = greatest($2::text, $3::text)`, tripID, keep, drop).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		t, err := loadTrip(ctx, tx, tripID)
		if err != nil {
			return err
		}
		gone := t.Photo(drop)
		if gone == nil || t.Photo(keep) == nil {
			return ErrNotFound
		}
		old = []string{gone.URL, gone.Thumb}
		var chosen bool
		if err := tx.QueryRow(ctx, `SELECT day_chosen FROM photos WHERE trip_id = $1 AND id = $2`, tripID, keep).Scan(&chosen); err != nil {
			return err
		}
		// The removed file stays known, so that it is not added again.
		if _, err := tx.Exec(ctx, `INSERT INTO photo_aliases (trip_id, photo_id, sha256, md5)
			SELECT trip_id, $3, sha256, md5 FROM (
				SELECT trip_id, sha256, md5 FROM photo_prints WHERE trip_id = $1 AND photo_id = $2
				UNION SELECT trip_id, sha256, md5 FROM photo_aliases WHERE trip_id = $1 AND photo_id = $2
			) f WHERE sha256 <> '' OR md5 <> '' ON CONFLICT DO NOTHING`, tripID, drop, keep); err != nil {
			return err
		}
		// The mark is the user's: it stays on the one kept.
		if gone.Favourite {
			if _, err := tx.Exec(ctx, `UPDATE photos SET favourite = true WHERE trip_id = $1 AND id = $2`, tripID, keep); err != nil {
				return err
			}
		}
		t.RemovePhoto(drop, keep, chosen)
		return saveTrip(ctx, tx, t)
	})
	return old, err
}

// RemovePhoto takes a photo out of the trip in favour of another, which takes
// over what it stood for and any date, place or moment it lacked. chosen says
// the user decided the kept photo's day.
func (t *Trip) RemovePhoto(drop, keep string, chosen bool) {
	gone, kept := t.Photo(drop), t.Photo(keep)
	if gone == nil || kept == nil || gone == kept {
		return
	}
	g := *gone
	if kept.TakenAt == nil {
		kept.TakenAt = g.TakenAt
	}
	if kept.Lat == nil {
		kept.Lat, kept.Lng = g.Lat, g.Lng
	}
	if kept.Day == "" && !chosen {
		kept.Day, kept.MomentID = g.Day, g.MomentID
	} else if kept.MomentID == "" && kept.Day == g.Day {
		kept.MomentID = g.MomentID
	}
	if t.Cover.URL == g.URL {
		t.Cover.URL = kept.URL
	}
	for i := range t.Days {
		if d := &t.Days[i]; d.CoverID == drop {
			d.CoverID = ""
			if kept.Day == d.Date {
				d.CoverID = keep
			}
		}
	}
	for i := range t.Moments {
		if m := &t.Moments[i]; m.CoverID == drop && m.ID == kept.MomentID {
			m.CoverID = keep
		}
	}
	t.Photos = slices.DeleteFunc(t.Photos, func(p Photo) bool { return p.ID == drop })
	t.tidyMoment(g.MomentID)
}
