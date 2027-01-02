// Package album holds the domain types, the Postgres store, the seed data, photo
// sorting and EXIF reading.
package album

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// DateLayout is how days are keyed and TimeLayout how moment times are stored.
const (
	DateLayout = "2006-01-02"
	TimeLayout = "15:04"
)

// Verdict is the "would you recommend it" answer. The zero value means none.
type Verdict string

const (
	VerdictNone  Verdict = ""
	VerdictAgain Verdict = "again"
	VerdictOnce  Verdict = "once"
	VerdictSkip  Verdict = "skip"
)

// Verdicts lists the choosable verdicts in display order.
var Verdicts = []Verdict{VerdictAgain, VerdictOnce, VerdictSkip}

// Label is the verdict as written in the app, or "" for none.
func (v Verdict) Label() string {
	switch v {
	case VerdictAgain:
		return "Would go again"
	case VerdictOnce:
		return "Worth it once"
	case VerdictSkip:
		return "Skip it"
	}
	return ""
}

// Category groups saved places.
type Category string

const (
	CategoryFood   Category = "Food"
	CategorySights Category = "Sights"
)

// Categories lists the choosable categories.
var Categories = []Category{CategoryFood, CategorySights}

// Photo is one stored picture. Every photo belongs to its trip; Day and
// MomentID say where it has been sorted to.
type Photo struct {
	ID             string
	URL            string
	Thumb          string // small copy for grids; "" means use URL
	Alt            string
	ObjectPosition string
	TakenAt        *time.Time // camera wall-clock time, held as UTC
	Lat            *float64
	Lng            *float64
	Day            string // DateLayout; "" = undated
	MomentID       string // "" = not yet in a moment
	DayChosen      bool   // the user set or removed the day
	Favourite      bool   // marked by the user; saving a trip leaves it as it is
}

// Small is the picture to use on grids and small tiles.
func (p Photo) Small() string {
	if p.Thumb != "" {
		return p.Thumb
	}
	return p.URL
}

// Place is where a moment happened.
type Place struct {
	Name       string
	City       string
	ListName   string // saved-places name, if it differs from Name
	PhoneLabel string // phone slideshow line, if not "Name, City"
	Category   Category
	Lat        *float64
	Lng        *float64
}

// MapPoint holds a moment's positions on the hand-drawn maps.
type MapPoint struct {
	X int // TV slideshow map (viewBox 0 0 150 345)
	Y int
	// Edit screen mini map; the pin, and an optional reference city.
	MiniX    int
	MiniY    int
	MiniAria string
	RefName  string
	RefX     int
	RefY     int
	// Saved-places map cluster (viewBox 0 0 390 220).
	Cluster string
}

// Moment is one stop on a trip.
type Moment struct {
	ID             string
	Day            string
	Time           string
	Title          string
	TitleSource    string // TitleAuto, TitleUser or TitleUnknown
	ShortTitle     string
	Caption        string
	Place          Place
	PlaceFromPhoto bool
	Verdict        Verdict
	Tip            string
	CoverID        string
	Alt            string
	ObjectPosition string // portrait crop of the cover
	ExtraPhotos    int    // seed only: counted photos with no image
	Map            *MapPoint
}

// Short is the short title, falling back to the title.
func (m Moment) Short() string {
	if m.ShortTitle != "" {
		return m.ShortTitle
	}
	return m.Title
}

// Day is one calendar day of a trip.
type Day struct {
	Date          string
	City          string
	ShortCity     string // TV timeline label, if not City
	Summary       string // opener's one-line summary
	CoverID       string
	CoverAlt      string
	CoverPosition string
}

// Image is a picture reference with its alt text and crop.
type Image struct {
	URL      string
	Alt      string
	Position string
	Thumb    string `json:",omitempty"` // small copy; "" means use URL
}

// Small is the picture to use on grids and small tiles.
func (i Image) Small() string {
	if i.Thumb != "" {
		return i.Thumb
	}
	return i.URL
}

// MapCity is a labelled dot on the opener map (viewBox -20 -6 200 345).
type MapCity struct {
	Name           string
	X, Y, R        float64
	LabelX, LabelY float64
	Anchor         string // SVG text-anchor
	LightLabel     bool   // white text, for labels over the sea
}

// Cluster is a city marker on the saved-places map.
type Cluster struct {
	Name           string
	X, Y           int
	LabelX, LabelY int
	Anchor         string
}

// TripMap is the fixed artwork data for a trip that has a drawn map.
type TripMap struct {
	OpenerRoute string
	OpenerAria  string
	Cities      []MapCity
	SlideRoute  string
	SlideAria   string
	PlacesRoute string
	Clusters    []Cluster
}

