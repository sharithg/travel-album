package web

import (
	"html/template"

	"travel-album/internal/album"
)

// This file defines the view model of every page. Every page's model embeds Page.

// Page is what base.html needs.
type Page struct {
	Title  string // document title
	Name   string // page key: names the template, CSS and JS files
	Script bool   // static/js/<Name>.js exists
	Map    bool   // the page loads the live map and its wider security policy
}

// TripLinks is the trip header shared by the trip screens.
type TripLinks struct {
	ID, Name, DateRange, Accent string
	TripsURL                    string // trip list
	ImportURL                   string
	TimelineURL                 string
	PlacesURL                   string
	OpenURL                     string // TV opener
	ShowURL                     string // TV slideshow
	PlayURL                     string // phone slideshow
	AddMomentURL                string
	ThemeURL                    string
	DriveURL                    string
	AddPhotosURL                string
	DuplicatesURL               string
}

// Option is a select option, radio or toggle button.
type Option struct {
	Value, Label string
	Selected     bool
}

// ---- trips ----

// TripDot is one day on a trip card's line. Flex is the relative length of the
// segment leading to this dot; it is 0 for the first dot.
type TripDot struct{ Flex int }

// TripCard is one trip in the list.
type TripCard struct {
	ID, Name, URL string
	DateRange     string
	PhotoCount    int
	Meta          string // "12 to 16 May 2026, 64 photos"
	Accent        string // hex colour
	Cover         album.Image
	HasCover      bool
	Dots          []TripDot
	Featured      bool // the first, large card
}

// TripsView is GET /.
type TripsView struct {
	Page
	Trips  []TripCard
	NewURL string
}

// ---- newtrip ----

// NewTripView is GET /trips/new. Fields: name, photos (multiple files).
type NewTripView struct {
	Page
	Action, BackURL string
	TripName        string // value to refill after an error
	Error           string
	Accept          string // file input accept attribute
	MaxFiles        int
	Drive           bool // Google Drive is set up
}

// ---- import ----

// ImportPhoto is one stored photo on the import screen.
type ImportPhoto struct {
	ID    string
	Image album.Image
	Day   string // "" = undated
	Time  string // "15:10", or ""
}

// ImportDay is one day of sorted photos.
type ImportDay struct {
	Date      string // 2026-05-12
	Label     string // "Tue 12 May"
	City      string
	Count     int
	Thumbs    []album.Image // up to 3, as drawn
	More      int           // Count minus len(Thumbs)
	MoreLabel string        // "See all photos from Tue 12 May"
	Photos    []ImportPhoto // every stored photo of the day, for moving
	ListURL   string        // set instead of Photos when there are too many
}

// ImportView is GET /trips/{trip}/import.
type ImportView struct {
	Page
	Trip           TripLinks
	Heading        string // "58 photos sorted into five days"
	Intro          string
	DatedCount     int
	Started        bool // the trip has a timeline
	UndatedCount   int
	UndatedHeading string // "6 photos have no date"
	Undated        []ImportPhoto
	UndatedURL     string // set when there are too many to move on this page
	Notice         string // what was just added
	Review         Review
	Days           []ImportDay
	DayOptions     []Option // existing days: Value date, Label "Tue 12 May"
	AssignURL      string   // POST: photo (repeated) + day or newday; or day_<photoID>
	BuildURL       string   // POST, no fields
}

// ---- timeline ----

// MomentCard is one moment on the timeline.
type MomentCard struct {
	ID, Time, Title, Caption string
	PlaceName                string
	PhotoCount               int
	CountLabel               string // "8 photos"
	Cover                    album.Image
	HasCover                 bool
	Verdict                  string // "Would go again", or ""
	VerdictKey               album.Verdict
	Tip                      string
	EditURL                  string
	PlayURL                  string // phone slideshow starting here
}

