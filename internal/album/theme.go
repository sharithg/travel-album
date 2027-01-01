package album

import (
	"fmt"
	"math"
	"slices"
	"strconv"
)

// Theme is what a trip's owner chose for its slideshows.
type Theme struct {
	Bg        string // background colour, one of Grounds
	Line      string // route line colour, one of Lines
	Lettering string // one of Letterings
}

// Choice is an offered value and its name.
type Choice struct{ Value, Name string }

// Lettering is a choice of heading type.
type Lettering struct {
	Value, Name string
	Font        string // CSS font-family
	Weight      int
}

// The values the theme editor offers. The database constraints list them too.
var (
	Grounds = []Choice{{"#10213D", "Navy"}, {"#FBE8CF", "Sand"}, {"#DDF0EE", "Mist"}, {"#1E1030", "Plum"}, {"#FFFFFF", "White"}, {"#17382F", "Forest"}}
	Lines   = []Choice{{"#F6B91A", "Yellow"}, {"#B3461D", "Terracotta"}, {"#0B6B78", "Teal"}, {"#FF7FA5", "Pink"}, {"#2859A8", "Blue"}, {"#1A1A1A", "Black"}}

	Letterings = []Lettering{
		{"bold", "Bold", "'Bricolage Grotesque', sans-serif", 700},
		{"story", "Storybook", "'Young Serif', serif", 400},
		{"clean", "Clean", "Figtree, sans-serif", 700},
	}
)

// Palette is every colour and type setting a themed screen needs.
type Palette struct {
	Bg     string
	Text   string
	Soft   string // body text
	Muted  string // secondary text
	Accent string // line, filled buttons
	Ink    string // text on Accent
	Off    string // line not yet travelled
	Ring   string // stop not yet reached
	Sea    string // map background
	Land   string
	Route  string // route drawn on the map
	Label  string // small coloured text on Bg
	Font   string
	Weight int
	Dot    string // fill of the current stop
}

// Preset is a ready-made theme with hand-picked colours.
type Preset struct {
	Value, Name string
	Theme       Theme
	Palette     Palette
}

// Presets are the themes drawn in the design, in the order it offers them.
var Presets = []Preset{
	preset("tiles", "Tiles", "bold", "#10213D", "#FFFFFF", "#DCE6F0", "#B9C9DB", "#F6B91A", "#10213D", "#3D5578", "#7F96B5", "#28456B", "#DCE6F0", "#2859A8", "#FFFFFF"),
	preset("desert", "Desert", "story", "#FBE8CF", "#3A1D12", "#5A3626", "#744C38", "#B3461D", "#FFFFFF", "#E0BE97", "#A87B58", "#E6C39A", "#FFF8EC", "#B3461D", "#FBE8CF"),
	preset("lake", "Lake", "bold", "#DDF0EE", "#0B3038", "#234A51", "#3D6168", "#0B6B78", "#FFFFFF", "#A5CCCB", "#5F9296", "#8FC3C8", "#F7FCFB", "#0B6B78", "#DDF0EE"),
	preset("night", "Night", "bold", "#1E1030", "#FFFFFF", "#E6DBF0", "#C4B3D6", "#FF7FA5", "#1E1030", "#4D3A66", "#9580B0", "#3A2653", "#E6DBF0", "#8A3FA0", "#1E1030"),
	preset("gallery", "Gallery", "clean", "#FFFFFF", "#1A1A1A", "#444444", "#666666", "#1A1A1A", "#FFFFFF", "#D4D4D4", "#8C8C8C", "#DADADA", "#F6F6F6", "#1A1A1A", "#FFFFFF"),
}

// DefaultTheme is Tiles.
var DefaultTheme = Presets[0].Theme

func preset(value, name, lettering, bg, text, soft, muted, accent, ink, off, ring, sea, land, route, dot string) Preset {
	p := Palette{Bg: bg, Text: text, Soft: soft, Muted: muted, Accent: accent, Ink: ink, Off: off, Ring: ring,
		Sea: sea, Land: land, Route: route, Label: accent, Dot: dot}
	l, _ := letteringFor(lettering)
	p.Font, p.Weight = l.Font, l.Weight
	return Preset{value, name, Theme{bg, accent, lettering}, p}
}