// Trip is a whole journey.
type Trip struct {
	ID          string
	Name        string
	Summary     string
	Accent      string // dots on the trip list and timeline
	Theme       Theme  // slideshow look; the zero value saves as the default
	Cover       Image
	Days        []Day
	Moments     []Moment
	Photos      []Photo
	DateLabel   string // overrides the range computed from Days
	SortDate    string // used when there are no Days
	ExtraPhotos int    // seed only: counted photos with no image
	ListDots    int    // seed only: trip-list dots when there are no Days
	Map         *TripMap
}

// HasMap reports whether screens should draw a map for this trip.
func (t Trip) HasMap() bool { return t.Map != nil }

// PhotoCount is every photo counted for the trip.
func (t Trip) PhotoCount() int {
	n := len(t.Photos) + t.ExtraPhotos
	for _, m := range t.Moments {
		n += m.ExtraPhotos
	}
	return n
}

// Moment returns a moment by ID.
func (t *Trip) Moment(id string) *Moment {
	for i := range t.Moments {
		if t.Moments[i].ID == id {
			return &t.Moments[i]
		}
	}
	return nil
}

// Photo returns a photo by ID.
func (t *Trip) Photo(id string) *Photo {
	for i := range t.Photos {
		if t.Photos[i].ID == id {
			return &t.Photos[i]
		}
	}
	return nil
}

// Day returns a day by date.
func (t *Trip) Day(date string) *Day {
	for i := range t.Days {
		if t.Days[i].Date == date {
			return &t.Days[i]
		}
	}
	return nil
}

// EnsureDay adds the day if missing, keeping Days in date order.
func (t *Trip) EnsureDay(date string) {
	if date == "" || t.Day(date) != nil {
		return
	}
	t.Days = append(t.Days, Day{Date: date})
	slices.SortFunc(t.Days, func(a, b Day) int { return strings.Compare(a.Date, b.Date) })
}

// DayMoments returns the moments of a day in time order.
func (t Trip) DayMoments(date string) []Moment {
	var out []Moment
	for _, m := range t.Moments {
		if m.Day == date {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(a, b Moment) int { return strings.Compare(a.Time, b.Time) })
	return out
}

// OrderedMoments returns all moments in trip order.
func (t Trip) OrderedMoments() []Moment {
	var out []Moment
	for _, d := range t.Days {
		out = append(out, t.DayMoments(d.Date)...)
	}
	return out
}

// MomentPhotos returns the stored photos of a moment.
func (t Trip) MomentPhotos(momentID string) []Photo {
	var out []Photo
	for _, p := range t.Photos {
		if p.MomentID == momentID {
			out = append(out, p)
		}
	}
	return out
}

// MomentCount is the number of photos counted for a moment.
func (t Trip) MomentCount(m Moment) int { return len(t.MomentPhotos(m.ID)) + m.ExtraPhotos }

// MomentCover returns the cover image, and false if the moment has no photo.
func (t Trip) MomentCover(m Moment) (Image, bool) {
	ps := t.MomentPhotos(m.ID)
	if len(ps) == 0 {
		return Image{}, false
	}
	p := ps[0]
	for _, c := range ps {
		if c.ID == m.CoverID {
			p = c
		}
	}
	alt := m.Alt
	if alt == "" {
		alt = p.Alt
	}
	if alt == "" {
		alt = m.Title
	}
	return Image{URL: p.URL, Alt: alt, Position: m.ObjectPosition, Thumb: p.Thumb}, true
}

// CoverImage is the trip cover, falling back to the first photo.
func (t Trip) CoverImage() (Image, bool) {
	if t.Cover.URL != "" {
		return t.Cover, true
	}
	if len(t.Photos) > 0 {
		return Image{URL: t.Photos[0].URL, Alt: "Photo from " + t.Name, Thumb: t.Photos[0].Thumb}, true
	}
	return Image{}, false
}

// Start is the sort key for trip lists.
func (t Trip) Start() string {
	if len(t.Days) > 0 {
		return t.Days[0].Date
	}
	return t.SortDate
}

// DateRange is the trip's dates as shown, such as "12 to 16 May 2026".
func (t Trip) DateRange() string {
	if t.DateLabel != "" {
		return t.DateLabel
	}
	if len(t.Days) == 0 {
		return ""
	}
	a, err1 := time.Parse(DateLayout, t.Days[0].Date)
	b, err2 := time.Parse(DateLayout, t.Days[len(t.Days)-1].Date)
	if err1 != nil || err2 != nil {
		return ""
	}
	switch {
	case a.Equal(b):
		return a.Format("2 January 2006")
	case a.Year() != b.Year():
		return fmt.Sprintf("%s to %s", a.Format("2 January 2006"), b.Format("2 January 2006"))
	case a.Month() != b.Month():
		return fmt.Sprintf("%s to %s", a.Format("2 January"), b.Format("2 January 2006"))
	}
	return fmt.Sprintf("%d to %s", a.Day(), b.Format("2 January 2006"))
}