// TimelineDay is one day with its moments.
type TimelineDay struct {
	Date    string
	Heading string // "Tue 12, Lisbon"
	Items   []MomentCard
}

// TimelineView is GET /trips/{trip}.
type TimelineView struct {
	Page
	Trip          TripLinks
	Days          []TimelineDay // only days that have moments
	Empty         bool          // no moments at all
	PendingPhotos int           // imported photos not yet in a moment
	Notice        string        // duplicates among what was just added
	Review        Review
}

// ---- places ----

// PlaceRow is one saved place.
type PlaceRow struct {
	MomentID, Name, City string
	Category             album.Category
	Verdict              string // lower case: "would go again"
	VerdictKey           album.Verdict
	Tip                  string
	Image                album.Image
	HasImage             bool
	EditURL              string
}

// Pin is a city cluster on the saved-places map (viewBox 0 0 390 220).
type Pin struct {
	X, Y, Count    int
	Label          string
	LabelX, LabelY int
	Anchor         string // SVG text-anchor
}

// PlacesView is GET /trips/{trip}/places[?category=Food|Sights].
type PlacesView struct {
	Page
	Trip     TripLinks
	Tabs     []Tab
	Places   []PlaceRow // filtered by category
	HasMap   bool
	MapRoute string // SVG path data
	MapAria  string
	Pins     []Pin // all saved places, unfiltered
}

// Tab is a category filter link.
type Tab struct {
	Label, URL string
	Active     bool
}

// ---- moment ----

// MomentForm holds the editor's field values; the comments give input names.
type MomentForm struct {
	Title    string // title (required)
	Short    string // short
	Day      string // day, 2006-01-02 (required)
	Time     string // time, 15:04
	Caption  string // caption
	Place    string // place
	City     string // city
	Category string // category: Food or Sights
	Verdict  string // verdict: "", again, once, skip
	Tip      string // tip
	Alt      string // alt
	Lat, Lng string // lat, lng
	Pin      string // pin: set by the map picker when a position is chosen
}

// EditPhoto is a photo of the moment; choose the cover with input "cover".
type EditPhoto struct {
	ID    string
	Image album.Image
	Cover bool
}

// MiniMap is the editor's small map (size 118x104).
type MiniMap struct {
	ViewBox              string
	PinX, PinY           int
	Aria                 string
	HasRef               bool
	RefName              string
	RefX, RefY           int
	RefLabelX, RefLabelY int
}

// MomentView is the new and edit moment screen. The form posts multipart to
// Action; new files go in input "photos".
type MomentView struct {
	Page
	Trip        TripLinks
	IsNew       bool
	Heading     string // "Edit moment" or "New moment"
	Action      string
	CloseURL    string
	Error       string
	Form        MomentForm
	Photos      []EditPhoto
	ExtraPhotos int // counted photos with no image (seed data)
	PhotoCount  int
	DayOptions  []Option // existing days; any valid date is accepted
	Categories  []Option
	Verdicts    []Option // the three choices; submit "" for none
	PlaceNote   string   // "Sintra, found from the photo"
	HasMap      bool     // Mini is set
	Mini        MiniMap
	Accept      string
	Near        string // "lat,lng" the picker opens at when there is no position
	PrevPhotos  string // pages of a moment with many photos
	NextPhotos  string
}

// ---- photos ----

// PhotosView is GET /trips/{trip}/import/photos?day=&page=: one day's photos, or
// those with none, a page at a time.
type PhotosView struct {
	Page
	Trip       TripLinks
	Heading    string
	Summary    string // "49 to 96 of 3000 photos"
	Day        string // "" = undated
	Photos     []ImportPhoto
	First      int // number of the first photo shown, less one
	DayOptions []Option
	AssignURL  string
	Self       string // this page, to come back to
	PrevURL    string
	NextURL    string
}

// ---- opener ----

// OpenerDay is one day column on the TV opener.
type OpenerDay struct {
	Label    string // "Tue 12"
	Line     string // one-line summary
	Image    album.Image
	HasImage bool
}

