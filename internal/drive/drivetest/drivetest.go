// Package drivetest is a stand-in for Google: its sign-in, token and Drive
// endpoints, as far as the app uses them.
package drivetest

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"travel-album/internal/drive"
)

// Types of Drive items.
const (
	Folder   = "application/vnd.google-apps.folder"
	Shortcut = "application/vnd.google-apps.shortcut"
)

// The client the fake accepts.
const (
	ClientID     = "fake-client"
	ClientSecret = "fake-secret-value"
	Email        = "traveller@example.com"
)

// File is an item in the fake Drive. A folder called "root" is My Drive.
type File struct {
	ID, Name, Mime, Parent string
	Target                 string // of a shortcut
	Time                   string // "2026:05:12 09:30:00"
	Lat, Lng               float64
	Data                   []byte // the original; nil = made up
	Thumb                  []byte // what the thumbnail link serves; nil = made up
	ThumbLink              string // replaces the fake's own link
	NoThumb                bool
	Trashed, Shared        bool
	DriveID                string
	Size                   int64
}

// Google is the fake. Set the knobs with Set.
type Google struct {
	URL string

	mu     sync.Mutex
	files  map[string]*File
	order  []string
	Drives map[string]string // shared drives, ID to name

	// Knobs.
	APIDisabled bool
	Deny        bool   // the user refuses consent
	Scope       string // granted; "" = what was asked
	NoRefresh   bool
	Revoked     bool
	PageSize    int                   // at most this many per page
	Limit       int                   // the next Limit Drive requests are rate limited
	Fail        func(path string) int // a status to answer with, or 0
	Before      func(r *http.Request) // runs first, without the lock
	// MaxSide bounds the long side of thumbnails; 0 = as asked. Small ones
	// keep tests that do not look at sizes quick, above all with -race.
	MaxSide int

	// Seen.
	AuthQuery  url.Values
	Queries    []string // files.list q
	Requests   map[string]int
	Revocation []string

	challenges map[string]string
	redirects  map[string]string
	images     sync.Map
}

// New starts a fake that stops when the test ends.
func New(t testing.TB) *Google {
	g := NewUnstarted()
	s := httptest.NewServer(g)
	t.Cleanup(s.Close)
	g.URL = s.URL
	return g
}

// NewUnstarted is a fake to be served by the caller, who sets URL.
func NewUnstarted() *Google {
	return &Google{files: map[string]*File{}, Drives: map[string]string{}, Requests: map[string]int{},
		challenges: map[string]string{}, redirects: map[string]string{}}
}

// Endpoints points the app at the fake. Only the fake is trusted with tokens.
func (g *Google) Endpoints() drive.Endpoints {
	host := strings.TrimPrefix(g.URL, "http://")
	return drive.Endpoints{
		Auth: g.URL + "/auth", Token: g.URL + "/token", Revoke: g.URL + "/revoke", API: g.URL + "/drive/v3",
		Trusted: func(u *url.URL) bool { return u.Scheme == "http" && u.Host == host },
	}
}

// Set changes knobs safely.
func (g *Google) Set(fn func()) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fn()
}

// Add puts items in the Drive, replacing any with the same ID.
func (g *Google) Add(files ...File) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, f := range files {
		if f.Parent == "" && !f.Shared && f.ID != "root" && f.DriveID != f.ID {
			f.Parent = "root"
		}
		if g.files[f.ID] == nil {
			g.order = append(g.order, f.ID)
		}
		g.files[f.ID] = &f
	}
}

// Remove deletes an item.
func (g *Google) Remove(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.files, id)
	g.order = slices.DeleteFunc(g.order, func(x string) bool { return x == id })
}

// Count is the number of requests to paths with this prefix.
func (g *Google) Count(prefix string) (n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for p, c := range g.Requests {
		if strings.HasPrefix(p, prefix) {
			n += c
		}
	}
	return n
}

// JPEG is a plain picture of the given size; shade tells pictures apart.
func JPEG(w, h, shade int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	palette := []color.RGBA{{40, 110, 160, 255}, {220, 150, 40, 255}, {70, 130, 90, 255}, {190, 80, 60, 255}, {110, 90, 160, 255}, {60, 60, 80, 255}}
	c := palette[shade%len(palette)]
	for y := range h {
		for x := range w {
			i := img.PixOffset(x, y)
			v := color.RGBA{c.R, c.G, c.B, 255}
			if y > h*2/3+(x%(w/3+1))*h/(w+1)/3 { // a hill
				v = color.RGBA{c.R / 2, c.G / 2, c.B / 2, 255}
			} else if (x-w*3/4)*(x-w*3/4)+(y-h/4)*(y-h/4) < h*h/90 { // a sun
				v = color.RGBA{250, 225, 130, 255}
			}
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v.R, v.G, v.B, 255
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: 75})
	return b.Bytes()
}

