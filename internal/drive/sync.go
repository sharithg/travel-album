package drive

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/intake"
	"travel-album/internal/match"
)

// maxFile is the largest picture fetched.
const maxFile = 25 << 20

// screenSize is the long side of the stored copy.
const screenSize = 2560

// SyncTrip runs one sync of a trip now, if no other process is doing so. A run
// cut short by ctx is left to resume.
func (s *Service) SyncTrip(ctx context.Context, tripID string) error {
	owner := s.owner
	link, err := s.store.ClaimDrive(ctx, tripID, owner, s.Lease)
	if err != nil {
		return err
	}
	var token []byte
	if a, err := s.store.DriveAccount(ctx); err == nil {
		token = a.Token
	}

	run, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stopped := make(chan struct{})
	var beat sync.WaitGroup
	beat.Go(func() {
		renewed := time.Now()
		for {
			select {
			case <-stopped:
				return
			case <-run.Done():
				return
			case <-time.After(s.Lease / 3):
			}
			err := s.store.RenewDrive(run, tripID, owner, s.Lease)
			if err == nil {
				renewed = time.Now()
			} else if errors.Is(err, album.ErrLeaseLost) || time.Since(renewed) > s.Lease {
				cancel(album.ErrLeaseLost)
				return
			}
		}
	})
	err = s.sync(run, link, owner)
	// Whatever has arrived, now or in an earlier run, goes onto the timeline.
	if ctx.Err() == nil && !errors.Is(err, album.ErrLeaseLost) && context.Cause(run) == nil {
		if berr := s.store.BuildTimeline(run, tripID, false); err == nil {
			err = berr
		} else if berr != nil {
			log.Print("drive: ", berr)
		}
	}
	close(stopped)
	beat.Wait()

	done := context.WithoutCancel(ctx)
	switch {
	case ctx.Err() != nil:
		return errors.Join(ctx.Err(), s.store.ReleaseDrive(done, tripID, owner))
	case errors.Is(err, album.ErrLeaseLost) || errors.Is(context.Cause(run), album.ErrLeaseLost):
		return album.ErrLeaseLost
	}
	problem := ""
	if err != nil {
		problem = Explain(err)
		s.note(done, token, err)
	} else if err := s.store.SetDriveProblem(done, token, "", ""); err != nil {
		log.Print("drive: ", err)
	}
	if ferr := s.store.FinishDrive(done, tripID, owner, problem); ferr != nil {
		return ferr
	}
	return err
}

// Explain is what the user is told; anything unexpected stays in the log.
func Explain(err error) string {
	var refused *apiError
	var off *APIDisabledError
	switch {
	case errors.As(err, &off):
		return off.Error()
	case errors.As(err, &refused):
		return refused.Error()
	}
	if errors.Is(err, intake.ErrStorage) {
		log.Print("drive: ", err)
	}
	for _, known := range []error{ErrReconnect, ErrNotConnected, ErrNotFolder, errUnreachable, errTooLarge,
		errNoPreview, errBadClient, errUntrusted, intake.ErrNotImage, intake.ErrStorage} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	log.Print("drive: ", err)
	return "Something went wrong; it will be tried again"
}

// fatal errors stop a run; others only affect one file or folder.
func fatal(ctx context.Context, err error) bool {
	var off *APIDisabledError
	return ctx.Err() != nil || errors.Is(err, ErrReconnect) || errors.Is(err, ErrNotConnected) ||
		errors.Is(err, album.ErrLeaseLost) || errors.Is(err, album.ErrNotFound) || errors.As(err, &off)
}

type found struct {
	album.DriveFileInfo
	key   string // resource key
	taken time.Time
}

type broken struct {
	found
	err error
}

type listing struct {
	photos []found
	skips  map[string]int // by reason
	broken []broken
}

var photoTypes = []string{"image/jpeg", "image/png", "image/webp", "image/gif", "image/heic", "image/heif",
	"image/tiff", "image/bmp", "image/avif", "image/x-adobe-dng"}

func info(f File) album.DriveFileInfo {
	return album.DriveFileInfo{
		DriveID: f.ID, Name: strings.ToValidUTF8(strings.ReplaceAll(f.Name, "\x00", ""), "?"),
		Size: f.Size, Width: f.Image.Width, Height: f.Image.Height, MD5: f.MD5,
	}
}