// OpenerView is GET /trips/{trip}/open.
type OpenerView struct {
	Page
	Trip     TripLinks
	Theme    ThemeStyle
	Summary  string
	StartURL string // the TV slideshow
	Days     []OpenerDay
	HasMap   bool
	MapRoute string // SVG path data, viewBox -20 -6 200 345
	MapAria  string
	Cities   []album.MapCity
}

// ---- show and play ----

// Slide is one moment in a slideshow. The JSON names are what the slide data
// script holds.
type Slide struct {
	Index      int         `json:"index"`
	ID         string      `json:"id"`
	DayIndex   int         `json:"dayIndex"` // index into SlideshowView.Days
	DayLabel   string      `json:"dayLabel"` // "Day 3"
	Date       string      `json:"date"`     // "Thu 14"
	Time       string      `json:"time"`
	TVWhen     string      `json:"tvWhen"` // "Day 3, 10:05"
	When       string      `json:"when"`   // "Thu 14, 10:05"
	Title      string      `json:"title"`
	Short      string      `json:"short"`
	Caption    string      `json:"caption"`
	Place      string      `json:"place"`      // TV: "Pena Palace"
	City       string      `json:"city"`       // TV: "Sintra"
	PhonePlace string      `json:"phonePlace"` // "Pena Palace, Sintra"
	Image      album.Image `json:"image"`      // url, alt, position (phone crop)
	HasImage   bool        `json:"hasImage"`
	Count      int         `json:"count"` // photos of the moment
	Verdict    string      `json:"verdict"`
	Tip        string      `json:"tip"`
	HasPin     bool        `json:"hasPin"`
	MapX       int         `json:"mapX"`
	MapY       int         `json:"mapY"`
	Lat        *float64    `json:"lat,omitempty"` // live map; both or neither
	Lng        *float64    `json:"lng,omitempty"`
}

// SlideDay is one day on the slideshow timeline.
type SlideDay struct {
	Date    string // "Tue 12"
	Weekday string // "Tue" (phone)
	City    string // TV label, such as "To Porto"
	Count   int    // number of stops; the flex weight
	Stops   []Slide
}

// SlideshowView is GET /trips/{trip}/show (TV) and /play (phone). ?m=<momentID>
// picks the starting slide.
type SlideshowView struct {
	Page
	Trip       TripLinks
	Theme      ThemeStyle
	Slides     []Slide
	Days       []SlideDay // only days that have moments
	HasSlides  bool
	Start      int         // index of the starting slide
	Current    Slide       // Slides[Start], for server rendering; zero if none
	Photo      album.Image // ?p=<photoID>: the photo of Current shown first
	PhotoIndex int         // its place in the moment, from 0
	PrevURL    string      // the photo before and after, for use without script
	NextURL    string
	Several    bool        // some moment has more than one photo
	SlidesJSON template.JS // JSON array of Slide, for <script type="application/json">
	HasMap     bool
	MapRoute   string // SVG path data, viewBox 0 0 150 345
	MapAria    string
	CloseURL   string // back to the timeline
}

// ---- theme ----

// PresetOption is a ready-made theme in the editor.
type PresetOption struct {
	Option
	Theme album.Theme
}

// ThemePreview is the moment the editor shows the theme on.
type ThemePreview struct {
	Label, Title string
	Image        album.Image
	HasImage     bool
}

// ThemeView is GET /trips/{trip}/theme. The form posts preset, was, line, bg
// and lettering.
type ThemeView struct {
	Page
	Trip       TripLinks
	Action     string
	Theme      ThemeStyle
	Preview    ThemePreview
	Presets    []PresetOption
	Was        string // preset in force when the page was shown, or ""
	Lines      []Option
	Grounds    []Option
	Letterings []Option
	StylesJSON template.JS // style value by "bg line lettering"
}