func (g *Google) picture(id string, long int) []byte {
	if g.MaxSide > 0 { // the caller holds g.mu
		long = min(long, g.MaxSide)
	}
	shade := 0
	for _, r := range id {
		shade += int(r)
	}
	w, h := long, long*3/4
	key := fmt.Sprint(w, shade%6)
	if b, ok := g.images.Load(key); ok {
		return b.([]byte)
	}
	b := JPEG(w, h, shade%6)
	g.images.Store(key, b)
	return b
}

func fail(w http.ResponseWriter, status int, reason string, details ...any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
		"code": status, "errors": []any{map[string]string{"reason": reason}}, "details": details}})
}

// ServeHTTP answers as Google would.
func (g *Google) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	before := g.Before
	g.mu.Unlock()
	if before != nil {
		before(r)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	path := r.URL.Path
	g.Requests[path]++
	switch {
	case path == "/auth":
		g.auth(w, r)
	case path == "/token":
		g.token(w, r)
	case path == "/revoke":
		g.Revocation = append(g.Revocation, r.PostFormValue("token"))
		g.Revoked = true
	case r.Header.Get("Authorization") != "Bearer fake-access" || g.Revoked:
		fail(w, 401, "authError")
	case g.APIDisabled:
		fail(w, 403, "accessNotConfigured", map[string]any{"reason": "SERVICE_DISABLED",
			"metadata": map[string]string{"activationUrl": "https://console.developers.google.com/apis/api/drive.googleapis.com/overview?project=1"}})
	case g.Limit > 0:
		g.Limit--
		if g.Limit%2 == 0 {
			fail(w, 429, "rateLimitExceeded")
		} else {
			fail(w, 403, "userRateLimitExceeded")
		}
	case g.Fail != nil && g.Fail(path) != 0:
		fail(w, g.Fail(path), "backendError")
	case path == "/drive/v3/about":
		json.NewEncoder(w).Encode(map[string]any{"user": map[string]string{"emailAddress": Email}})
	case path == "/drive/v3/files":
		g.list(w, r)
	case path == "/drive/v3/drives":
		var out []map[string]string
		for id, name := range g.Drives {
			out = append(out, map[string]string{"id": id, "name": name})
		}
		json.NewEncoder(w).Encode(map[string]any{"drives": out})
	case strings.HasPrefix(path, "/drive/v3/drives/"):
		json.NewEncoder(w).Encode(map[string]string{"name": g.Drives[strings.TrimPrefix(path, "/drive/v3/drives/")]})
	case strings.HasPrefix(path, "/drive/v3/files/"):
		f := g.files[strings.TrimPrefix(path, "/drive/v3/files/")]
		if path == "/drive/v3/files/root" && f == nil {
			f = &File{ID: "root", Name: "My Drive", Mime: Folder}
		}
		switch {
		case f == nil:
			fail(w, 404, "notFound")
		case r.URL.Query().Get("alt") == "media":
			if f.Data != nil {
				w.Write(f.Data)
			} else {
				w.Write(g.picture(f.ID, 1600))
			}
		default:
			json.NewEncoder(w).Encode(g.meta(f))
		}
	case strings.HasPrefix(path, "/thumb/"):
		id, size, _ := strings.Cut(strings.TrimPrefix(path, "/thumb/"), "=s")
		f, long := g.files[id], 220
		if n, err := strconv.Atoi(size); err == nil {
			long = n
		}
		switch {
		case f == nil || f.NoThumb:
			fail(w, 404, "notFound")
		case f.Thumb != nil:
			w.Write(f.Thumb)
		default:
			w.Write(g.picture(f.ID, long))
		}
	default:
		fail(w, 404, "notFound")
	}
}

