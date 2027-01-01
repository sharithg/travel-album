package album

import (
	"math"
	"testing"
	"time"
)

func TestPosition(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	if lat, lng, ok := Position(f(0), f(-9)); !ok || lat != 0 || lng != -9 {
		t.Error("a point on the equator is a position")
	}
	for _, p := range [][2]*float64{{nil, f(1)}, {f(1), nil}, {f(0), f(0)}, {f(91), f(0)}, {f(1), f(181)}, {f(math.NaN()), f(1)}, {f(1), f(math.Inf(1))}} {
		if _, _, ok := Position(p[0], p[1]); ok {
			t.Errorf("%v %v accepted", p[0], p[1])
		}
	}
}

// A moment built from photos takes the position of the first that has one.
func TestBuildPositions(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	at := func(clock string) *time.Time {
		v, err := time.Parse("2006-01-02 15:04", "2026-05-12 "+clock)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	var trip Trip
	trip.AddPhoto(Photo{ID: "a", TakenAt: at("09:00")})
	trip.AddPhoto(Photo{ID: "b", TakenAt: at("09:10"), Lat: f(0), Lng: f(0)})
	trip.AddPhoto(Photo{ID: "c", TakenAt: at("09:20"), Lat: f(38.7), Lng: f(-9.1)})
	trip.AddPhoto(Photo{ID: "d", TakenAt: at("09:30"), Lat: f(40), Lng: f(-8)})
	trip.AddPhoto(Photo{ID: "e", TakenAt: at("18:00"), Lat: f(0), Lng: f(0)})
	trip.Build()
	if len(trip.Moments) != 2 {
		t.Fatalf("%d moments", len(trip.Moments))
	}
	first, second := trip.Moments[0], trip.Moments[1]
	if lat, lng, ok := Position(first.Place.Lat, first.Place.Lng); !ok || lat != 38.7 || lng != -9.1 || !first.PlaceFromPhoto {
		t.Errorf("first moment: %+v", first.Place)
	}
	if second.Place.Lat != nil || second.Place.Lng != nil || second.PlaceFromPhoto {
		t.Errorf("0,0 reached the moment: %+v", second.Place)
	}
	// A photo joining later does not move a moment that already exists.
	second.Place.Lat = nil
	trip.AddPhoto(Photo{ID: "g", TakenAt: at("18:05"), Lat: f(41), Lng: f(-8)})
	trip.Build()
	if trip.Moments[1].Place.Lat != nil {
		t.Error("an existing moment was given a position")
	}
}
