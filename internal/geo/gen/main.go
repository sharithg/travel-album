// Command gen makes internal/geo/places.bin.gz from a GeoNames dump
// (cities500.zip, or allCountries.zip for more villages), countryInfo.txt and,
// optionally, alternateNamesV2.zip for preferred English names. It reads them as
// data only; see the README.
package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// codes are the kinds of populated place kept. Left out: neighbourhoods (PPLX)
// and places that are historical, destroyed or abandoned.
var codes = map[string]bool{"PPL": true, "PPLA": true, "PPLA2": true, "PPLA3": true, "PPLA4": true,
	"PPLA5": true, "PPLC": true, "PPLG": true, "PPLL": true, "PPLS": true, "PPLF": true, "STLMT": true}

// A place with fewer people than this is kept only if it is the seat of a
// district, or known by name in many ways, which marks a village people visit.
const (
	minPeople = 500
	manyNames = 10
)

// corrections are positions GeoNames has wrong, by geonameid.
var corrections = map[int][2]float64{
	2262912: {38.80097, -9.37826}, // Sintra, Portugal: 36 km south in the dump
}

type place struct {
	id       int
	lat, lng float64
	pop      int
	country  string
	name     string
}

// lines calls fn with the tab-separated fields of each line of the file in a
// dump's zip, which shares the zip's name.
func lines(archive string, fn func([]string)) error {
	name := strings.TrimSuffix(filepath.Base(archive), ".zip") + ".txt"
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	f, err := z.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 1<<20), 1<<20)
	for s.Scan() {
		fn(strings.Split(s.Text(), "\t"))
	}
	return s.Err()
}

func usable(name string) bool {
	return name != "" && len(name) <= 60 && utf8.ValidString(name) &&
		strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func main() {
	all := flag.String("places", "", "cities500.zip or allCountries.zip")
	alternate := flag.String("names", "", "alternateNamesV2.zip (optional)")
	countries := flag.String("countries", "", "countryInfo.txt")
	out := flag.String("out", "internal/geo/places.bin.gz", "file to write")
	flag.Parse()

	var places []place
	err := lines(*all, func(f []string) {
		if len(f) < 19 || f[6] != "P" || !codes[f[7]] {
			return
		}
		id, err1 := strconv.Atoi(f[0])
		lat, err2 := strconv.ParseFloat(f[4], 64)
		lng, err3 := strconv.ParseFloat(f[5], 64)
		pop, _ := strconv.Atoi(f[14])
		if err1 != nil || err2 != nil || err3 != nil || !(math.Abs(lat) <= 90 && math.Abs(lng) <= 180) || !usable(f[1]) {
			return
		}
		if pop < minPeople && !strings.HasPrefix(f[7], "PPLA") && f[7] != "PPLC" && strings.Count(f[3], ",")+1 < manyNames {
			return
		}
		if c, ok := corrections[id]; ok {
			lat, lng = c[0], c[1]
		}
		places = append(places, place{id, lat, lng, max(pop, 0), f[8], f[1]})
	})
	if err != nil {
		log.Fatal(err)
	}

	// English names: the preferred one, if GeoNames marks one.
	wanted := make(map[int]int, len(places))
	for i, p := range places {
		wanted[p.id] = i
	}
	english := map[int]string{}
	readNames := func(f []string) {
		if len(f) < 8 || f[2] != "en" || f[4] != "1" || f[6] == "1" || f[7] == "1" || !usable(f[3]) {
			return
		}
		id, err := strconv.Atoi(f[1])
		if err != nil {
			return
		}
		if i, ok := wanted[id]; ok && english[i] == "" {
			english[i] = f[3]
		}
	}
	if *alternate != "" {
		if err := lines(*alternate, readNames); err != nil {
			log.Fatal(err)
		}
	}
	for i, name := range english {
		places[i].name = name
	}

	names := map[string]string{}
	info, err := os.ReadFile(*countries)
	if err != nil {
		log.Fatal(err)
	}
	for line := range strings.Lines(string(info)) {
		if f := strings.Split(line, "\t"); len(f) > 4 && len(f[0]) == 2 && f[0][0] != '#' && usable(f[4]) {
			names[f[0]] = f[4]
		}
	}

	cellOf := func(p place) int {
		return int(math.Floor(p.lat)+90)*1000 + int(math.Floor(p.lng)+180)
	}
	slices.SortFunc(places, func(a, b place) int {
		if c := cellOf(a) - cellOf(b); c != 0 {
			return c
		}
		if c := int(math.Round(a.lat*1e4)) - int(math.Round(b.lat*1e4)); c != 0 {
			return c
		}
		return a.id - b.id
	})

	var used []string
	number := map[string]int{}
	for _, p := range places {
		if _, ok := number[p.country]; !ok {
			number[p.country] = 0
			used = append(used, p.country)
		}
	}
	slices.Sort(used)
	if len(used) > 256 {
		log.Fatal("too many countries")
	}
	b := []byte("GEO1")
	b = binary.AppendUvarint(b, uint64(len(used)))
	for i, code := range used {
		number[code] = i
		if len(code) != 2 {
			code = "  " // a few places belong to no country
		}
		name := names[code]
		b = append(append(append(b, code...), byte(len(name))), name...)
	}
	b = binary.AppendUvarint(b, uint64(len(places)))
	var lat, lng int64
	for _, p := range places {
		a, o := int64(math.Round(p.lat*1e4)), int64(math.Round(p.lng*1e4))
		b = binary.AppendVarint(binary.AppendVarint(b, a-lat), o-lng)
		lat, lng = a, o
		pop := min(255, int(math.Round(8*math.Log2(float64(p.pop)+1))))
		b = append(append(b, byte(pop), byte(number[p.country]), byte(len(p.name))), p.name...)
	}

	var packed bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if _, err := io.Copy(zw, bytes.NewReader(b)); err != nil {
		log.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, packed.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d places, %d with a preferred English name, %d bytes packed, %d unpacked\n", len(places), len(english), packed.Len(), len(b))
}
