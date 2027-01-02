package album

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"travel-album/internal/match"
)

// Where a photo came from.
const (
	SourceDevice = "device"
	SourceDrive  = "drive"
)

// What became of an incoming photo.
const (
	Added     = "added"
	Replaced  = "replaced"  // its image took the place of a poorer copy
	Duplicate = "duplicate" // left out, and recorded
	Present   = "present"   // this very upload had already arrived
	proceed   = ""          // Precheck: it has to be stored first
)

// How a photo matched.
const (
	KindExact = "exact"
	KindSame  = "same"
)

// Incoming is a picture on its way into a trip.
type Incoming struct {
	Photo    Photo // as it would be added; URL may name a file not yet stored
	Print    match.Print
	Name     string // the file's name, to tell the user what was left out
	Source   string // SourceDevice or SourceDrive
	DriveID  string
	MomentID string // the moment it is being added to, for "Add anyway" later
	Force    bool   // add it whatever it matches
}

// Admission is what became of an incoming photo.
type Admission struct {
	Result  string
	PhotoID string   // the photo that now stands for it
	Kind    string   // KindExact or KindSame, for a match
	Old     []string // URLs a replacement left behind
}

// maxSuggestions is how many look-alikes one new photo is paired with, so that
// a long burst does not make a suggestion of every two frames.
const maxSuggestions = 3

// lockTrip holds the trip row, so that its photos change one at a time. The lock
// leaves the row's key free: a sync's other writes check it while holding the
// sync's own row, which would otherwise deadlock.
func lockTrip(ctx context.Context, tx pgx.Tx, tripID string) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM trips WHERE id = $1 FOR NO KEY UPDATE`, tripID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

type found struct {
	id      string
	print   match.Print
	verdict match.Verdict
	far     float64 // smaller is closer
}

const printColumns = `photo_id, sha256, md5, phash, dhash, low_detail, width, height, bytes, src_width, src_height, src_bytes, src_format`

func scanPrint(row pgx.CollectableRow) (f found, err error) {
	var ph, dh int64
	p := &f.print
	err = row.Scan(&f.id, &p.SHA256, &p.MD5, &ph, &dh, &p.LowDetail, &p.Width, &p.Height, &p.Bytes, &p.SrcWidth, &p.SrcHeight, &p.SrcBytes, &p.SrcFormat)
	p.PHash, p.DHash = uint64(ph), uint64(dh)
	return f, err
}

// matches finds the trip's photos that p matches, best first: the same file,
// then the same picture, then look-alikes.
func matches(ctx context.Context, tx pgx.Tx, tripID, self string, p match.Print) ([]found, error) {
	// The same file, as stored or as once stood for a photo.
	var id string
	err := tx.QueryRow(ctx, `SELECT photo_id FROM (
			SELECT photo_id, sha256, md5 FROM photo_prints WHERE trip_id = $1 AND (($2 <> '' AND sha256 = $2) OR ($3 <> '' AND md5 = $3))
			UNION ALL
			SELECT photo_id, sha256, md5 FROM photo_aliases WHERE trip_id = $1 AND (($2 <> '' AND sha256 = $2) OR ($3 <> '' AND md5 = $3))
		) f WHERE photo_id <> $4 LIMIT 1`, tripID, p.SHA256, p.MD5, self).Scan(&id)
	if err == nil {
		return []found{{id: id, verdict: match.Exact}}, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if p.Thumb == nil {
		return nil, nil
	}
	// Hashes of the whole trip are small; thumbnails are read for the few near.
	rows, err := tx.Query(ctx, `SELECT `+printColumns+` FROM photo_prints WHERE trip_id = $1 AND thumb IS NOT NULL AND photo_id <> $2`, tripID, self)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, scanPrint)
	if err != nil {
		return nil, err
	}
	near := map[string]found{}
	var ids []string
	for _, f := range all {
		if match.Near(p, f.print) {
			near[f.id], ids = f, append(ids, f.id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err = tx.Query(ctx, `SELECT pr.photo_id, pr.thumb, ph.taken_at FROM photo_prints pr
		JOIN photos ph ON ph.trip_id = pr.trip_id AND ph.id = pr.photo_id
		WHERE pr.trip_id = $1 AND pr.photo_id = ANY($2)`, tripID, ids)
	if err != nil {
		return nil, err
	}
	var out []found
	var thumb []byte
	var taken *time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &thumb, &taken}, func() error {
		f := near[id]
		f.print.Thumb, f.print.TakenAt = slices.Clone(thumb), copyOf(taken)
		if f.verdict = match.Compare(p, f.print); f.verdict != match.Different {
			d := match.Measure(p, f.print)
			f.far = d.Mean + d.Block/8 + float64(d.PHash+d.DHash)/4
			out = append(out, f)
		}
		return nil
	})
	slices.SortFunc(out, func(a, b found) int {
		if a.verdict != b.verdict {
			return int(b.verdict - a.verdict)
		}
		switch {
		case a.far < b.far:
			return -1
		case a.far > b.far:
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
	return out, err
}

// admit brings one photo into a trip whose row the caller holds: it is added,
// takes the place of a poorer copy, or is left out and recorded. With stored
// false nothing that needs the file is done, and Result "" asks for it to be
// stored and admitted again.
func admit(ctx context.Context, tx pgx.Tx, tripID string, in Incoming, stored bool) (Admission, error) {
	var has bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM photos WHERE trip_id = $1 AND id = $2)`, tripID, in.Photo.ID).Scan(&has); err != nil {
		return Admission{}, err
	}
	if has {
		return Admission{Result: Present, PhotoID: in.Photo.ID}, nil
	}
	list, err := matches(ctx, tx, tripID, in.Photo.ID, in.Print)
	if err != nil {
		return Admission{}, err
	}
	if !in.Force && len(list) > 0 && list[0].verdict >= match.Same {
		return duplicate(ctx, tx, tripID, in, list[0], stored)
	}
	if !stored {
		return Admission{}, nil
	}
	if _, err := insertPhoto(ctx, tx, tripID, in.Photo); err != nil {
		return Admission{}, err
	}
	if err := savePrint(ctx, tx, tripID, in.Photo.ID, in.Source, in.Print); err != nil {
		return Admission{}, err
	}
	// Added on request: that is an answer, not a question to ask again.
	state := "open"
	if in.Force {
		state = "different"
		// It is no longer a file left out.
		if _, err := tx.Exec(ctx, `DELETE FROM photo_skips WHERE trip_id = $1 AND id = $2`,
			tripID, SkipID(in.Source, in.DriveID, in.Print.SHA256)); err != nil {
			return Admission{}, err
		}
	}
	for i, f := range list {
		if !in.Force && i == maxSuggestions {
			break
		}
		if err := pair(ctx, tx, tripID, in.Photo.ID, f.id, state); err != nil {
			return Admission{}, err
		}
	}
	return Admission{Result: Added, PhotoID: in.Photo.ID}, nil
}

