package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"travel-album/internal/album"
	"travel-album/internal/intake"
)

// AddView is GET /trips/{trip}/add. The form posts multipart to Action.
type AddView struct {
	Page
	Trip              TripLinks
	Action            string
	Accept            string
	MaxFiles          int
	MaxFile, MaxTotal int64
	Error             string
	Added             int // after a partly failed upload
	Improved          int
	Failed            []FailedFile
	Skipped           []SkippedFile
	Started           bool   // the trip has a timeline, which new photos join
	ImportURL         string // the import screen, saying what was added
}

// FailedFile is an upload that was not added.
type FailedFile struct {
	Index int    `json:"index"` // in the posted files
	Name  string `json:"name"`
	Error string `json:"error"`
	Retry bool   `json:"retry"` // trying again may help
}

// added is the outcome of an upload, as JSON for the page's script.
type added struct {
	Added    int           `json:"added"`
	Undated  int           `json:"undated"`
	Improved int           `json:"improved"`
	Skipped  []SkippedFile `json:"skipped"`
	Failed   []FailedFile  `json:"failed"`
}

// SkippedFile is an upload left out because the trip has it.
type SkippedFile struct {
	Index int    `json:"index"` // in the posted files
	Name  string `json:"name"`
	Why   string `json:"why"`
	Match string `json:"match"` // a small picture of what it matched
}

func (s *server) addView(t album.Trip) AddView {
	v := AddView{
		Page: s.page("add", "Add photos"), Trip: links(t), Action: tripURL(t.ID) + "/photos",
		Accept: acceptTypes, MaxFiles: maxFiles, MaxFile: maxFile, MaxTotal: maxRequest,
		Started: len(t.Moments) > 0,
	}
	return v
}

func (s *server) addForm(w http.ResponseWriter, r *http.Request, t album.Trip) {
	s.render(w, http.StatusOK, "add", s.addView(t))
}

// importURL is the import screen, reporting an upload.
func importURL(trip string, count, undated, skipped, improved int) string {
	q := url.Values{"added": {strconv.Itoa(count)}, "undated": {strconv.Itoa(undated)}}
	if skipped > 0 {
		q.Set("skipped", strconv.Itoa(skipped))
	}
	if improved > 0 {
		q.Set("improved", strconv.Itoa(improved))
	}
	return tripURL(trip) + "/import?" + q.Encode()
}

// addedNotice words what importURL carries; only numbers are taken from it.
func addedNotice(q url.Values) string {
	count, err := strconv.Atoi(q.Get("added"))
	if err != nil || count < 0 {
		return ""
	}
	undated, _ := strconv.Atoi(q.Get("undated"))
	out := plural(count, "photo") + " added."
	switch {
	case undated == 1:
		out += " 1 has no date: choose its day."
	case undated > 1:
		out += " " + strconv.Itoa(undated) + " have no date: choose their days."
	}
	if more := duplicateNotice(q); more != "" {
		out += " " + more
	}
	return out
}

// duplicateNotice words the counts of duplicates in an address.
func duplicateNotice(q url.Values) string {
	var out []string
	switch n, _ := strconv.Atoi(q.Get("skipped")); {
	case n == 1:
		out = append(out, "1 was skipped as already here.")
	case n > 1:
		out = append(out, strconv.Itoa(n)+" were skipped as already here.")
	}
	switch n, _ := strconv.Atoi(q.Get("improved")); {
	case n == 1:
		out = append(out, "1 replaced a poorer copy.")
	case n > 1:
		out = append(out, strconv.Itoa(n)+" replaced poorer copies.")
	}
	return strings.Join(out, " ")
}

// Review is what waits on the duplicates page.
type Review struct{ Pairs, Skips int }

func (s *server) review(ctx context.Context, trip string) (r Review, err error) {
	r.Pairs, r.Skips, err = s.store.ReviewCounts(ctx, trip)
	return r, err
}

var uploadKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

