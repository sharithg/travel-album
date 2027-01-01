package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"

	"travel-album/internal/album"
)

// ThemeStyle is a trip's resolved theme. Templates put Style on the page root:
// style="{{.Theme.Style}}".
type ThemeStyle struct {
	album.Palette
	Style template.CSS // the palette as --t-* custom properties
}

// themeStyle is safe to mark as CSS: Resolve only returns colours it computed
// and fonts from its own list, whatever the theme holds.
func themeStyle(t album.Theme) ThemeStyle {
	p := t.Resolve()
	return ThemeStyle{p, template.CSS(fmt.Sprintf(
		"--t-bg: %s; --t-text: %s; --t-soft: %s; --t-muted: %s; --t-accent: %s; --t-ink: %s; --t-off: %s; --t-ring: %s; "+
			"--t-sea: %s; --t-land: %s; --t-route: %s; --t-label: %s; --t-font: %s; --t-weight: %d; --t-dot: %s",
		p.Bg, p.Text, p.Soft, p.Muted, p.Accent, p.Ink, p.Off, p.Ring,
		p.Sea, p.Land, p.Route, p.Label, p.Font, p.Weight, p.Dot))}
}

// themeKey identifies a theme in the editor's script data.
func themeKey(t album.Theme) string { return t.Bg + " " + t.Line + " " + t.Lettering }

func (s *server) themePage(w http.ResponseWriter, r *http.Request, t album.Trip) {
	v := ThemeView{
		Page: s.page("theme", "Trip theme"), Trip: links(t), Theme: themeStyle(t.Theme),
		Preview: themePreview(t),
	}
	v.Action = v.Trip.ThemeURL
	for _, p := range album.Presets {
		o := PresetOption{Option: Option{p.Value, p.Name, p.Theme == t.Theme}, Theme: p.Theme}
		if o.Selected {
			v.Was = p.Value
		}
		v.Presets = append(v.Presets, o)
	}
	for _, c := range album.Lines {
		v.Lines = append(v.Lines, Option{c.Value, c.Name, c.Value == t.Theme.Line})
	}
	for _, c := range album.Grounds {
		v.Grounds = append(v.Grounds, Option{c.Value, c.Name, c.Value == t.Theme.Bg})
	}
	for _, l := range album.Letterings {
		v.Letterings = append(v.Letterings, Option{l.Value, l.Name, l.Value == t.Theme.Lettering})
	}
	// The script looks the preview's style up rather than working it out.
	styles := map[string]string{}
	for _, bg := range album.Grounds {
		for _, line := range album.Lines {
			for _, l := range album.Letterings {
				th := album.Theme{Bg: bg.Value, Line: line.Value, Lettering: l.Value}
				styles[themeKey(th)] = string(themeStyle(th).Style)
			}
		}
	}
	// json.Marshal escapes <, > and &, so this is safe inside a script element.
	b, err := json.Marshal(styles)
	if err != nil {
		s.fail(w, err)
		return
	}
	v.StylesJSON = template.JS(b)
	s.render(w, http.StatusOK, "theme", v)
}

// themePreview picks a moment to show the theme on: one with a photo and a
// verdict if there is one, then any with a photo, then any at all.
func themePreview(t album.Trip) ThemePreview {
	var out ThemePreview
	best := 0
	for dayNo, d := range t.Days {
		for _, m := range t.DayMoments(d.Date) {
			img, ok := t.MomentCover(m)
			score := 1
			if ok {
				score = 2
				if m.Verdict != album.VerdictNone {
					score = 3
				}
			}
			if score > best {
				best = score
				out = ThemePreview{Label: join(fmt.Sprintf("Day %d", dayNo+1), m.Time), Title: m.Title, Image: img, HasImage: ok}
			}
		}
	}
	if best == 0 {
		out = ThemePreview{Label: t.DateRange(), Title: t.Name}
	}
	if !out.HasImage {
		out.Image, out.HasImage = t.CoverImage()
	}
	return out
}

// saveTheme stores the posted theme. A preset other than the one the page was
// shown with ("was") replaces the three settings, so choosing one works without
// JavaScript; otherwise the settings count.
func (s *server) saveTheme(w http.ResponseWriter, r *http.Request, t album.Trip) {
	cleanup, err := parseForm(w, r)
	defer cleanup()
	if err != nil {
		s.fail(w, err)
		return
	}
	theme := album.Theme{Bg: r.PostForm.Get("bg"), Line: r.PostForm.Get("line"), Lettering: r.PostForm.Get("lettering")}
	if name := r.PostForm.Get("preset"); name != "" {
		var chosen *album.Preset
		for i := range album.Presets {
			if album.Presets[i].Value == name {
				chosen = &album.Presets[i]
			}
		}
		if chosen == nil {
			s.fail(w, badRequest("unknown theme"))
			return
		}
		if name != r.PostForm.Get("was") {
			theme = chosen.Theme
		}
	}
	if !theme.Valid() {
		s.fail(w, badRequest("choose a line colour, background and lettering from those offered"))
		return
	}
	err = s.store.Update(r.Context(), t.ID, func(t *album.Trip) error {
		t.Theme = theme
		return nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, tripURL(t.ID))
}
