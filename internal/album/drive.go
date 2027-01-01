package album

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrLeaseLost means this process no longer owns the sync of a trip: it was
// unlinked, linked elsewhere or taken over.
var ErrLeaseLost = errors.New("sync lease lost")

// Account problems that stop or explain syncing.
const (
	ProblemReconnect   = "reconnect"
	ProblemAPIDisabled = "api_disabled"
)

// DriveAccount is the connected Google account.
type DriveAccount struct {
	Email       string
	Token       []byte // encrypted refresh token
	Problem     string
	ProblemURL  string
	ConnectedAt time.Time
}

// DriveAccount returns the connected account, or ErrNotFound.
func (s *Store) DriveAccount(ctx context.Context) (a DriveAccount, err error) {
	err = s.pool.QueryRow(ctx, `SELECT email, token, problem, problem_url, connected_at FROM drive_account`).
		Scan(&a.Email, &a.Token, &a.Problem, &a.ProblemURL, &a.ConnectedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return a, err
}

// SaveDriveAccount stores a new connection, replacing any earlier one, and
// queues every linked trip.
func (s *Store) SaveDriveAccount(ctx context.Context, email string, token []byte) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO drive_account (id, email, token) VALUES (1, $1, $2)
			ON CONFLICT (id) DO UPDATE SET email = $1, token = $2, problem = '', problem_url = '', connected_at = now()`, email, token); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE drive_links SET status = 'queued', requested_at = now(), error = '' WHERE status <> 'running'`)
		return err
	})
}

// SetDriveEmail records who the connection belongs to.
func (s *Store) SetDriveEmail(ctx context.Context, email string) error {
	_, err := s.pool.Exec(ctx, `UPDATE drive_account SET email = $1`, email)
	return err
}

// SetDriveProblem records or, with "", clears what is wrong with the connection.
// token must still be the stored one, so that a run that began before a
// reconnection cannot mark the new connection broken.
func (s *Store) SetDriveProblem(ctx context.Context, token []byte, problem, url string) error {
	_, err := s.pool.Exec(ctx, `UPDATE drive_account SET problem = $2, problem_url = $3 WHERE token = $1`, token, problem, url)
	return err
}

// DeleteDriveAccount forgets the connection. Links and synced photos stay.
func (s *Store) DeleteDriveAccount(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM drive_account`)
	return err
}

// DriveLink is a trip's folder and the state of its latest run.
type DriveLink struct {
	TripID, TripName                     string
	FolderID, FolderName, ResourceKey    string
	Status                               string // queued, running, done or error
	RunStarted, RunFinished, LastSuccess *time.Time
	Listed                               bool // Found and the other counts are complete
	Found, Present, Added, Failed        int
	Skips                                map[string]int // files not added, by reason
	Error                                string
}

const linkColumns = `l.trip_id, t.name, l.folder_id, l.folder_name, l.resource_key, l.status, l.run_started,
	l.run_finished, l.last_success, l.listed, l.found, l.present, l.added, l.skips, l.failed, l.error`

func scanLink(row pgx.CollectableRow) (l DriveLink, err error) {
	err = row.Scan(&l.TripID, &l.TripName, &l.FolderID, &l.FolderName, &l.ResourceKey, &l.Status, &l.RunStarted,
		&l.RunFinished, &l.LastSuccess, &l.Listed, &l.Found, &l.Present, &l.Added, &l.Skips, &l.Failed, &l.Error)
	return l, err
}

// DriveLinks returns every linked trip.
func (s *Store) DriveLinks(ctx context.Context) ([]DriveLink, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+linkColumns+` FROM drive_links l JOIN trips t ON t.id = l.trip_id ORDER BY t.seq`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanLink)
}

// DriveLink returns a trip's folder, or ErrNotFound if it has none.
func (s *Store) DriveLink(ctx context.Context, tripID string) (DriveLink, error) {
	if !possible(tripID) {
		return DriveLink{}, ErrNotFound
	}
	rows, err := s.pool.Query(ctx, `SELECT `+linkColumns+` FROM drive_links l JOIN trips t ON t.id = l.trip_id WHERE l.trip_id = $1`, tripID)
	if err != nil {
		return DriveLink{}, err
	}
	l, err := pgx.CollectExactlyOneRow(rows, scanLink)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return l, err
}

// LinkDrive links a trip to a folder, replacing any earlier link, and queues it.
// A run of the earlier folder loses its lease.
func (s *Store) LinkDrive(ctx context.Context, tripID, folderID, folderName, resourceKey string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO drive_links (trip_id, folder_id, folder_name, resource_key) VALUES ($1, $2, $3, $4)
		ON CONFLICT (trip_id) DO UPDATE SET folder_id = $2, folder_name = $3, resource_key = $4, linked_at = now(),
			status = 'queued', requested_at = now(), lease_owner = '', lease_until = NULL, run_started = NULL,
			run_finished = NULL, last_success = NULL, listed = false, found = 0, present = 0, added = 0,
			skips = '{}', failed = 0, error = ''`, tripID, folderID, folderName, resourceKey)
	return err
}