func (g *Google) auth(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	g.AuthQuery = q
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("client_id") != ClientID || q.Get("code_challenge_method") != "S256" {
		fail(w, 400, "invalid_request")
		return
	}
	v := url.Values{"state": {q.Get("state")}}
	if g.Deny {
		v.Set("error", "access_denied")
	} else {
		code := fmt.Sprintf("code-%d", len(g.challenges))
		g.challenges[code], g.redirects[code] = q.Get("code_challenge"), q.Get("redirect_uri")
		v.Set("code", code)
	}
	back.RawQuery = v.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (g *Google) token(w http.ResponseWriter, r *http.Request) {
	refuse := func(code string) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	if r.PostFormValue("client_id") != ClientID || r.PostFormValue("client_secret") != ClientSecret {
		refuse("invalid_client")
		return
	}
	scope := g.Scope
	if scope == "" {
		scope = drive.Scope
	}
	out := map[string]any{"access_token": "fake-access", "expires_in": 3600, "scope": scope}
	switch r.PostFormValue("grant_type") {
	case "authorization_code":
		code := r.PostFormValue("code")
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if g.challenges[code] == "" || g.challenges[code] != base64.RawURLEncoding.EncodeToString(sum[:]) ||
			g.redirects[code] != r.PostFormValue("redirect_uri") {
			refuse("invalid_grant")
			return
		}
		delete(g.challenges, code)
		g.Revoked = false
		if !g.NoRefresh {
			out["refresh_token"] = "fake-refresh-token"
		}
	case "refresh_token":
		if g.Revoked || r.PostFormValue("refresh_token") != "fake-refresh-token" {
			refuse("invalid_grant")
			return
		}
	}
	json.NewEncoder(w).Encode(out)
}

func (g *Google) meta(f *File) map[string]any {
	size := f.Size
	if size == 0 {
		size = int64(max(len(f.Data), 1000))
	}
	m := map[string]any{"id": f.ID, "name": f.Name, "mimeType": f.Mime, "trashed": f.Trashed}
	if f.Parent != "" {
		m["parents"] = []string{f.Parent}
	}
	if f.DriveID != "" {
		m["driveId"] = f.DriveID
	}
	switch {
	case f.Mime == Shortcut:
		target := map[string]string{"targetId": f.Target}
		if t := g.files[f.Target]; t != nil {
			target["targetMimeType"] = t.Mime
		}
		m["shortcutDetails"] = target
	case f.Mime != Folder:
		m["size"] = strconv.FormatInt(size, 10)
		m["md5Checksum"] = "md5-" + f.ID
		meta := map[string]any{"width": 4032, "height": 3024}
		if f.Time != "" {
			meta["time"] = f.Time
		}
		if f.Lat != 0 || f.Lng != 0 {
			meta["location"] = map[string]float64{"latitude": f.Lat, "longitude": f.Lng}
		}
		if strings.HasPrefix(f.Mime, "image/") {
			m["imageMediaMetadata"] = meta
			if f.ThumbLink != "" {
				m["thumbnailLink"] = f.ThumbLink
			} else if !f.NoThumb {
				m["thumbnailLink"] = g.URL + "/thumb/" + f.ID + "=s220"
			}
		}
	}
	return m
}

var (
	inParents = regexp.MustCompile(`^'((?:\\.|[^'\\])*)' in parents`)
	contains  = regexp.MustCompile(`^name contains '((?:\\.|[^'\\])*)' and `)
)

func unquote(s string) string { return strings.NewReplacer(`\\`, `\`, `\'`, `'`).Replace(s) }

func (g *Google) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	q := query.Get("q")
	g.Queries = append(g.Queries, q)
	var match func(*File) bool
	if m := inParents.FindStringSubmatch(q); m != nil {
		parent := unquote(m[1])
		match = func(f *File) bool { return f.Parent == parent }
	} else if m := contains.FindStringSubmatch(q); m != nil {
		name := strings.ToLower(unquote(m[1]))
		match = func(f *File) bool { return strings.Contains(strings.ToLower(f.Name), name) }
	} else if strings.HasPrefix(q, "sharedWithMe") {
		match = func(f *File) bool { return f.Shared }
	} else {
		fail(w, 400, "invalid")
		return
	}
	foldersOnly := strings.Contains(q, "mimeType =")
	var all []*File
	for _, id := range g.order {
		f := g.files[id]
		if match(f) && !f.Trashed && (!foldersOnly || f.Mime == Folder || f.Mime == Shortcut) {
			all = append(all, f)
		}
	}
	size, _ := strconv.Atoi(query.Get("pageSize"))
	if g.PageSize > 0 {
		size = min(size, g.PageSize)
	}
	start, _ := strconv.Atoi(query.Get("pageToken"))
	out := map[string]any{}
	files := []any{}
	for i := start; i < len(all) && i < start+size; i++ {
		files = append(files, g.meta(all[i]))
	}
	out["files"] = files
	if start+size < len(all) {
		out["nextPageToken"] = strconv.Itoa(start + size)
	}
	json.NewEncoder(w).Encode(out)
}