// walk lists the photos of a folder and everything below it.
func (s *Service) walk(ctx context.Context, root Folder) (l listing, err error) {
	type dir struct{ id, name, key string }
	queue := []dir{{root.ID, root.Name, root.ResourceKey}}
	folders, files := map[string]bool{root.ID: true}, map[string]bool{}
	l.skips = map[string]int{}
	folder := func(id, name, key string) {
		if ValidID(id) && !folders[id] { // shortcuts can make loops
			folders[id] = true
			queue = append(queue, dir{id, name, key})
		}
	}
	file := func(f File, mime string) {
		if !ValidID(f.ID) || files[f.ID] {
			return
		}
		files[f.ID] = true
		switch {
		case slices.Contains(photoTypes, mime):
			p := found{DriveFileInfo: info(f), key: f.ResourceKey}
			if taken := takenAt(f.Image.Time); taken != nil {
				p.taken = *taken
			}
			l.photos = append(l.photos, p)
		case strings.HasPrefix(mime, "video/"):
			l.skips[intake.SkipVideo]++
		default:
			l.skips[intake.SkipNotPhoto]++
		}
	}
	for i := 0; i < len(queue); i++ {
		at := queue[i]
		token := ""
		for pages := 0; ; pages++ {
			p, err := s.list(ctx, quote(at.id)+" in parents and trashed = false", token, keys(at.id, at.key), "", "1000")
			if err != nil {
				if i == 0 || fatal(ctx, err) {
					return l, err
				}
				l.broken = append(l.broken, broken{found{DriveFileInfo: album.DriveFileInfo{DriveID: at.id, Name: at.name}}, err})
				break
			}
			for _, f := range p.Files {
				switch f.MimeType {
				case folderType:
					folder(f.ID, f.Name, f.ResourceKey)
				case shortcutType:
					t := f.Shortcut
					switch {
					case t.MimeType == folderType:
						folder(t.ID, f.Name, t.ResourceKey)
					case files[t.ID]:
					case slices.Contains(photoTypes, t.MimeType):
						target, err := s.file(ctx, t.ID, t.ResourceKey)
						if err != nil {
							if fatal(ctx, err) {
								return l, err
							}
							l.broken = append(l.broken, broken{found{DriveFileInfo: info(f)}, err})
						} else if !target.Trashed {
							target.ResourceKey = cmp.Or(target.ResourceKey, t.ResourceKey)
							file(target, target.MimeType)
						}
					default:
						file(File{ID: t.ID}, t.MimeType)
					}
				default:
					file(f, f.MimeType)
				}
			}
			if token = p.Next; token == "" || pages > 10000 {
				break
			}
		}
	}
	return l, nil
}

