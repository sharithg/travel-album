// Package web serves the album: routes, handlers and view models.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"travel-album/internal/album"
	"travel-album/internal/blob"
)

//go:embed templates static
var assets embed.FS

// pages are the page templates. Each has templates/<name>.html,
// static/css/<name>.css and optionally static/js/<name>.js.
var pages = []string{"trips", "newtrip", "import", "timeline", "places", "moment", "opener", "show", "play", "theme"}

// funcs are available to every template.
var funcs = template.FuncMap{
	// add returns a+b, for 1-based counters.
	"add": func(a, b int) int { return a + b },
	// plural renders a count with its noun: "1 photo", "8 photos".
	"plural": plural,
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

type server struct {
	store  *album.Store
	blobs  blob.Store
	tmpl   map[string]*template.Template
	script map[string]bool
}

// New returns the application handler. Uploaded images are kept in blobs.
func New(store *album.Store, blobs blob.Store) (http.Handler, error) {
	s := &server{
		store:  store,
		blobs:  blobs,
		tmpl:   map[string]*template.Template{},
		script: map[string]bool{},
	}
	// Each page is parsed on its own with base, so block names never collide.
	for _, name := range pages {
		t, err := template.New(name).Funcs(funcs).ParseFS(assets, "templates/base.html", "templates/"+name+".html")
		if err != nil {
			return nil, err
		}
		s.tmpl[name] = t
		_, err = fs.Stat(assets, "static/js/"+name+".js")
		s.script[name] = err == nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /{$}", s.trips)
	mux.HandleFunc("GET /trips/new", s.newTripForm)
	mux.HandleFunc("POST /trips/new", s.createTrip)
	mux.HandleFunc("GET /trips/{trip}", s.withTrip(s.timeline))
	mux.HandleFunc("GET /trips/{trip}/import", s.withTrip(s.importPage))
	mux.HandleFunc("POST /trips/{trip}/import/assign", s.withTrip(s.assign))
	mux.HandleFunc("POST /trips/{trip}/build", s.withTrip(s.build))
	mux.HandleFunc("GET /trips/{trip}/places", s.withTrip(s.places))
	mux.HandleFunc("GET /trips/{trip}/moments/new", s.withTrip(s.newMoment))
	mux.HandleFunc("POST /trips/{trip}/moments", s.withTrip(s.createMoment))
	mux.HandleFunc("GET /trips/{trip}/moments/{moment}/edit", s.withTrip(s.editMoment))
	mux.HandleFunc("POST /trips/{trip}/moments/{moment}", s.withTrip(s.saveMoment))
	mux.HandleFunc("GET /trips/{trip}/open", s.withTrip(s.opener))
	mux.HandleFunc("GET /trips/{trip}/show", s.withTrip(s.slideshow("show")))
	mux.HandleFunc("GET /trips/{trip}/play", s.withTrip(s.slideshow("play")))
	mux.HandleFunc("GET /trips/{trip}/theme", s.withTrip(s.themePage))
	mux.HandleFunc("POST /trips/{trip}/theme", s.withTrip(s.saveTheme))
	mux.HandleFunc("GET /uploads/{name}", s.upload)
	static := http.FileServerFS(assets)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") { // no directory listings
			http.NotFound(w, r)
			return
		}
		static.ServeHTTP(w, r)
	})

	return headers(http.NewCrossOriginProtection().Handler(mux)), nil
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; "+
			"style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; "+
			"img-src 'self' data: blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

// withTrip loads the {trip} path value, answering 404 if unknown.
func (s *server) withTrip(h func(http.ResponseWriter, *http.Request, album.Trip)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, err := s.store.Trip(r.Context(), r.PathValue("trip"))
		if err != nil {
			s.fail(w, err)
			return
		}
		h(w, r, t)
	}
}

// healthz reports whether the database and object storage answer.
func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		log.Print("health check: ", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel = context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.blobs.Check(ctx); err != nil {
		log.Print("health check: ", err)
		http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
		return
	}
	io.WriteString(w, "ok\n")
}

func (s *server) page(name, title string) Page {
	return Page{Title: title, Name: name, Script: s.script[name]}
}

// render executes into a buffer first so a template error never sends half a page.
func (s *server) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl[name].ExecuteTemplate(&buf, "base", data); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// fail maps an error to a response.
func (s *server) fail(w http.ResponseWriter, err error) {
	var bad badRequest
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, album.ErrNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.As(err, &tooBig):
		http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
	case errors.As(err, &bad):
		http.Error(w, bad.Error(), http.StatusBadRequest)
	default:
		log.Print(err)
		http.Error(w, "something went wrong", http.StatusInternalServerError)
	}
}

// badRequest is an error whose message is safe to show.
type badRequest string

func (e badRequest) Error() string { return string(e) }
