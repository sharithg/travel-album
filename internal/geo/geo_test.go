package geo

import (
	"slices"
	"testing"
)

func TestLookup(t *testing.T) {
	for _, try := range []struct {
		where         string
		lat, lng      float64
		name, country string // "" = nothing there
	}{
		{"Jemaa el-Fnaa", 31.6258, -7.9891, "Marrakech", "Morocco"},
		{"Menara gardens", 31.6138, -8.0217, "Marrakech", "Morocco"},
		{"Merzouga, entered by hand", 31.0995, -4.0127, "Merzouga", "Morocco"},
		{"central Lisbon", 38.7100, -9.1366, "Lisbon", "Portugal"},
		{"Belém", 38.6972, -9.2064, "Lisbon", "Portugal"},
		{"Sintra", 38.7979, -9.3904, "Sintra", "Portugal"},
		{"Lake Bled", 46.3636, 14.0938, "Bled", "Slovenia"},
		{"Ouarzazate", 30.9189, -6.8934, "Ouarzazate", "Morocco"},
		{"empty desert", 19.5, 50.5, "", ""},
		{"middle of the Atlantic", -30, -30, "", ""},
		{"north pole", 90, 0, "", ""},
		{"south pole", -90, 180, "", ""},
		{"not a position", 91, 0, "", ""},
	} {
		got, ok := Lookup(try.lat, try.lng)
		if got.Name != try.name || got.Country != try.country || ok != (try.name != "") {
			t.Errorf("%s: %+v %v, want %q", try.where, got, ok, try.name)
		}
	}
}

// small is a list of the given places, each of a hundred people.
func small(at ...[2]float32) *index {
	x := &index{countries: [][2]string{{"XX", "Nowhere"}}, start: make([]uint32, rows*columns+1)}
	of := func(p [2]float32) int {
		row, col := cell(float64(p[0]), float64(p[1]))
		return row*columns + col
	}
	slices.SortFunc(at, func(a, b [2]float32) int { return of(a) - of(b) })
	for i, p := range at {
		x.names += string(rune('A' + i))
		x.places = append(x.places, entry{lat: p[0], lng: p[1], name: uint32(i), length: 1, pop: 53})
		x.start[of(p)+1]++
	}
	for i := 1; i < len(x.start); i++ {
		x.start[i] += x.start[i-1]
	}
	return x
}

func TestAcrossTheEdges(t *testing.T) {
	for name, try := range map[string]struct {
		place    [2]float32
		lat, lng float64
	}{
		"east of 180":           {[2]float32{-17, -179.99}, -17, 179.99},
		"west of 180":           {[2]float32{-17, 179.99}, -17, -179.99},
		"far north, a long way": {[2]float32{78, 16}, 78, 15.7},
		"over the north pole":   {[2]float32{89.97, 10}, 89.97, -170},
		"over the south pole":   {[2]float32{-89.97, -100}, -89.97, 80},
	} {
		if _, ok := small(try.place).lookup(try.lat, try.lng); !ok {
			t.Error(name)
		}
	}
	if _, ok := small([2]float32{0, 179}).lookup(0, -179); ok {
		t.Error("222 km is not near")
	}
}

func BenchmarkLookup(b *testing.B) {
	load()
	for b.Loop() {
		Lookup(31.6258, -7.9891)
	}
}

func BenchmarkLoad(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