func (s *Service) sync(ctx context.Context, link album.DriveLink, owner string) error {
	root, _, err := s.Resolve(ctx, link.FolderID, link.ResourceKey)
	if err != nil {
		return err
	}
	// The address may be unknown if the Drive API was off at sign-in.
	if a, err := s.store.DriveAccount(ctx); err == nil && a.Email == "" {
		if err := s.learnAccount(ctx); err != nil && fatal(ctx, err) {
			return err
		}
	}
	l, err := s.walk(ctx, root)
	if err != nil {
		return err
	}
	seen, err := s.store.DriveSeen(ctx, link.TripID)
	if err != nil {
		return err
	}
	var pending []found
	present := 0
	for _, f := range l.photos {
		switch reason, ok := seen[f.DriveID]; {
		case !ok:
			pending = append(pending, f)
		case reason == "":
			present++
		default:
			l.skips[reason]++
		}
	}
	// Oldest first, so the album fills in the order of the trip.
	slices.SortFunc(pending, func(a, b found) int { return cmp.Or(a.taken.Compare(b.taken), strings.Compare(a.Name, b.Name)) })
	if err := s.store.ListedDrive(ctx, link.TripID, owner, len(l.photos), present, l.skips); err != nil {
		return err
	}
	for _, b := range l.broken {
		if err := s.store.FailDriveFile(ctx, link.TripID, owner, b.DriveFileInfo, Explain(b.err)); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	slots := s.slots()
	var wg sync.WaitGroup
	built := time.Now()
	for _, f := range pending {
		if time.Since(built) >= s.BuildEvery {
			// A failure here is left to the build that ends the run.
			if err := s.store.BuildTimeline(ctx, link.TripID, false); err != nil && ctx.Err() == nil {
				log.Print("drive: ", err)
			}
			built = time.Now()
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			err := s.add(ctx, link.TripID, owner, f)
			if err != nil && !fatal(ctx, err) {
				err = s.store.FailDriveFile(ctx, link.TripID, owner, f.DriveFileInfo, Explain(err))
			}
			if err != nil {
				cancel(err)
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

var errNoPreview = errors.New("Drive has no picture of it yet; it will be tried again")

// add copies one photo into the trip.
func (s *Service) add(ctx context.Context, tripID, owner string, f found) error {
	rec, err := s.store.StartDriveFile(ctx, tripID, f.DriveFileInfo)
	if err != nil || rec.Done {
		return err
	}
	// Asked for now, as thumbnail links expire.
	meta, err := s.file(ctx, f.DriveID, f.key)
	if err != nil || meta.Trashed {
		return err
	}
	meta.ResourceKey = cmp.Or(meta.ResourceKey, f.key)
	// A file the trip has already, byte for byte, need not be fetched.
	if meta.MD5 != "" {
		known := album.Incoming{
			Photo: album.Photo{ID: album.NewID(), TakenAt: takenAt(meta.Image.Time), Lat: meta.Image.Location.Lat, Lng: meta.Image.Location.Lng},
			Print: match.Print{MD5: meta.MD5, SrcWidth: meta.Image.Width, SrcHeight: meta.Image.Height, SrcBytes: meta.Size, SrcFormat: format(meta.MimeType)},
			Name:  f.Name, Source: album.SourceDrive, DriveID: f.DriveID,
		}
		if _, _, ok := album.Position(known.Photo.Lat, known.Photo.Lng); !ok {
			known.Photo.Lat, known.Photo.Lng = nil, nil
		}
		out, err := s.store.AddDrivePhoto(ctx, tripID, owner, f.DriveID, known, false)
		if err != nil || out.Result != "" {
			return err
		}
	}
	data, err := s.picture(ctx, meta)
	if err != nil {
		return err
	}
	in := intake.Image{
		Data: data, TakenAt: takenAt(meta.Image.Time),
		Lat: meta.Image.Location.Lat, Lng: meta.Image.Location.Lng,
		Object: rec.ObjectBase, Thumb: rec.ThumbBase,
		Name: f.Name, DriveID: f.DriveID, MD5: meta.MD5,
		SrcWidth: meta.Image.Width, SrcHeight: meta.Image.Height, SrcBytes: meta.Size, Format: format(meta.MimeType),
	}
	if meta.Thumbnail != "" {
		in.Small = func(ctx context.Context) ([]byte, error) { return s.thumbnail(ctx, meta, intake.SmallSize) }
	}
	p, out, err := intake.Add(ctx, s.blobs, in, func(ctx context.Context, a album.Incoming, stored bool) (album.Admission, error) {
		return s.store.AddDrivePhoto(ctx, tripID, owner, f.DriveID, a, stored)
	})
	if err == nil && out.Result != album.Added {
		// A skipped copy, or the one a better copy replaced.
		intake.Remove(ctx, s.store, s.blobs, append(out.Old, p.URL, p.Thumb)...)
	}
	return err
}

var sizeSuffix = regexp.MustCompile(`=s\d+(-c)?$`)

// sized asks for a thumbnail of the given long side.
func sized(link string, size int) string {
	if sizeSuffix.MatchString(link) {
		return sizeSuffix.ReplaceAllString(link, "=s"+strconv.Itoa(size))
	}
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	if q := u.Query(); q.Has("sz") {
		q.Set("sz", "w"+strconv.Itoa(size))
		u.RawQuery = q.Encode()
		return u.String()
	}
	return link + "=s" + strconv.Itoa(size)
}

func (s *Service) thumbnail(ctx context.Context, f File, size int) ([]byte, error) {
	return s.get(ctx, sized(f.Thumbnail, size), keys(f.ID, f.ResourceKey), maxFile)
}

// picture returns the screen-size copy: Drive's own, which also converts HEIC,
// or else the original if it is a kind browsers show.
func (s *Service) picture(ctx context.Context, f File) ([]byte, error) {
	problem := errNoPreview
	if f.Thumbnail != "" {
		b, err := s.thumbnail(ctx, f, screenSize)
		if err == nil && intake.Ext(b) != "" {
			return b, nil
		}
		if err != nil {
			if fatal(ctx, err) {
				return nil, err
			}
			problem = err
		}
	}
	switch f.MimeType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
	default:
		return nil, problem
	}
	if f.Size > maxFile {
		return nil, errTooLarge
	}
	b, err := s.get(ctx, s.cfg.Endpoints.API+"/files/"+f.ID+"?alt=media&supportsAllDrives=true", keys(f.ID, f.ResourceKey), maxFile)
	if err != nil {
		return nil, err
	}
	if intake.Ext(b) == "" {
		return nil, intake.ErrNotImage
	}
	if small, ok := intake.Shrink(b, screenSize); ok {
		return small, nil
	}
	return b, nil
}

// format names a picture's format as image.Decode does.
func format(mimeType string) string { return strings.TrimPrefix(mimeType, "image/") }

// takenAt reads a camera time as local time, as the EXIF reader does.
func takenAt(s string) *time.Time {
	if len(s) < 19 {
		return nil
	}
	for _, layout := range []string{"2006:01:02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s[:19]); err == nil && t.Year() >= 1900 {
			return &t
		}
	}
	return nil
}
