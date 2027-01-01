package web

import (
	"strconv"

	"travel-album/internal/album"
)

const (
	// tileOrigin is the only outside service the map uses.
	tileOrigin = "https://tiles.openfreemap.org"
	// mapWorker is the vendored MapLibre worker, also named in static/js/map-lib.js.
	mapWorker = "/static/vendor/maplibre/6.23.1/maplibre-gl-worker.mjs"
)

func (p Page) hasMap() bool { return p.Map }

// middle is "lat,lng" amid the trip's located moments, or "".
func middle(t album.Trip) string {
	var lat, lng float64
	n := 0
	for _, m := range t.Moments {
		if a, b, ok := album.Position(m.Place.Lat, m.Place.Lng); ok {
			lat, lng, n = lat+a, lng+b, n+1
		}
	}
	if n == 0 {
		return ""
	}
	return strconv.FormatFloat(lat/float64(n), 'f', 4, 64) + "," + strconv.FormatFloat(lng/float64(n), 'f', 4, 64)
}