func letteringFor(value string) (Lettering, bool) {
	for _, l := range Letterings {
		if l.Value == value {
			return l, true
		}
	}
	return Lettering{}, false
}

// Valid reports whether every part of the theme is an offered value.
func (t Theme) Valid() bool {
	has := func(list []Choice, v string) bool {
		return slices.ContainsFunc(list, func(c Choice) bool { return c.Value == v })
	}
	_, ok := letteringFor(t.Lettering)
	return ok && has(Grounds, t.Bg) && has(Lines, t.Line)
}

// Preset returns the preset the theme is exactly, if any.
func (t Theme) Preset() (Preset, bool) {
	for _, p := range Presets {
		if p.Theme == t {
			return p, true
		}
	}
	return Preset{}, false
}

const (
	white = "#FFFFFF"
	dark  = "#14181F"
	black = "#000000"

	readable = 4.5 // least contrast for text
)

// Resolve gives the theme's colours: a preset's own, otherwise derived from the
// background and line colour. An invalid theme resolves as the default.
func (t Theme) Resolve() Palette {
	if !t.Valid() {
		t = DefaultTheme
	}
	if p, ok := t.Preset(); ok {
		return p.Palette
	}
	l, _ := letteringFor(t.Lettering)
	p := Palette{Bg: t.Bg, Font: l.Font, Weight: l.Weight, Dot: t.Bg}
	p.Text = onColour(t.Bg)
	p.Accent = t.Line
	if contrast(t.Line, t.Bg) < 1.6 { // the line would vanish
		p.Accent = mix(t.Line, p.Text, 0.5)
	}
	p.Label = p.Text
	if contrast(t.Line, t.Bg) >= readable {
		p.Label = t.Line
	}
	p.Soft = faded(p.Text, t.Bg, 0.12)
	p.Muted = faded(p.Text, t.Bg, 0.28)
	p.Ink = onColour(p.Accent)
	p.Off = mix(t.Bg, p.Text, 0.28)
	p.Ring = mix(t.Bg, p.Text, 0.5)

	// The map: pale land on a sea tinted from the background.
	switch {
	case p.Text == white:
		p.Sea, p.Land = mix(t.Bg, white, 0.14), mix(t.Bg, white, 0.86)
	case t.Bg == white:
		p.Sea, p.Land = mix(t.Bg, p.Text, 0.15), mix(t.Bg, p.Text, 0.04)
	default:
		p.Sea, p.Land = mix(t.Bg, p.Text, 0.15), mix(t.Bg, white, 0.8)
	}
	p.Route = p.Accent
	for k := 0.2; contrast(p.Route, p.Land) < 3 && k <= 1; k += 0.2 {
		p.Route = mix(p.Accent, dark, k)
	}
	return p
}

// onColour picks text for a filled area: white or near-black, by contrast. A
// few mid tones need pure black to stay readable.
func onColour(bg string) string {
	ink := white
	if contrast(dark, bg) > contrast(white, bg) {
		ink = dark
	}
	if contrast(ink, bg) < readable {
		ink = black
	}
	return ink
}

// faded moves text up to share k towards the background, less if that would
// make it hard to read.
func faded(text, bg string, k float64) string {
	for ; k > 0.005; k -= 0.01 {
		if c := mix(text, bg, k); contrast(c, bg) >= readable {
			return c
		}
	}
	return text
}

func rgb(hex string) (c [3]float64) {
	for i := range c {
		n, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		c[i] = float64(n)
	}
	return c
}

// mix moves a share k of the way from colour a to colour b.
func mix(a, b string, k float64) string {
	x, y := rgb(a), rgb(b)
	for i := range x {
		x[i] = math.Round(x[i] + (y[i]-x[i])*k)
	}
	return fmt.Sprintf("#%02X%02X%02X", int(x[0]), int(x[1]), int(x[2]))
}

func luminance(hex string) float64 {
	c := rgb(hex)
	for i, v := range c {
		if v /= 255; v <= 0.03928 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

// contrast is the WCAG contrast ratio of two colours.
func contrast(a, b string) float64 {
	x, y := luminance(a), luminance(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}
