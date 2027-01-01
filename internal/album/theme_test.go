package album

import (
	"regexp"
	"testing"
)

// Every offered combination must be complete and readable.
func TestThemeContrast(t *testing.T) {
	hex := regexp.MustCompile(`^#[0-9A-F]{6}$`)
	for _, bg := range Grounds {
		for _, line := range Lines {
			for _, l := range Letterings {
				th := Theme{bg.Value, line.Value, l.Value}
				p := th.Resolve()
				for _, c := range []string{p.Bg, p.Text, p.Soft, p.Muted, p.Accent, p.Ink, p.Off, p.Ring, p.Sea, p.Land, p.Route, p.Label, p.Dot} {
					if !hex.MatchString(c) {
						t.Fatalf("%v: bad colour %q in %+v", th, c, p)
					}
				}
				for name, pair := range map[string][2]string{
					"text": {p.Text, p.Bg}, "soft": {p.Soft, p.Bg}, "muted": {p.Muted, p.Bg},
					"label": {p.Label, p.Bg}, "ink": {p.Ink, p.Accent},
				} {
					if c := contrast(pair[0], pair[1]); c < readable {
						t.Errorf("%v: %s %s on %s is %.2f", th, name, pair[0], pair[1], c)
					}
				}
			}
		}
	}
}

func TestThemeResolve(t *testing.T) {
	// Values copied from the design's THEMES table.
	desert := Theme{"#FBE8CF", "#B3461D", "story"}.Resolve()
	want := Palette{Bg: "#FBE8CF", Text: "#3A1D12", Soft: "#5A3626", Muted: "#744C38", Accent: "#B3461D", Ink: "#FFFFFF",
		Off: "#E0BE97", Ring: "#A87B58", Sea: "#E6C39A", Land: "#FFF8EC", Route: "#B3461D", Label: "#B3461D",
		Font: "'Young Serif', serif", Weight: 400, Dot: "#FBE8CF"}
	if desert != want {
		t.Errorf("desert: %+v", desert)
	}
	if p := DefaultTheme.Resolve(); p.Bg != "#10213D" || p.Accent != "#F6B91A" || p.Dot != "#FFFFFF" || p.Off != "#3D5578" || p.Weight != 700 {
		t.Errorf("tiles: %+v", p)
	}
	// Same colours, other lettering: derived, not the preset.
	if p := (Theme{"#FBE8CF", "#B3461D", "bold"}).Resolve(); p.Text != dark {
		t.Errorf("derived text: %s", p.Text)
	}
	// A line that would vanish is mixed toward the text; its label is the text.
	if p := (Theme{"#10213D", "#1A1A1A", "bold"}).Resolve(); p.Accent != "#8D8D8D" || p.Label != white {
		t.Errorf("low contrast: %+v", p)
	}
	if p := (Theme{"red; x", "", ""}).Resolve(); p != DefaultTheme.Resolve() {
		t.Errorf("invalid theme: %+v", p)
	}
}