// addPhotos adds uploaded files to a trip, one at a time, so that one bad file
// or a lost connection leaves the others in place. The page's script sends a
// "key" per file; sending a file again under the same key adds it once. With
// "anyway" set, a file is added even if the trip seems to have it.
func (s *server) addPhotos(w http.ResponseWriter, r *http.Request, t album.Trip) {
	asJSON := r.Header.Get("Accept") == "application/json"
	refuse := func(status int, msg string) {
		if asJSON {
			http.Error(w, msg, status)
			return
		}
		v := s.addView(t)
		v.Error = msg
		s.render(w, status, "add", v)
	}
	cleanup, err := parseForm(w, r)
	defer cleanup()
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		refuse(http.StatusRequestEntityTooLarge, "That is more than 200 MB at once, so nothing was added. Choose fewer photos at a time.")
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	files := formFiles(r, "photos")
	switch {
	case len(files) == 0:
		refuse(http.StatusBadRequest, "Choose at least one photo.")
		return
	case len(files) > maxFiles:
		refuse(http.StatusBadRequest, "That is more than "+strconv.Itoa(maxFiles)+" photos at once, so nothing was added. Choose fewer at a time.")
		return
	}
	keys := r.PostForm["key"]
	force := r.PostForm.Get("anyway") != ""
	out := added{Failed: []FailedFile{}, Skipped: []SkippedFile{}}
	for i, h := range files {
		key := ""
		if i < len(keys) && uploadKey.MatchString(keys[i]) {
			key = keys[i]
		}
		name := strings.ToValidUTF8(h.Filename, "?")
		p, done, reason, retry := s.addUpload(r.Context(), t.ID, key, h, force)
		switch {
		case reason != "":
			out.Failed = append(out.Failed, FailedFile{i, name, reason, retry})
		case done.Result == album.Duplicate:
			skip := SkippedFile{Index: i, Name: name, Why: "The same picture is already here"}
			if done.Kind == album.KindExact {
				skip.Why = "The same file is already here"
			}
			if now, err := s.store.Trip(r.Context(), t.ID); err == nil {
				if m := now.Photo(done.PhotoID); m != nil {
					skip.Match = m.Small()
				}
			}
			out.Skipped = append(out.Skipped, skip)
		case done.Result == album.Replaced:
			out.Improved++
		default:
			out.Added++
			if p.ID != "" && p.TakenAt == nil {
				out.Undated++
			}
		}
	}
	// A trip that has a timeline takes the new photos onto it, once the last
	// batch is in. One that has none is checked first.
	if r.PostFormValue("more") == "" {
		// The photos are saved; if this fails they wait on the import screen.
		if err := s.store.BuildTimeline(context.WithoutCancel(r.Context()), t.ID, true); err != nil {
			log.Print("build timeline: ", err)
		}
	}
	if asJSON {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
		return
	}
	see := importURL(t.ID, out.Added, out.Undated, len(out.Skipped), out.Improved)
	if len(out.Failed) == 0 && len(out.Skipped) == 0 {
		redirect(w, r, see)
		return
	}
	v := s.addView(t)
	v.Added, v.Improved, v.Failed, v.Skipped, v.ImportURL = out.Added, out.Improved, out.Failed, out.Skipped, see
	s.render(w, http.StatusOK, "add", v)
}

// keyed derives a stored name from an upload key, distinct for each trip.
func keyed(trip, key, kind string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(kind + "|" + trip + "|" + key))
	return hex.EncodeToString(sum[:16])
}

// addUpload adds one file. reason is "" unless it failed; p is empty if the
// file had been added before.
func (s *server) addUpload(ctx context.Context, trip, key string, h *multipart.FileHeader, force bool) (p album.Photo, done album.Admission, reason string, retry bool) {
	const again = "It could not be saved; try again"
	id := keyed(trip, key, "photo")
	if id != "" {
		switch has, err := s.store.HasPhoto(ctx, trip, id); {
		case err != nil:
			log.Print(err)
			return p, done, again, true
		case has:
			return p, done, "", false
		}
	}
	if h.Size > maxFile {
		return p, done, "Larger than 25 MB", false
	}
	f, err := h.Open()
	if err != nil {
		log.Print(err)
		return p, done, again, true
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		log.Print(err)
		return p, done, again, true
	}
	in := intake.Image{Data: data, ID: id, Object: id, Thumb: keyed(trip, key, "thumb"), Name: h.Filename, Force: force}
	p, done, err = intake.Add(ctx, s.blobs, in, func(ctx context.Context, a album.Incoming, stored bool) (album.Admission, error) {
		if !stored {
			return s.store.Precheck(ctx, trip, a)
		}
		return s.store.Admit(ctx, trip, a)
	})
	switch {
	case errors.Is(err, intake.ErrNotImage):
		return p, done, "Not a JPEG, PNG, WebP, GIF or HEIC picture", false
	case errors.Is(err, intake.ErrUnreadable):
		log.Print("add photo: ", err)
		return p, done, intake.ErrUnreadable.Error(), false
	case err != nil:
		log.Print("add photo: ", err)
		// With a key the same names are used next time, so nothing is left over.
		if id == "" {
			s.discardPhotos(ctx, []album.Photo{p}, err)
		}
		return p, done, again, true
	}
	// A skipped copy, or the one a better copy replaced.
	if done.Result != album.Added {
		intake.Remove(ctx, s.store, s.blobs, append(done.Old, p.URL, p.Thumb)...)
	}
	return p, done, "", false
}