// UnlinkDrive forgets a trip's folder. Its photos stay.
func (s *Store) UnlinkDrive(ctx context.Context, tripID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM drive_links WHERE trip_id = $1`, tripID)
	return err
}

// QueueDrive asks for a run. If one is under way, another follows it.
func (s *Store) QueueDrive(ctx context.Context, tripID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE drive_links SET requested_at = clock_timestamp(),
		status = CASE WHEN status = 'running' THEN status ELSE 'queued' END WHERE trip_id = $1`, tripID)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}

// DueDrive lists trips that need a run: queued, interrupted, or last run longer
// ago than every.
func (s *Store) DueDrive(ctx context.Context, every time.Duration) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT trip_id FROM drive_links
		WHERE (lease_until IS NULL OR lease_until < clock_timestamp())
		AND (status IN ('queued', 'running') OR run_finished IS NULL
			OR run_finished < clock_timestamp() - make_interval(secs => $1))
		ORDER BY requested_at`, every.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ClaimDrive takes the lease of a trip and starts a run. It returns ErrLeaseLost
// if another process holds it.
func (s *Store) ClaimDrive(ctx context.Context, tripID, owner string, lease time.Duration) (DriveLink, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE drive_links SET lease_owner = $2,
			lease_until = clock_timestamp() + make_interval(secs => $3), status = 'running',
			run_started = clock_timestamp(), listed = false, error = ''
		WHERE trip_id = $1 AND (lease_until IS NULL OR lease_until < clock_timestamp())`, tripID, owner, lease.Seconds())
	if err != nil {
		return DriveLink{}, err
	}
	if tag.RowsAffected() == 0 {
		return DriveLink{}, ErrLeaseLost
	}
	return s.DriveLink(ctx, tripID)
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// leased runs a statement that returns a row only while the lease is held.
func leased(ctx context.Context, q rowQuerier, sql string, args ...any) error {
	var one int
	err := q.QueryRow(ctx, sql, args...).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaseLost
	}
	return err
}

// RenewDrive extends a held lease.
func (s *Store) RenewDrive(ctx context.Context, tripID, owner string, lease time.Duration) error {
	return leased(ctx, s.pool, `UPDATE drive_links SET lease_until = clock_timestamp() + make_interval(secs => $3)
		WHERE trip_id = $1 AND lease_owner = $2 RETURNING 1`, tripID, owner, lease.Seconds())
}

// ListedDrive records what a run found.
func (s *Store) ListedDrive(ctx context.Context, tripID, owner string, found, present int, skips map[string]int) error {
	if skips == nil {
		skips = map[string]int{}
	}
	return leased(ctx, s.pool, `UPDATE drive_links SET listed = true, found = $3, present = $4, skips = $5, added = 0, failed = 0
		WHERE trip_id = $1 AND lease_owner = $2 RETURNING 1`, tripID, owner, found, present, skips)
}

// FinishDrive ends a run and gives up the lease. problem is "" for success.
func (s *Store) FinishDrive(ctx context.Context, tripID, owner, problem string) error {
	return leased(ctx, s.pool, `UPDATE drive_links SET lease_owner = '', lease_until = NULL,
			run_finished = clock_timestamp(), error = $3,
			last_success = CASE WHEN $3 = '' THEN clock_timestamp() ELSE last_success END,
			status = CASE WHEN $3 <> '' THEN 'error' WHEN requested_at > run_started THEN 'queued' ELSE 'done' END
		WHERE trip_id = $1 AND lease_owner = $2 RETURNING 1`, tripID, owner, problem)
}

// ReleaseDrive gives up an unfinished run so that it resumes at once.
func (s *Store) ReleaseDrive(ctx context.Context, tripID, owner string) error {
	_, err := s.pool.Exec(ctx, `UPDATE drive_links SET lease_owner = '', lease_until = NULL, status = 'queued'
		WHERE trip_id = $1 AND lease_owner = $2`, tripID, owner)
	return err
}

