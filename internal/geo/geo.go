// Package geo names the place a position is in, from a list built into the
// program. Nothing about a position leaves the machine.
//
// The list is from GeoNames (https://www.geonames.org), licensed CC BY 4.0.
// internal/geo/gen makes places.bin.gz; see the README.
package geo

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"strings"
	"sync"
)

//go:embed places.bin.gz
var data []byte

// Place is a named town, city or village.
type Place struct {
	Name        string
	Country     string // "Morocco"
	CountryCode string // "MA"
}

const (
	// A place reaches as far as its built-up area, guessed from its population.
	reachPerRootPerson = 0.012 // km
	maxReach           = 20.0  // km
	// maxBeyond is how far outside that a position still takes the name.
	maxBeyond = 8.0 // km
	maxSearch = maxReach + maxBeyond

	kmPerDegree = 111.195
	columns     = 360
	rows        = 180
)

type entry struct {
	lat, lng float32
	name     uint32 // offset in names
	length   uint8
	country  uint8
	pop      uint8 // 8*log2(population+1)
}

type index struct {
	countries [][2]string // code, name
	places    []entry     // sorted by cell
	names     string
	start     []uint32 // first place of each one-degree cell, and the end
}

var load = sync.OnceValue(func() *index {
	x, err := parse(data)
	if err != nil {
		panic("geo: embedded place list: " + err.Error())
	}
	return x
})

// cell is the one-degree square a position is in.
func cell(lat, lng float64) (row, col int) {
	row = min(max(int(math.Floor(lat))+90, 0), rows-1)
	col = ((int(math.Floor(lng))+180)%columns + columns) % columns
	return row, col
}

// parse reads the format written by gen: gzipped, "GEO1", the countries, then
// the places sorted by cell, each as the difference in position from the one
// before in units of 1e-4 degrees, a population byte, a country and a name.
func parse(gz []byte) (*index, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	bad := false
	take := func(n int) []byte {
		if bad || n < 0 || n > len(b) {
			bad = true
			return make([]byte, max(0, min(n, 256)))
		}
		v := b[:n]
		b = b[n:]
		return v
	}
	uvarint := func() uint64 {
		v, n := binary.Uvarint(b)
		take(n)
		return v
	}
	varint := func() int64 {
		v, n := binary.Varint(b)
		take(n)
		return v
	}
	if string(take(4)) != "GEO1" {
		return nil, errors.New("unknown format")
	}
	x := &index{start: make([]uint32, rows*columns+1)}
	for range min(uvarint(), 256) {
		code := string(take(2))
		x.countries = append(x.countries, [2]string{code, string(take(int(take(1)[0])))})
	}
	n := int(uvarint())
	if bad || n < 0 || n > len(b) {
		return nil, errors.New("bad header")
	}
	x.places = make([]entry, n)
	var names strings.Builder
	names.Grow(len(b) / 2)
	var lat, lng int64
	for i := range x.places {
		lat += varint()
		lng += varint()
		head := take(3)
		name := take(int(head[2]))
		if bad || int(head[1]) >= len(x.countries) {
			return nil, errors.New("truncated")
		}
		x.places[i] = entry{lat: float32(float64(lat) / 1e4), lng: float32(float64(lng) / 1e4),
			name: uint32(names.Len()), length: head[2], country: head[1], pop: head[0]}
		names.Write(name)
		row, col := cell(float64(lat)/1e4, float64(lng)/1e4)
		x.start[row*columns+col+1]++
	}
	for i := 1; i < len(x.start); i++ {
		x.start[i] += x.start[i-1]
	}
	x.names = strings.Clone(names.String())
	return x, nil
}

// distance is the great-circle distance in kilometres.
func distance(lat1, lng1, lat2, lng2 float64) float64 {
	const rad = math.Pi / 180
	a := math.Sin((lat2 - lat1) * rad / 2)
	b := math.Sin((lng2 - lng1) * rad / 2)
	h := a*a + math.Cos(lat1*rad)*math.Cos(lat2*rad)*b*b
	return 2 * 6371 * math.Asin(min(1, math.Sqrt(h)))
}

// Distance is the distance between two positions in kilometres.
func Distance(lat1, lng1, lat2, lng2 float64) float64 { return distance(lat1, lng1, lat2, lng2) }

// Lookup names the place at a position. It weighs how near each place is
// against how large it is, so that a position in a city gets the city rather
// than a small place inside it. It reports false far from anywhere: better no
// name than a misleading one.
func Lookup(lat, lng float64) (Place, bool) {
	if !(math.Abs(lat) <= 90 && math.Abs(lng) <= 180) {
		return Place{}, false
	}
	return load().lookup(lat, lng)
}

func (x *index) lookup(lat, lng float64) (Place, bool) {
	const span = maxSearch / kmPerDegree
	low, _ := cell(lat-span, lng)
	high, _ := cell(lat+span, lng)
	// Degrees of longitude shrink towards the poles, where all of them are near.
	first, count := 0, columns
	if widest := math.Abs(lat) + span; widest < 89 {
		wide := span / math.Cos(widest*math.Pi/180)
		from := int(math.Floor(lng - wide))
		if n := int(math.Floor(lng+wide)) - from + 1; n < columns {
			_, first = cell(lat, float64(from))
			count = n
		}
	}
	best, score := -1, maxBeyond
	for row := low; row <= high; row++ {
		for k := range count {
			c := row*columns + (first+k)%columns
			for i := x.start[c]; i < x.start[c+1]; i++ {
				p := &x.places[i]
				d := distance(lat, lng, float64(p.lat), float64(p.lng))
				if d > maxSearch {
					continue
				}
				people := math.Exp2(float64(p.pop)/8) - 1
				if s := d - min(maxReach, reachPerRootPerson*math.Sqrt(people)); s <= score {
					best, score = int(i), s
				}
			}
		}
	}
	if best < 0 {
		return Place{}, false
	}
	p := x.places[best]
	c := x.countries[p.country]
	return Place{Name: x.names[p.name : p.name+uint32(p.length)], CountryCode: c[0], Country: c[1]}, true
}
