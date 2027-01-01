package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"travel-album/internal/album"
)

func dayFormat(date, layout string) string {
	d, err := time.Parse(album.DateLayout, date)
	if err != nil {
		return date
	}
	return d.Format(layout)
}

func validDate(s string) bool {
	d, err := time.Parse(album.DateLayout, s)
	return err == nil && d.Year() >= 1900
}

func join(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), ", ")
}

func redirect(w http.ResponseWriter, r *http.Request, to string) {
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func tripURL(id string) string { return "/trips/" + url.PathEscape(id) }

func editURL(trip, moment string) string {
	return tripURL(trip) + "/moments/" + url.PathEscape(moment) + "/edit"
}

func links(t album.Trip) TripLinks {
	u := tripURL(t.ID)
	return TripLinks{
		ID: t.ID, Name: t.Name, DateRange: t.DateRange(), Accent: t.Accent,
		TripsURL: "/", ImportURL: u + "/import", DuplicatesURL: u + "/duplicates", TimelineURL: u, PlacesURL: u + "/places",
		OpenURL: u + "/open", ShowURL: u + "/show", PlayURL: u + "/play", AddMomentURL: u + "/moments/new",
		ThemeURL: u + "/theme", DriveURL: u + "/drive", AddPhotosURL: u + "/add",
	}
}

// ---- trip list and new trip ----

func (s *server) trips(w http.ResponseWriter, r *http.Request) {
	v := TripsView{Page: s.page("trips", "My trips"), NewURL: "/trips/new"}
	all, err := s.store.Trips(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	for i, t := range all {
		c := TripCard{
			ID: t.ID, Name: t.Name, URL: tripURL(t.ID), DateRange: t.DateRange(),
			PhotoCount: t.PhotoCount(), Accent: t.Accent, Featured: i == 0,
		}
		c.Meta = join(c.DateRange, plural(c.PhotoCount, "photo"))
		c.Cover, c.HasCover = t.CoverImage()
		for j, d := range t.Days {
			flex := 0
			if j > 0 {
				flex = max(1, len(t.DayMoments(d.Date)))
			}
			c.Dots = append(c.Dots, TripDot{flex})
		}
		for j := range t.ListDots - len(c.Dots) {
			c.Dots = append(c.Dots, TripDot{min(j+len(t.Days), 1)})
		}
		v.Trips = append(v.Trips, c)
	}
	s.render(w, http.StatusOK, "trips", v)
}

func (s *server) newTripView(name, msg string) NewTripView {
	return NewTripView{
		Page: s.page("newtrip", "New trip"), Action: "/trips/new", BackURL: "/",
		TripName: name, Error: msg, Accept: acceptTypes, MaxFiles: maxFiles, Drive: s.drive.Available(),
	}
}

func (s *server) newTripForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, "newtrip", s.newTripView("", ""))
}

