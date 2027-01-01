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
	Failed            []FailedFile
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
	Added   int          `json:"added"`
	Undated int          `json:"undated"`
	Failed  []FailedFile `json:"failed"`
}

func (s *server) addView(t album.Trip) AddView {
	v := AddView{
		Page: s.page("add", "Add photos"), Trip: links(t), Action: tripURL(t.ID) + "/photos",
		Accept: acceptTypes, MaxFiles: maxFiles, MaxFile: maxFile, MaxTotal: maxRequest,
	}
	return v
}

func (s *server) addForm(w http.ResponseWriter, r *http.Request, t album.Trip) {
	s.render(w, http.StatusOK, "add", s.addView(t))
}

// importURL is the import screen, reporting an upload.
func importURL(trip string, count, undated int) string {
	return tripURL(trip) + "/import?" + url.Values{"added": {strconv.Itoa(count)}, "undated": {strconv.Itoa(undated)}}.Encode()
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
	return out
}

var uploadKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

// addPhotos adds uploaded files to a trip, one at a time, so that one bad file
// or a lost connection leaves the others in place. The page's script sends a
// "key" per file; sending a file again under the same key adds it once.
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
	out := added{Failed: []FailedFile{}}
	for i, h := range files {
		key := ""
		if i < len(keys) && uploadKey.MatchString(keys[i]) {
			key = keys[i]
		}
		p, reason, retry := s.addUpload(r.Context(), t.ID, key, h)
		if reason != "" {
			out.Failed = append(out.Failed, FailedFile{i, strings.ToValidUTF8(h.Filename, "?"), reason, retry})
			continue
		}
		out.Added++
		if p.ID != "" && p.TakenAt == nil {
			out.Undated++
		}
	}
	if asJSON {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
		return
	}
	if len(out.Failed) == 0 {
		redirect(w, r, importURL(t.ID, out.Added, out.Undated))
		return
	}
	v := s.addView(t)
	v.Added, v.Failed, v.ImportURL = out.Added, out.Failed, importURL(t.ID, out.Added, out.Undated)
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

// addUpload adds one file. reason is "" on success; p is empty if the file had
// been added before.
func (s *server) addUpload(ctx context.Context, trip, key string, h *multipart.FileHeader) (p album.Photo, reason string, retry bool) {
	const again = "It could not be saved; try again"
	id := keyed(trip, key, "photo")
	if id != "" {
		switch has, err := s.store.HasPhoto(ctx, trip, id); {
		case err != nil:
			log.Print(err)
			return p, again, true
		case has:
			return p, "", false
		}
	}
	if h.Size > maxFile {
		return p, "Larger than 25 MB", false
	}
	f, err := h.Open()
	if err != nil {
		log.Print(err)
		return p, again, true
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		log.Print(err)
		return p, again, true
	}
	p, out, err := intake.Add(ctx, s.blobs, intake.Image{Data: data, ID: id, Object: id, Thumb: keyed(trip, key, "thumb")},
		func(ctx context.Context, p album.Photo) (intake.Outcome, error) {
			_, err := s.store.AddPhoto(ctx, trip, p)
			return intake.Outcome{}, err
		})
	switch {
	case errors.Is(err, intake.ErrNotImage):
		return p, "Not a JPEG, PNG, WebP or GIF picture", false
	case err != nil:
		log.Print("add photo: ", err)
		// With a key the same names are used next time, so nothing is left over.
		if id == "" {
			s.discardPhotos(ctx, []album.Photo{p}, err)
		}
		return p, again, true
	case !out.Added():
		s.removePhotos(ctx, []album.Photo{p})
		return p, out.Skip, false
	}
	return p, "", false
}