// DriveSeen returns the Drive IDs a trip need not fetch again: "" for one that
// was added, otherwise why it was skipped.
func (s *Store) DriveSeen(ctx context.Context, tripID string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT drive_id, skip_reason FROM drive_files WHERE trip_id = $1 AND state IN ('done', 'skipped')`, tripID)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var id, reason string
	_, err = pgx.ForEachRow(rows, []any{&id, &reason}, func() error { out[id] = reason; return nil })
	return out, err
}

// DriveFileInfo is what Drive's listing says about an original.
type DriveFileInfo struct {
	DriveID, Name string
	Size          int64
	Width, Height int
	MD5           string
}

// DriveFile is what is recorded about one Drive file before it is stored.
type DriveFile struct {
	ObjectBase, ThumbBase string
	Done                  bool // added or skipped already
}

const insertDriveFile = `INSERT INTO drive_files AS f (trip_id, drive_id, name, size, width, height, md5, object_base, thumb_base, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, clock_timestamp())
	ON CONFLICT (trip_id, drive_id) DO UPDATE SET name = $3, size = $4, width = $5, height = $6, md5 = $7, updated_at = clock_timestamp()`

func insertArgs(tripID string, i DriveFileInfo) []any {
	return []any{tripID, i.DriveID, i.Name, i.Size, i.Width, i.Height, i.MD5, NewID(), NewID()}
}

// StartDriveFile records a file that is about to be stored, and returns the
// object names to use: the same ones every time.
func (s *Store) StartDriveFile(ctx context.Context, tripID string, i DriveFileInfo) (f DriveFile, err error) {
	err = s.pool.QueryRow(ctx, insertDriveFile+` RETURNING object_base, thumb_base, state IN ('done', 'skipped')`, insertArgs(tripID, i)...).
		Scan(&f.ObjectBase, &f.ThumbBase, &f.Done)
	return f, err
}

// FailDriveFile records why a file could not be added and counts it in the run.
func (s *Store) FailDriveFile(ctx context.Context, tripID, owner string, i DriveFileInfo, reason string) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		if err := leased(ctx, tx, `UPDATE drive_links SET failed = failed + 1
			WHERE trip_id = $1 AND lease_owner = $2 RETURNING 1`, tripID, owner); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, insertDriveFile, insertArgs(tripID, i)...); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE drive_files SET state = 'failed', error = $3, attempts = attempts + 1
			WHERE trip_id = $1 AND drive_id = $2 AND state <> 'done'`, tripID, i.DriveID, reason)
		return err
	})
}

// DriveFailure is a file that could not be added.
type DriveFailure struct{ Name, Error string }

// DriveFailures returns up to limit of the files that failed since a time.
func (s *Store) DriveFailures(ctx context.Context, tripID string, since time.Time, limit int) ([]DriveFailure, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, error FROM drive_files WHERE trip_id = $1 AND state = 'failed'
		AND updated_at >= $2 ORDER BY name LIMIT $3`, tripID, since, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[DriveFailure])
}

// AddDrivePhoto admits one synced photo. The file is marked done or skipped in
// the same transaction, so it is dealt with once. With stored false, only a
// photo that need not be stored is dealt with (see Precheck). It returns
// ErrLeaseLost if the run no longer owns the trip.
func (s *Store) AddDrivePhoto(ctx context.Context, tripID, owner, driveID string, in Incoming, stored bool) (out Admission, err error) {
	in.Photo.sortByDate()
	err = s.write(ctx, func(tx pgx.Tx) error {
		// The trip row first, as Update does.
		if err := lockTrip(ctx, tx, tripID); err != nil {
			return err
		}
		if err := leased(ctx, tx, `SELECT 1 FROM drive_links WHERE trip_id = $1 AND lease_owner = $2 FOR UPDATE`, tripID, owner); err != nil {
			return err
		}
		var state string
		err := tx.QueryRow(ctx, `SELECT state, allow_duplicate FROM drive_files WHERE trip_id = $1 AND drive_id = $2 FOR UPDATE`,
			tripID, driveID).Scan(&state, &in.Force)
		if err != nil {
			return err
		}
		if state == "done" {
			out = Admission{Result: Present}
			return nil
		}
		if out, err = admit(ctx, tx, tripID, in, stored); err != nil || out.Result == proceed {
			return err
		}
		state, reason, count := "done", "", ""
		switch out.Result {
		case Duplicate:
			state, reason, count = "skipped", SkipDuplicate, SkipDuplicate
		case Replaced:
			count = SkipImproved
		}
		if _, err := tx.Exec(ctx, `UPDATE drive_files SET state = $3, skip_reason = $4, photo_id = $5, error = '', updated_at = clock_timestamp()
			WHERE trip_id = $1 AND drive_id = $2`, tripID, driveID, state, reason, out.PhotoID); err != nil {
			return err
		}
		if count == "" {
			_, err = tx.Exec(ctx, `UPDATE drive_links SET added = added + 1 WHERE trip_id = $1`, tripID)
		} else {
			_, err = tx.Exec(ctx, `UPDATE drive_links SET skips = jsonb_set(skips, ARRAY[$2], to_jsonb(coalesce((skips->>$2)::int, 0) + 1))
				WHERE trip_id = $1`, tripID, count)
		}
		return err
	})
	return out, err
}

// Counts of a run that are about duplicates, beside intake's reasons.
const (
	SkipDuplicate = "duplicate"
	SkipImproved  = "improved" // replaced a poorer copy; counted, not left out
)

// AllowDriveFile asks for a file left out as a duplicate to be fetched and
// added after all. The record of it goes; the permission stays.
func (s *Store) AllowDriveFile(ctx context.Context, tripID, driveID, skipID string) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE drive_files SET state = 'pending', skip_reason = '', allow_duplicate = true, updated_at = clock_timestamp()
			WHERE trip_id = $1 AND drive_id = $2 AND state <> 'done'`, tripID, driveID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `DELETE FROM photo_skips WHERE trip_id = $1 AND id = $2`, tripID, skipID)
		return err
	})
}