func (s *server) createTrip(w http.ResponseWriter, r *http.Request) {
	cleanup, err := parseForm(w, r)
	defer cleanup()
	if err != nil {
		s.fail(w, err)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || utf8.RuneCountInString(name) > 80 {
		s.render(w, http.StatusBadRequest, "newtrip", s.newTripView(name, "Give the trip a name of up to 80 characters."))
		return
	}
	arriving, err := s.savePhotos(r.Context(), formFiles(r, "photos"), "")
	if bad, ok := err.(badRequest); ok {
		s.render(w, http.StatusBadRequest, "newtrip", s.newTripView(name, bad.Error()))
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	t := album.Trip{Name: name, SortDate: time.Now().Format(album.DateLayout)}
	t, done, err := s.store.CreateAdmit(r.Context(), t, arriving)
	if err != nil {
		s.discardPhotos(r.Context(), urls(arriving), err)
		s.fail(w, err)
		return
	}
	count, undated, skipped, improved := s.tidy(r.Context(), arriving, done)
	if r.PostFormValue("next") == "drive" {
		redirect(w, r, foldersURL(t.ID))
		return
	}
	if skipped+improved > 0 {
		redirect(w, r, importURL(t.ID, count, undated, skipped, improved))
		return
	}
	redirect(w, r, tripURL(t.ID)+"/import")
}

// ---- import ----

var numberWords = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}

func (s *server) importPage(w http.ResponseWriter, r *http.Request, t album.Trip) {
	u := tripURL(t.ID)
	v := ImportView{
		Page: s.page("import", "Check sorted photos"), Trip: links(t),
		Intro:     "We used the date each photo was taken. Move anything that landed in the wrong place.",
		AssignURL: u + "/import/assign", BuildURL: u + "/build",
	}
	v.Notice = addedNotice(r.URL.Query())
	var err error
	if v.Review, err = s.review(r.Context(), t.ID); err != nil {
		s.fail(w, err)
		return
	}
	v.Started = len(t.Moments) > 0
	if v.Started {
		// Trips without moments only hold cover art in the seed data, so this
		// is only asked of one with a timeline.
		waiting := slices.ContainsFunc(t.Photos, func(p album.Photo) bool { return p.Day != "" && p.MomentID == "" })
		v.Intro = "Photos with a date are on the timeline, sorted by when they were taken. Move anything that landed in the wrong place."
		if waiting {
			v.Intro = "Some photos with a date are not on the timeline yet. Check their days, then build the timeline."
		}
	}
	byDay := photosByDay(t)
	for _, p := range byDay[""] {
		v.Undated = append(v.Undated, importPhoto(p))
	}
	if len(v.Undated) > pageSize {
		v.UndatedURL = photosURL(t.ID, "", 1)
	}
	for _, d := range t.Days {
		day := ImportDay{Date: d.Date, Label: dayFormat(d.Date, "Mon 2 January"), City: d.City}
		v.DayOptions = append(v.DayOptions, Option{Value: d.Date, Label: day.Label})
		for _, p := range byDay[d.Date] {
			day.Photos = append(day.Photos, importPhoto(p))
		}
		day.Count = len(day.Photos)
		for _, m := range t.DayMoments(d.Date) {
			day.Count += m.ExtraPhotos
		}
		if day.Count == 0 {
			continue
		}
		for _, p := range day.Photos[:min(3, len(day.Photos))] {
			day.Thumbs = append(day.Thumbs, p.Image)
		}
		// Seed days count more photos than have images: repeat, as drawn.
		for i := 0; len(day.Photos) > 0 && len(day.Thumbs) < min(3, day.Count); i++ {
			img := day.Photos[i%len(day.Photos)].Image
			img.Position = "0 0"
			day.Thumbs = append(day.Thumbs, img)
		}
		day.More = day.Count - len(day.Thumbs)
		day.MoreLabel = "See all photos from " + day.Label
		if len(day.Photos) > pageSize {
			day.ListURL, day.Photos = photosURL(t.ID, d.Date, 1), nil
		}
		v.DatedCount += day.Count
		v.Days = append(v.Days, day)
	}
	v.UndatedCount = len(v.Undated)
	verb := "have"
	if v.UndatedCount == 1 {
		verb = "has"
	}
	v.UndatedHeading = fmt.Sprintf("%s %s no date", plural(v.UndatedCount, "photo"), verb)
	n := strconv.Itoa(len(v.Days))
	if len(v.Days) < len(numberWords) {
		n = numberWords[len(v.Days)]
	}
	dayWord := "days"
	if len(v.Days) == 1 {
		dayWord = "day"
	}
	v.Heading = fmt.Sprintf("%s sorted into %s %s", plural(v.DatedCount, "photo"), n, dayWord)
	s.render(w, http.StatusOK, "import", v)
}

// assign moves photos between days. It accepts "photo" (repeated) with "day" or
// "newday", and per-photo "day_<id>" fields. The day "none" means undated and a
// blank value leaves a photo alone.
func (s *server) assign(w http.ResponseWriter, r *http.Request, t album.Trip) {
	cleanup, err := parseForm(w, r)
	defer cleanup()
	if err != nil {
		s.fail(w, err)
		return
	}
	moves := map[string]string{}
	day := r.PostForm.Get("newday")
	if day == "" {
		day = r.PostForm.Get("day")
	}
	if day != "" {
		for _, id := range r.PostForm["photo"] {
			moves[id] = day
		}
	}
	for key, vals := range r.PostForm {
		if id, ok := strings.CutPrefix(key, "day_"); ok && vals[0] != "" {
			moves[id] = vals[0]
		}
	}
	err = s.store.Update(r.Context(), t.ID, func(t *album.Trip) error {
		dated := false // a photo without a date was given one
		for id, day := range moves {
			if day == "none" {
				day = ""
			} else if !validDate(day) {
				return badRequest("that is not a date")
			}
			p := t.Photo(id)
			if p == nil {
				return badRequest("unknown photo")
			}
			dated = dated || p.Day == "" && day != ""
			t.MovePhoto(id, day)
		}
		// On a trip with a timeline, it goes straight onto it.
		if dated && len(t.Moments) > 0 {
			t.Build()
		}
		return nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	back := tripURL(t.ID) + "/import"
	// The paged list asks to come back to itself.
	if to := r.PostForm.Get("back"); strings.HasPrefix(to, back+"/photos?") {
		back = to
	}
	redirect(w, r, back)
}

func (s *server) build(w http.ResponseWriter, r *http.Request, t album.Trip) {
	err := s.store.Update(r.Context(), t.ID, func(t *album.Trip) error {
		t.Build()
		return nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, tripURL(t.ID))
}

// ---- timeline and places ----

func (s *server) timeline(w http.ResponseWriter, r *http.Request, t album.Trip) {
	v := TimelineView{Page: s.page("timeline", t.Name), Trip: links(t)}
	for _, p := range t.Photos {
		// Trips without moments only hold cover art in the seed data.
		if p.MomentID == "" && (t.ListDots == 0 || strings.HasPrefix(p.URL, "/uploads/")) {
			v.PendingPhotos++
		}
	}
	for _, d := range t.Days {
		day := TimelineDay{Date: d.Date, Heading: join(dayFormat(d.Date, "Mon 2"), d.City)}
		for _, m := range t.DayMoments(d.Date) {
			c := MomentCard{
				ID: m.ID, Time: m.Time, Title: m.Title, Caption: m.Caption, PlaceName: m.Place.Name,
				PhotoCount: t.MomentCount(m), Verdict: m.Verdict.Label(), VerdictKey: m.Verdict, Tip: m.Tip,
				EditURL: editURL(t.ID, m.ID), PlayURL: v.Trip.PlayURL + "?m=" + url.QueryEscape(m.ID),
			}
			c.CountLabel = plural(c.PhotoCount, "photo")
			c.Cover, c.HasCover = t.MomentCover(m)
			day.Items = append(day.Items, c)
		}
		if len(day.Items) > 0 {
			v.Days = append(v.Days, day)
		}
	}
	v.Empty = len(v.Days) == 0
	v.Notice = duplicateNotice(r.URL.Query())
	var err error
	if v.Review, err = s.review(r.Context(), t.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, "timeline", v)
}

func (s *server) places(w http.ResponseWriter, r *http.Request, t album.Trip) {
	v := PlacesView{Page: s.page("places", t.Name+": saved places"), Trip: links(t)}
	filter := album.Category(r.URL.Query().Get("category"))
	if !slices.Contains(album.Categories, filter) {
		filter = ""
	}
	v.Tabs = []Tab{{Label: "All", URL: v.Trip.PlacesURL, Active: filter == ""}}
	for _, c := range album.Categories {
		v.Tabs = append(v.Tabs, Tab{Label: string(c), URL: v.Trip.PlacesURL + "?category=" + string(c), Active: filter == c})
	}
	counts := map[string]int{}
	for _, m := range t.OrderedMoments() {
		if m.Verdict == album.VerdictNone {
			continue
		}
		if m.Map != nil {
			counts[m.Map.Cluster]++
		}
		if filter != "" && m.Place.Category != filter {
			continue
		}
		name := m.Place.ListName
		if name == "" {
			name = m.Place.Name
		}
		if name == "" {
			name = m.Title
		}
		p := PlaceRow{
			MomentID: m.ID, Name: name, City: m.Place.City, Category: m.Place.Category,
			Verdict: strings.ToLower(m.Verdict.Label()), VerdictKey: m.Verdict, Tip: m.Tip, EditURL: editURL(t.ID, m.ID),
		}
		p.Image, p.HasImage = t.MomentCover(m)
		v.Places = append(v.Places, p)
	}
	if t.HasMap() {
		v.HasMap, v.MapRoute = true, t.Map.PlacesRoute
		var said []string
		for _, c := range t.Map.Clusters {
			if n := counts[c.Name]; n > 0 {
				v.Pins = append(v.Pins, Pin{X: c.X, Y: c.Y, Count: n, Label: c.Name, LabelX: c.LabelX, LabelY: c.LabelY, Anchor: c.Anchor})
				said = append(said, fmt.Sprintf("%d in %s", n, c.Name))
			}
		}
		v.MapAria = "Map of saved places: " + strings.Join(said, ", ")
	}
	s.render(w, http.StatusOK, "places", v)
}

// ---- moment editor ----

func formFor(m album.Moment) MomentForm {
	coord := func(f *float64) string {
		if f == nil {
			return ""
		}
		return strconv.FormatFloat(*f, 'f', -1, 64)
	}
	return MomentForm{
		Title: m.Title, Short: m.ShortTitle, Day: m.Day, Time: m.Time, Caption: m.Caption,
		Place: m.Place.Name, City: m.Place.City, Category: string(m.Place.Category),
		Verdict: string(m.Verdict), Tip: m.Tip, Alt: m.Alt, Lat: coord(m.Place.Lat), Lng: coord(m.Place.Lng),
	}
}

// momentView builds the editor; m is nil for a new moment.
func (s *server) momentView(t album.Trip, m *album.Moment, f MomentForm, msg string) MomentView {
	v := MomentView{
		Page: s.page("moment", "Edit moment"), Trip: links(t), Heading: "Edit moment",
		Error: msg, Form: f, Accept: acceptTypes, Near: middle(t),
	}
	v.Map = true
	v.CloseURL = v.Trip.TimelineURL
	for _, d := range t.Days {
		v.DayOptions = append(v.DayOptions, Option{d.Date, dayFormat(d.Date, "Mon 2 January"), d.Date == f.Day})
	}
	for _, c := range album.Categories {
		v.Categories = append(v.Categories, Option{string(c), string(c), f.Category == string(c)})
	}
	for _, x := range album.Verdicts {
		v.Verdicts = append(v.Verdicts, Option{string(x), x.Label(), f.Verdict == string(x)})
	}
	if m == nil {
		v.IsNew, v.Heading, v.Title = true, "New moment", "New moment"
		v.Action = tripURL(t.ID) + "/moments"
		v.PlaceNote = f.City
		return v
	}
	v.Action = tripURL(t.ID) + "/moments/" + url.PathEscape(m.ID)
	cover, _ := t.MomentCover(*m)
	for i, p := range t.MomentPhotos(m.ID) {
		alt := p.Alt
		if alt == "" {
			alt = fmt.Sprintf("Photo %d", i+1)
		}
		img := album.Image{URL: p.URL, Alt: alt, Position: p.ObjectPosition, Thumb: p.Thumb}
		v.Photos = append(v.Photos, EditPhoto{ID: p.ID, Image: img, Cover: p.URL == cover.URL})
	}
	v.ExtraPhotos, v.PhotoCount = m.ExtraPhotos, t.MomentCount(*m)
	v.PlaceNote = m.Place.City
	if m.PlaceFromPhoto {
		v.PlaceNote = join(m.Place.City, "found from the photo")
	}
	// After a rejected change of place, say nothing about the old one.
	moved := f.Place != m.Place.Name || f.City != m.Place.City
	if moved {
		v.PlaceNote = f.City
	}
	if p := m.Map; p != nil && t.HasMap() && !moved {
		v.HasMap = true
		v.Mini = MiniMap{
			ViewBox: fmt.Sprintf("%d %d 118 104", max(0, p.MiniX-39), max(0, p.MiniY-52)),
			PinX:    p.MiniX, PinY: p.MiniY, Aria: p.MiniAria,
			HasRef: p.RefName != "", RefName: p.RefName, RefX: p.RefX, RefY: p.RefY,
			RefLabelX: p.RefX + 7, RefLabelY: p.RefY - 4,
		}
	}
	return v
}

func (s *server) newMoment(w http.ResponseWriter, r *http.Request, t album.Trip) {
	f := MomentForm{Category: string(album.CategorySights)}
	if len(t.Days) > 0 {
		f.Day = t.Days[len(t.Days)-1].Date
	}
	s.render(w, http.StatusOK, "moment", s.momentView(t, nil, f, ""))
}

func (s *server) editMoment(w http.ResponseWriter, r *http.Request, t album.Trip) {
	m := t.Moment(r.PathValue("moment"))
	if m == nil {
		http.NotFound(w, r)
		return
	}
	v := s.momentView(t, m, formFor(*m), "")
	pageMomentPhotos(&v, editURL(t.ID, m.ID), r.URL.Query().Get("photos"))
	s.render(w, http.StatusOK, "moment", v)
}

func (s *server) createMoment(w http.ResponseWriter, r *http.Request, t album.Trip) {
	s.writeMoment(w, r, t, nil)
}

func (s *server) saveMoment(w http.ResponseWriter, r *http.Request, t album.Trip) {
	m := t.Moment(r.PathValue("moment"))
	if m == nil {
		http.NotFound(w, r)
		return
	}
	s.writeMoment(w, r, t, m)
}

// coordinates parses the optional lat/lng pair.
func coordinates(lat, lng string) (*float64, *float64, bool) {
	if lat == "" && lng == "" {
		return nil, nil, true
	}
	a, err1 := strconv.ParseFloat(lat, 64)
	b, err2 := strconv.ParseFloat(lng, 64)
	if err1 != nil || err2 != nil || math.IsNaN(a) || math.IsNaN(b) || math.Abs(a) > 90 || math.Abs(b) > 180 {
		return nil, nil, false
	}
	if a == 0 && b == 0 { // no position, as a camera without a GPS fix writes it
		return nil, nil, true
	}
	return &a, &b, true
}

func validate(f MomentForm) string {
	switch {
	case f.Title == "":
		return "Give the moment a title."
	case !validDate(f.Day):
		return "Choose the day it happened."
	case f.Category != string(album.CategoryFood) && f.Category != string(album.CategorySights):
		return "Choose Food or Sights."
	case f.Verdict != "" && !slices.Contains(album.Verdicts, album.Verdict(f.Verdict)):
		return "Choose one of the three recommendations."
	}
	if _, err := time.Parse(album.TimeLayout, f.Time); f.Time != "" && err != nil {
		return "Write the time like 15:10."
	}
	if _, _, ok := coordinates(f.Lat, f.Lng); !ok {
		return "Latitude and longitude must both be valid numbers."
	}
	for _, v := range []string{f.Title, f.Short, f.Place, f.City, f.Alt} {
		if utf8.RuneCountInString(v) > 200 {
			return "That is too long."
		}
	}
	if utf8.RuneCountInString(f.Caption) > 2000 || utf8.RuneCountInString(f.Tip) > 500 {
		return "That is too long."
	}
	return ""
}

// writeMoment creates (old == nil) or saves a moment. Fields absent from the
// request keep their current values.
func (s *server) writeMoment(w http.ResponseWriter, r *http.Request, t album.Trip, old *album.Moment) {
	cleanup, err := parseForm(w, r)
	defer cleanup()
	if err != nil {
		s.fail(w, err)
		return
	}
	// overlay lays the posted fields over a moment's current values.
	overlay := func(cur *album.Moment) MomentForm {
		f := MomentForm{Category: string(album.CategorySights)}
		if cur != nil {
			f = formFor(*cur)
			if f.Category == "" {
				f.Category = string(album.CategorySights)
			}
		}
		for name, dst := range map[string]*string{
			"title": &f.Title, "short": &f.Short, "day": &f.Day, "time": &f.Time, "caption": &f.Caption,
			"place": &f.Place, "city": &f.City, "category": &f.Category, "verdict": &f.Verdict,
			"tip": &f.Tip, "alt": &f.Alt, "lat": &f.Lat, "lng": &f.Lng, "pin": &f.Pin,
		} {
			if r.PostForm.Has(name) {
				*dst = strings.TrimSpace(r.PostForm.Get(name))
			}
		}
		// "9:20" is accepted and stored as "09:20", so times sort as text.
		if c, err := time.Parse(album.TimeLayout, f.Time); err == nil {
			f.Time = c.Format(album.TimeLayout)
		}
		return f
	}
	f := overlay(old)
	invalid := func(msg string) {
		v := s.momentView(t, old, f, msg)
		if old != nil {
			pageMomentPhotos(&v, editURL(t.ID, old.ID), "")
		}
		s.render(w, http.StatusBadRequest, "moment", v)
	}
	if msg := validate(f); msg != "" {
		invalid(msg)
		return
	}
	id := album.NewID()
	if old != nil {
		id = old.ID
	}
	arriving, err := s.savePhotos(r.Context(), formFiles(r, "photos"), id)
	if bad, ok := err.(badRequest); ok {
		invalid(bad.Error())
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	cover := r.PostForm.Get("cover")
	done, err := s.store.UpdateAdmit(r.Context(), t.ID, arriving, func(t *album.Trip, done []album.Admission) error {
		m := t.Moment(id)
		if m == nil {
			if old != nil {
				return album.ErrNotFound
			}
			t.Moments = append(t.Moments, album.Moment{ID: id})
			m = &t.Moments[len(t.Moments)-1]
		}
		var current *album.Moment
		if old != nil {
			current = m
		}
		f := overlay(current)
		oldAlt := m.Alt
		apply(m, f)
		t.EnsureDay(f.Day)
		// New photos join the moment. So does one the trip already had that
		// was in no moment; one in another moment stays there.
		for _, a := range done {
			if p := t.Photo(a.PhotoID); p != nil && p.MomentID == "" {
				p.Day, p.MomentID = f.Day, id
			}
		}
		for i := range t.Photos {
			if p := &t.Photos[i]; p.MomentID == id {
				p.Day = f.Day
			}
		}
		if p := t.Photo(cover); p != nil && p.MomentID == id {
			if m.CoverID != p.ID {
				m.CoverID, m.Alt, m.ObjectPosition = p.ID, "", ""
				if old != nil && f.Alt != "" && f.Alt != oldAlt {
					m.Alt = f.Alt
				}
			}
		} else if ps := t.MomentPhotos(id); m.CoverID == "" && len(ps) > 0 {
			m.CoverID = ps[0].ID
		}
		return nil
	})
	if err != nil {
		s.discardPhotos(r.Context(), urls(arriving), err)
		s.fail(w, err)
		return
	}
	_, _, skipped, improved := s.tidy(r.Context(), arriving, done)
	if skipped+improved > 0 {
		redirect(w, r, tripURL(t.ID)+"?"+url.Values{"skipped": {strconv.Itoa(skipped)}, "improved": {strconv.Itoa(improved)}}.Encode())
		return
	}
	redirect(w, r, tripURL(t.ID))
}

// apply copies validated form values onto a moment. Changing the place drops
// what described the old one: map pin, coordinates and alternative names.
// Coordinates set in the same save, typed or picked on the map, are kept.
func apply(m *album.Moment, f MomentForm) {
	before := formFor(*m)
	lat, lng, _ := coordinates(f.Lat, f.Lng)
	if f.Place != before.Place || f.City != before.City {
		m.Map, m.PlaceFromPhoto = nil, false
		m.Place.ListName, m.Place.PhoneLabel = "", ""
		if f.Pin == "" && f.Lat == before.Lat && f.Lng == before.Lng {
			lat, lng = nil, nil
		}
	} else if f.Lat != before.Lat || f.Lng != before.Lng {
		m.Map, m.PlaceFromPhoto = nil, false
	}
	if f.Title != m.Title && f.Short == m.ShortTitle {
		f.Short = "" // the old short title described the old title
	}
	m.Title, m.ShortTitle, m.Day, m.Time, m.Caption = f.Title, f.Short, f.Day, f.Time, f.Caption
	m.Place.Name, m.Place.City, m.Place.Category = f.Place, f.City, album.Category(f.Category)
	m.Place.Lat, m.Place.Lng = lat, lng
	m.Verdict, m.Tip, m.Alt = album.Verdict(f.Verdict), f.Tip, f.Alt
}

// ---- TV opener and slideshows ----

func (s *server) opener(w http.ResponseWriter, r *http.Request, t album.Trip) {
	v := OpenerView{Page: s.page("opener", t.Name), Trip: links(t), Theme: themeStyle(t.Theme), Summary: t.Summary}
	v.StartURL = v.Trip.ShowURL
	for _, d := range t.Days {
		moments := t.DayMoments(d.Date)
		day := OpenerDay{Label: dayFormat(d.Date, "Mon 2"), Line: d.Summary}
		if p := t.Photo(d.CoverID); p != nil && p.Day == d.Date {
			day.Image, day.HasImage = album.Image{URL: p.URL, Alt: d.CoverAlt, Position: d.CoverPosition}, true
		}
		for _, m := range moments {
			if !day.HasImage {
				day.Image, day.HasImage = t.MomentCover(m)
				day.Image.Position = ""
			}
		}
		if day.Line == "" {
			day.Line = d.City
		}
		if day.Line == "" && len(moments) > 0 {
			day.Line = moments[0].Short()
		}
		v.Days = append(v.Days, day)
	}
	if t.HasMap() {
		v.HasMap, v.MapRoute, v.MapAria, v.Cities = true, t.Map.OpenerRoute, t.Map.OpenerAria, t.Map.Cities
	}
	s.render(w, http.StatusOK, "opener", v)
}

func (s *server) slideshow(page string) func(http.ResponseWriter, *http.Request, album.Trip) {
	return func(w http.ResponseWriter, r *http.Request, t album.Trip) {
		v := SlideshowView{Page: s.page(page, t.Name+": slideshow"), Trip: links(t), Theme: themeStyle(t.Theme), Slides: []Slide{}}
		v.CloseURL = v.Trip.TimelineURL
		start := r.URL.Query().Get("m")
		counts := map[string]int{}
		for _, p := range t.Photos {
			counts[p.MomentID]++
		}
		for dayNo, d := range t.Days {
			moments := t.DayMoments(d.Date)
			if len(moments) == 0 {
				continue
			}
			day := SlideDay{Date: dayFormat(d.Date, "Mon 2"), Weekday: dayFormat(d.Date, "Mon"), City: d.ShortCity, Count: len(moments)}
			if day.City == "" {
				day.City = d.City
			}
			for _, m := range moments {
				sl := Slide{
					Index: len(v.Slides), ID: m.ID, DayIndex: len(v.Days), DayLabel: fmt.Sprintf("Day %d", dayNo+1),
					Date: day.Date, Time: m.Time, Title: m.Title, Short: m.Short(), Caption: m.Caption,
					Place: m.Place.Name, City: m.Place.City, PhonePlace: m.Place.PhoneLabel,
					Verdict: m.Verdict.Label(), Tip: m.Tip,
				}
				sl.TVWhen, sl.When = join(sl.DayLabel, m.Time), join(sl.Date, m.Time)
				if sl.PhonePlace == "" {
					sl.PhonePlace = join(m.Place.Name, m.Place.City)
				}
				sl.Image, sl.HasImage = t.MomentCover(m)
				sl.Count = counts[m.ID]
				v.Several = v.Several || sl.Count > 1
				if lat, lng, ok := album.Position(m.Place.Lat, m.Place.Lng); ok {
					sl.Lat, sl.Lng, v.Map = &lat, &lng, true
				}
				if m.Map != nil && t.HasMap() {
					sl.HasPin, sl.MapX, sl.MapY = true, m.Map.X, m.Map.Y
				}
				if m.ID == start {
					v.Start = sl.Index
				}
				v.Slides = append(v.Slides, sl)
				day.Stops = append(day.Stops, sl)
			}
			v.Days = append(v.Days, day)
		}
		if v.HasSlides = len(v.Slides) > 0; v.HasSlides {
			v.Current = v.Slides[v.Start]
			startPhoto(&v, t, r.URL.Query().Get("p"))
		}
		// json.Marshal escapes <, > and &, so this is safe inside a script element.
		b, err := json.Marshal(v.Slides)
		if err != nil {
			s.fail(w, err)
			return
		}
		v.SlidesJSON = template.JS(b)
		if t.HasMap() {
			v.HasMap, v.MapRoute, v.MapAria = true, t.Map.SlideRoute, t.Map.SlideAria
		}
		s.render(w, http.StatusOK, page, v)
	}
}
