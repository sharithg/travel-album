package album

import "math"

// Position returns a stored latitude and longitude, and false if they do not
// name a real place. Cameras without a GPS fix write 0,0, so that is none too.
func Position(lat, lng *float64) (float64, float64, bool) {
	if lat == nil || lng == nil {
		return 0, 0, false
	}
	a, b := *lat, *lng
	// Written so that NaN fails.
	if !(math.Abs(a) <= 90 && math.Abs(b) <= 180) || (a == 0 && b == 0) {
		return 0, 0, false
	}
	return a, b, true
}