// duplicate handles a photo the trip already has as f.
func duplicate(ctx context.Context, tx pgx.Tx, tripID string, in Incoming, f found, stored bool) (Admission, error) {
	var old Photo
	var chosen bool
	err := tx.QueryRow(ctx, `SELECT url, thumb_url, taken_at, lat, lng, coalesce(day::text, ''), coalesce(moment_id, ''), day_chosen
		FROM photos WHERE trip_id = $1 AND id = $2`, tripID, f.id).
		Scan(&old.URL, &old.Thumb, &old.TakenAt, &old.Lat, &old.Lng, &old.Day, &old.MomentID, &chosen)
	if err != nil {
		return Admission{}, err
	}
	out := Admission{Result: Duplicate, PhotoID: f.id, Kind: KindSame}
	if f.verdict == match.Exact {
		out.Kind = KindExact
	}
	// The very same stored file: this upload arriving again.
	if in.Photo.URL != "" && in.Photo.URL == old.URL {
		out.Result = Present
		return out, nil
	}
	kind := out.Kind
	f.print.TakenAt = old.TakenAt
	in.Print.TakenAt = in.Photo.TakenAt
	if f.verdict == match.Same && match.Better(in.Print, f.print) {
		if !stored {
			return Admission{}, nil
		}
		// The copy being replaced is still known by its file.
		if _, err := tx.Exec(ctx, `INSERT INTO photo_aliases (trip_id, photo_id, sha256, md5)
			SELECT trip_id, photo_id, sha256, md5 FROM photo_prints WHERE trip_id = $1 AND photo_id = $2 AND (sha256 <> '' OR md5 <> '')
			ON CONFLICT DO NOTHING`, tripID, f.id); err != nil {
			return Admission{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE photos SET url = $3, thumb_url = $4 WHERE trip_id = $1 AND id = $2`,
			tripID, f.id, in.Photo.URL, in.Photo.Thumb); err != nil {
			return Admission{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE trips SET cover_url = $3 WHERE id = $1 AND cover_url = $2`, tripID, old.URL, in.Photo.URL); err != nil {
			return Admission{}, err
		}
		if err := savePrint(ctx, tx, tripID, f.id, in.Source, in.Print); err != nil {
			return Admission{}, err
		}
		out.Result, kind = Replaced, Replaced
		out.Old = []string{old.URL, old.Thumb}
	}
	// Only a picture known to be the same lends its date and place.
	if err := fill(ctx, tx, tripID, f.id, old, chosen, in.Photo); err != nil {
		return Admission{}, err
	}
	return out, record(ctx, tx, tripID, in, f.id, kind)
}

// fill gives a photo the date and position it lacks. A day it has, or that the
// user took away, stays as it is.
func fill(ctx context.Context, tx pgx.Tx, tripID, id string, old Photo, chosen bool, from Photo) error {
	if old.TakenAt == nil && from.TakenAt != nil {
		day := from.TakenAt.Format(DateLayout)
		if old.Day == "" && !chosen && old.MomentID == "" {
			if err := addDay(ctx, tx, tripID, day); err != nil {
				return err
			}
		} else {
			day = old.Day
		}
		if _, err := tx.Exec(ctx, `UPDATE photos SET taken_at = $3, day = NULLIF($4::text, '')::date WHERE trip_id = $1 AND id = $2`,
			tripID, id, from.TakenAt, day); err != nil {
			return err
		}
	}
	if old.Lat == nil && from.Lat != nil && from.Lng != nil {
		if _, err := tx.Exec(ctx, `UPDATE photos SET lat = $3, lng = $4 WHERE trip_id = $1 AND id = $2`, tripID, id, from.Lat, from.Lng); err != nil {
			return err
		}
	}
	return nil
}

// SkipID names the record of a file left out, the same each time it arrives.
func SkipID(source, driveID, sha256 string) string {
	if source == SourceDrive {
		return "d-" + driveID
	}
	if len(sha256) > 32 {
		return sha256[:32]
	}
	return sha256
}

func record(ctx context.Context, tx pgx.Tx, tripID string, in Incoming, photoID, kind string) error {
	id := SkipID(in.Source, in.DriveID, in.Print.SHA256)
	if id == "" {
		id = NewID()
	}
	_, err := tx.Exec(ctx, `INSERT INTO photo_skips (trip_id, id, photo_id, kind, source, drive_id, sha256, name,
			width, height, bytes, taken_at, moment_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (trip_id, id) DO UPDATE SET photo_id = $3, kind = $4, name = $8, moment_id = $13, created_at = now()`,
		tripID, id, photoID, kind, in.Source, in.DriveID, in.Print.SHA256, in.Name,
		in.Print.SrcWidth, in.Print.SrcHeight, in.Print.SrcBytes, in.Photo.TakenAt, in.MomentID)
	return err
}

func savePrint(ctx context.Context, tx pgx.Tx, tripID, photoID, source string, p match.Print) error {
	if source == "" {
		source = SourceDevice
	}
	_, err := tx.Exec(ctx, `INSERT INTO photo_prints (trip_id, photo_id, sha256, md5, phash, dhash, thumb, low_detail,
			width, height, bytes, src_width, src_height, src_bytes, source, src_format, sharpness)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		ON CONFLICT (trip_id, photo_id) DO UPDATE SET sha256 = $3, md5 = $4, phash = $5, dhash = $6, thumb = $7,
			low_detail = $8, width = $9, height = $10, bytes = $11, src_width = $12, src_height = $13, src_bytes = $14, source = $15, src_format = $16, sharpness = $17`,
		tripID, photoID, p.SHA256, p.MD5, int64(p.PHash), int64(p.DHash), p.Thumb, p.LowDetail,
		p.Width, p.Height, p.Bytes, p.SrcWidth, p.SrcHeight, p.SrcBytes, source, p.SrcFormat, p.Sharpness)
	return err
}

// pair records that two photos look alike. An answer already given stands.
func pair(ctx context.Context, tx pgx.Tx, tripID, x, y, state string) error {
	_, err := tx.Exec(ctx, `INSERT INTO photo_pairs (trip_id, a, b, state) VALUES ($1, least($2::text, $3::text), greatest($2::text, $3::text), $4)
		ON CONFLICT (trip_id, a, b) DO NOTHING`, tripID, x, y, state)
	return err
}

// Precheck deals with a photo the trip already has, before anything is stored.
// Result "" means it has to be stored and admitted.
func (s *Store) Precheck(ctx context.Context, tripID string, in Incoming) (out Admission, err error) {
	err = s.write(ctx, func(tx pgx.Tx) error {
		if err := lockTrip(ctx, tx, tripID); err != nil {
			return err
		}
		out, err = admit(ctx, tx, tripID, in, false)
		return err
	})
	return out, err
}

// Admit brings a stored photo into a trip, sorted into the day it was taken.
// The trip row is locked, so photos of one trip arrive one at a time.
func (s *Store) Admit(ctx context.Context, tripID string, in Incoming) (out Admission, err error) {
	in.Photo.sortByDate()
	err = s.write(ctx, func(tx pgx.Tx) error {
		if err := lockTrip(ctx, tx, tripID); err != nil {
			return err
		}
		out, err = admit(ctx, tx, tripID, in, true)
		return err
	})
	return out, err
}

func (p *Photo) sortByDate() {
	if p.TakenAt != nil {
		p.Day = p.TakenAt.Format(DateLayout)
	}
}

// UpdateAdmit is Update with photos arriving in the same change: they are
// admitted first, and fn then sees the trip with them in it. Their Day is used
// as given.
func (s *Store) UpdateAdmit(ctx context.Context, id string, in []Incoming, fn func(*Trip, []Admission) error) ([]Admission, error) {
	if !possible(id) {
		return nil, ErrNotFound
	}
	var out []Admission
	err := s.write(ctx, func(tx pgx.Tx) error {
		if err := lockTrip(ctx, tx, id); err != nil {
			return err
		}
		out = out[:0]
		for _, i := range in {
			a, err := admit(ctx, tx, id, i, true)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		t, err := loadTrip(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := fn(&t, out); err != nil {
			return err
		}
		return saveTrip(ctx, tx, t)
	})
	return out, err
}

// Unused returns those of urls that no photo or trip refers to.
func (s *Store) Unused(ctx context.Context, urls []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT u FROM unnest($1::text[]) u WHERE u <> ''
		AND NOT EXISTS (SELECT 1 FROM photos WHERE url = u OR thumb_url = u)
		AND NOT EXISTS (SELECT 1 FROM trips WHERE cover_url = u)`, urls)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Unprinted is an uploaded photo that has not been fingerprinted.
type Unprinted struct {
	TripID, ID, URL string
	TakenAt         *time.Time
	// What Drive said of the original, for a synced photo.
	Drive         bool
	MD5           string
	Width, Height int
	Size          int64
}

// Unprinted lists up to limit of them after (tripID, id). Only uploaded files:
// the sample trips' pictures repeat on purpose.
func (s *Store) Unprinted(ctx context.Context, tripID, id string, limit int) ([]Unprinted, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.trip_id, p.id, p.url, p.taken_at, f.drive_id IS NOT NULL,
			coalesce(f.md5, ''), coalesce(f.width, 0), coalesce(f.height, 0), coalesce(f.size, 0)
		FROM photos p
		LEFT JOIN LATERAL (SELECT drive_id, md5, width, height, size FROM drive_files
			WHERE trip_id = p.trip_id AND photo_id = p.id AND state = 'done' LIMIT 1) f ON true
		WHERE (p.trip_id, p.id) > ($1, $2) AND p.url LIKE '/uploads/%'
			AND NOT EXISTS (SELECT 1 FROM photo_prints r WHERE r.trip_id = p.trip_id AND r.photo_id = p.id)
		ORDER BY p.trip_id, p.id LIMIT $3`, tripID, id, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Unprinted])
}

// Index records the fingerprint of a photo already in the album and suggests
// its look-alikes. Nothing is ever removed or skipped here. A photo that has
// changed or gone, or already has a print, is left alone.
func (s *Store) Index(ctx context.Context, u Unprinted, p match.Print) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		if err := lockTrip(ctx, tx, u.TripID); errors.Is(err, ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		var wanted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM photos WHERE trip_id = $1 AND id = $2 AND url = $3)
			AND NOT EXISTS (SELECT 1 FROM photo_prints WHERE trip_id = $1 AND photo_id = $2)`, u.TripID, u.ID, u.URL).Scan(&wanted); err != nil || !wanted {
			return err
		}
		source := SourceDevice
		if u.Drive {
			source = SourceDrive
		}
		if err := savePrint(ctx, tx, u.TripID, u.ID, source, p); err != nil {
			return err
		}
		list, err := matches(ctx, tx, u.TripID, u.ID, p)
		if err != nil {
			return err
		}
		for _, f := range list[:min(len(list), maxSuggestions)] {
			if err := pair(ctx, tx, u.TripID, u.ID, f.id, "open"); err != nil {
				return err
			}
		}
		return nil
	})
}
