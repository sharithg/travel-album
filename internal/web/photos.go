package web

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"travel-album/internal/album"
)

// Trips can hold thousands of photos, so no page renders them all.
const (
	pageSize     = 48 // photos per page of the import screens
	momentPhotos = 24 // photo tiles per page of the moment editor
)

// photosByDay groups a trip's photos, each day in the order they were taken and
// those without a time last.
func photosByDay(t album.Trip) map[string][]album.Photo {
	out := map[string][]album.Photo{}
	for _, p := range t.Photos {
		out[p.Day] = append(out[p.Day], p)
	}
	for _, ps := range out {
		slices.SortStableFunc(ps, func(a, b album.Photo) int {
			switch {
			case a.TakenAt == nil || b.TakenAt == nil:
				return cmp.Compare(boolInt(a.TakenAt == nil), boolInt(b.TakenAt == nil))
			}
			return a.TakenAt.Compare(*b.TakenAt)
		})
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func importPhoto(p album.Photo) ImportPhoto {
	alt := p.Alt
	if alt == "" {
		alt = "Imported photo"
	}
	out := ImportPhoto{ID: p.ID, Day: p.Day, Image: album.Image{URL: p.URL, Alt: alt, Position: p.ObjectPosition, Thumb: p.Thumb}}
	if p.TakenAt != nil {
		out.Time = p.TakenAt.Format(album.TimeLayout)
	}
	return out
}

func photosURL(trip, day string, page int) string {
	return tripURL(trip) + "/import/photos?" + url.Values{"day": {cmp.Or(day, "none")}, "page": {strconv.Itoa(page)}}.Encode()
}

// pageNumber is the requested page, kept within 1 and the last.
func pageNumber(s string, items, size int) (page, last int) {
	last = max(1, (items+size-1)/size)
	page, _ = strconv.Atoi(s)
	return min(max(page, 1), last), last
}

func (s *server) photosPage(w http.ResponseWriter, r *http.Request, t album.Trip) {
	day := r.URL.Query().Get("day")
	if day == "none" {
		day = ""
	} else if t.Day(day) == nil {
		http.NotFound(w, r)
		return
	}
	all := photosByDay(t)[day]
	if len(all) == 0 { // the last ones were moved away
		redirect(w, r, tripURL(t.ID)+"/import")
		return
	}
	n, last := pageNumber(r.URL.Query().Get("page"), len(all), pageSize)
	first := (n - 1) * pageSize
	shown := all[first:min(first+pageSize, len(all))]
	v := PhotosView{
		Page: s.page("photos", "Move photos"), Trip: links(t), Day: day, First: first,
		Heading:   "No date",
		Summary:   fmt.Sprintf("Photos %d to %d of %d", first+1, first+len(shown), len(all)),
		AssignURL: tripURL(t.ID) + "/import/assign", Self: photosURL(t.ID, day, n),
	}
	if day != "" {
		v.Heading = dayFormat(day, "Mon 2 January")
	}
	for _, p := range shown {
		v.Photos = append(v.Photos, importPhoto(p))
	}
	for _, d := range t.Days {
		if d.Date != day {
			v.DayOptions = append(v.DayOptions, Option{Value: d.Date, Label: dayFormat(d.Date, "Mon 2 January")})
		}
	}
	if n > 1 {
		v.PrevURL = photosURL(t.ID, day, n-1)
	}
	if n < last {
		v.NextURL = photosURL(t.ID, day, n+1)
	}
	s.render(w, http.StatusOK, "photos", v)
}

// pageMomentPhotos cuts the editor's tiles down to one page, cover first.
func pageMomentPhotos(v *MomentView, self, page string) {
	if len(v.Photos) <= momentPhotos {
		return
	}
	slices.SortStableFunc(v.Photos, func(a, b EditPhoto) int { return cmp.Compare(boolInt(b.Cover), boolInt(a.Cover)) })
	n, last := pageNumber(page, len(v.Photos), momentPhotos)
	first := (n - 1) * momentPhotos
	v.Photos = v.Photos[first:min(first+momentPhotos, len(v.Photos))]
	if n > 1 {
		v.PrevPhotos = self + "?photos=" + strconv.Itoa(n-1)
	}
	if n < last {
		v.NextPhotos = self + "?photos=" + strconv.Itoa(n+1)
	}
}
