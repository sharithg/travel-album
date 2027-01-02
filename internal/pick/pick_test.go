package pick

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

var start = time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC)

// moment has n photos, gap apart.
func moment(day string, n int, gap time.Duration) Moment {
	m := Moment{Day: day, Cover: -1}
	for i := range n {
		at := start.Add(time.Duration(i) * gap)
		m.Photos = append(m.Photos, Photo{ID: fmt.Sprintf("%s-%d", day, i), TakenAt: &at})
	}
	return m
}

func total(picks [][]int) (n int) {
	for _, p := range picks {
		n += len(p)
	}
	return n
}

func TestCounts(t *testing.T) {
	for n, want := range map[int]int{0: 0, 1: 1, 3: 3, 4: 3, 9: 4, 25: 6, 100: 11, 1000: 12} {
		if got := len(Select(Story, []Moment{moment("a", n, time.Minute)})[0]); got != want {
			t.Errorf("story of %d: %d, want %d", n, got, want)
		}
	}
	if got := total(Select(Complete, []Moment{moment("a", 1000, time.Millisecond)})); got != 1000 {
		t.Error("complete leaves nothing out:", got)
	}
	// 200 photos over 8 days, three moments a day.
	var trip []Moment
	for d := range 8 {
		day := fmt.Sprint(d)
		trip = append(trip, moment(day, 12, time.Minute), moment(day, 8, time.Minute), moment(day, 5, time.Minute))
	}
	picks := Select(Highlights, trip)
	if n := total(picks); n < 20 || n > 40 {
		t.Error("highlights of 200:", n)
	}
	for d := range 8 {
		if total(picks[d*3:d*3+3]) == 0 {
			t.Error("day left out:", d)
		}
	}
	for i, p := range Select(Story, trip) {
		if len(p) == 0 {
			t.Error("story leaves a moment out:", i)
		}
	}
}

// A day's choice does not depend on the rest of the trip, so one day can be
// read on its own.
func TestDayStandsAlone(t *testing.T) {
	a, b, c := moment("a", 30, time.Minute), moment("a", 6, time.Minute), moment("b", 50, time.Minute)
	for _, mode := range Modes {
		all := Select(mode, []Moment{a, b, c})
		if !reflect.DeepEqual(all[:2], Select(mode, []Moment{a, b})) || !reflect.DeepEqual(all, Select(mode, []Moment{a, b, c})) {
			t.Error(mode, "differs")
		}
	}
}

func TestCoverAndSpread(t *testing.T) {
	m := moment("a", 100, time.Minute)
	m.Cover = 71
	got := Select(Story, []Moment{m})[0]
	if !slices.Contains(got, 71) || !slices.IsSorted(got) {
		t.Fatal(got)
	}
	if got[0] > 15 || got[len(got)-1] < 85 {
		t.Error("not spread:", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i]-got[i-1] > 20 {
			t.Error("gap:", got)
		}
	}
	// A day too small to share still shows the cover of its largest moment.
	small, big := moment("a", 2, time.Minute), moment("a", 5, time.Minute)
	small.Cover, big.Cover = 0, 3
	if p := Select(Highlights, []Moment{small, big}); len(p[0]) != 0 || !slices.Equal(p[1], []int{3}) {
		t.Error(p)
	}
}

func TestAlike(t *testing.T) {
	// One burst gives one photo: the cover.
	m := moment("a", 20, 100*time.Millisecond)
	m.Cover = 4
	if got := Select(Story, []Moment{m})[0]; !slices.Equal(got, []int{4}) {
		t.Error("burst:", got)
	}
	// A stored pair and close prints are passed over.
	m = moment("a", 3, time.Hour)
	m.Photos[0].Like = []string{m.Photos[1].ID}
	m.Photos[2].Hashed, m.Photos[0].Hashed = true, true
	if got := Select(Story, []Moment{m})[0]; !slices.Equal(got, []int{0}) {
		t.Error("pair and print:", got)
	}
	m.Photos[2].PHash, m.Photos[2].DHash = ^uint64(0), ^uint64(0)
	if got := Select(Story, []Moment{m})[0]; !slices.Equal(got, []int{0, 2}) {
		t.Error("different print:", got)
	}
}

func TestLargerAndUndated(t *testing.T) {
	m := moment("a", 30, time.Minute)
	m.Photos[2].Width, m.Photos[2].Height = 4000, 3000
	if got := Select(Story, []Moment{m})[0]; !slices.Contains(got, 2) {
		t.Error("the larger picture of its stretch:", got)
	}
	for i := range m.Photos {
		m.Photos[i].TakenAt = nil
	}
	if got := Select(Story, []Moment{m})[0]; len(got) != 7 {
		t.Error("undated:", got)
	}
}

// sharpened is a moment of frames two minutes apart, of sharpness sharp(i).
func sharpened(n int, sharp func(int) float64) Moment {
	m := moment("a", n, 2*time.Minute)
	for i := range m.Photos {
		m.Photos[i].Sharpness = sharp(i)
	}
	return m
}

func favour(m Moment, ks ...int) Moment {
	m.Photos = slices.Clone(m.Photos)
	for _, k := range ks {
		m.Photos[k].Favourite = true
	}
	return m
}

func TestBlur(t *testing.T) {
	// Every other frame is blurred: none of those is taken.
	m := sharpened(40, func(i int) float64 {
		if i%2 == 0 {
			return .008
		}
		return .07
	})
	m.Cover = 0 // the default cover is a blurred frame
	got := Select(Story, []Moment{m})[0]
	if len(got) != 8 || slices.ContainsFunc(got, func(k int) bool { return k%2 == 0 }) {
		t.Error("blurred taken:", got)
	}
	// Blurred with nothing else in its own stretch, but a sharp one just before.
	lone := moment("a", 13, time.Second)
	for i, sec := range []int{0, 120, 240, 241, 242, 360, 480, 600, 601, 602, 720, 840, 960} {
		at := start.Add(time.Duration(sec) * time.Second)
		lone.Photos[i].TakenAt, lone.Photos[i].Sharpness = &at, .6
	}
	lone.Photos[6].Sharpness = .1
	if got := Select(Story, []Moment{lone})[0]; len(got) != 5 || slices.Contains(got, 6) {
		t.Error("lone blurred frame:", got)
	}
	// A moment that is soft all through is not shut out, nor is an evening of it
	// beside a crisp afternoon.
	soft := sharpened(40, func(int) float64 { return .008 })
	if got := Select(Story, []Moment{soft})[0]; len(got) != 8 {
		t.Error("soft moment:", got)
	}
	half := sharpened(40, func(i int) float64 {
		if i < 20 {
			return .07
		}
		return .02
	})
	if got := Select(Story, []Moment{half})[0]; got[len(got)-1] < 30 {
		t.Error("night shut out:", got)
	}
	// Unknown is not blurred, and blurred is better than nothing.
	one := sharpened(1, func(int) float64 { return .001 })
	if got := Select(Story, []Moment{one})[0]; len(got) != 1 {
		t.Error(got)
	}
}

func TestFavourites(t *testing.T) {
	// All of them in Story, alike or blurred, whatever the count would be.
	m := sharpened(100, func(int) float64 { return .07 })
	m.Photos[51].Sharpness = .001
	m.Photos[50].Like = []string{m.Photos[51].ID}
	m = favour(m, 50, 51, 52, 53)
	got := Select(Story, []Moment{m})[0]
	for _, k := range []int{50, 51, 52, 53} {
		if !slices.Contains(got, k) {
			t.Error("favourite left out:", k, got)
		}
	}
	if len(got) != 11 || got[0] > 15 || got[len(got)-1] < 85 {
		t.Error("the rest not spread:", got)
	}
	// Many: up to the cap, spread over the moment, nothing else.
	var all []int
	for k := 0; k < 100; k += 2 {
		all = append(all, k)
	}
	got = Select(Story, []Moment{favour(m, all...)})[0]
	if len(got) != 24 || got[0] > 10 || got[len(got)-1] < 90 {
		t.Error("capped:", got)
	}
	// Highlights: favourites lead, every day is covered, 5 a day at most.
	var trip []Moment
	for d := range 8 {
		day := fmt.Sprint(d)
		a, b := moment(day, 20, time.Minute), moment(day, 4, time.Minute)
		a.Cover, b.Cover = 0, 0
		trip = append(trip, a, b)
	}
	trip[1] = favour(trip[1], 2) // day 0: one favourite, in the small moment
	var many []int
	for k := range 20 {
		many = append(many, k)
	}
	trip[2] = favour(trip[2], many...) // day 1: very many
	picks := Select(Highlights, trip)
	if !slices.Contains(picks[1], 2) {
		t.Error("favourite does not lead:", picks[:2])
	}
	if n := len(picks[2]) + len(picks[3]); n != 5 {
		t.Error("very many:", n)
	}
	for d := range 8 {
		if total(picks[d*2:d*2+2]) == 0 {
			t.Error("day left out:", d)
		}
	}
	if got := total(Select(Complete, trip)); got != 8*24 {
		t.Error("complete:", got)
	}
}

func blank(m Moment, ks ...int) Moment {
	m.Photos = slices.Clone(m.Photos)
	for _, k := range ks {
		m.Photos[k].Blank = true
	}
	return m
}

func TestBlank(t *testing.T) {
	// The black cover is passed over in both shorter modes, and left in Complete.
	m := blank(moment("a", 3, time.Hour), 1)
	m.Cover = 1
	for mode, want := range map[Mode]int{Highlights: 1, Story: 2, Complete: 3} {
		got := Select(mode, []Moment{m})[0]
		if len(got) != want || mode != Complete && slices.Contains(got, 1) {
			t.Error(mode, "cover:", got)
		}
	}
	// Even as the largest of its stretch, and with fewer shown than are due.
	m = blank(moment("a", 30, time.Minute), 2, 3, 4, 5, 6, 7, 8, 9, 10, 11)
	m.Photos[2].Width, m.Photos[2].Height = 4000, 3000
	if got := Select(Story, []Moment{m})[0]; len(got) != 7 || slices.ContainsFunc(got, func(k int) bool { return m.Photos[k].Blank }) {
		t.Error("among others:", got)
	}
	var most []int
	for k := 1; k < 20; k++ {
		most = append(most, k)
	}
	if got := Select(Story, []Moment{blank(moment("a", 20, time.Minute), most...)})[0]; !slices.Equal(got, []int{0}) {
		t.Error("one good picture:", got)
	}
	// Nothing else: one, the cover if there is one.
	m = blank(moment("a", 3, time.Hour), 0, 1, 2)
	m.Cover = 2
	for _, mode := range []Mode{Highlights, Story} {
		if got := Select(mode, []Moment{m})[0]; !slices.Equal(got, []int{2}) {
			t.Error(mode, "all blank:", got)
		}
	}
	m.Cover = -1
	if got := Select(Story, []Moment{m})[0]; !slices.Equal(got, []int{0}) {
		t.Error("all blank, no cover:", got)
	}
	// A favourite is honoured, blank or not.
	m = favour(blank(moment("a", 20, time.Minute), 7), 7)
	for _, mode := range []Mode{Highlights, Story} {
		if got := Select(mode, []Moment{m})[0]; !slices.Contains(got, 7) {
			t.Error(mode, "favourite:", got)
		}
	}
}

func TestBlankHighlights(t *testing.T) {
	var all []int
	for k := range 40 {
		all = append(all, k)
	}
	dark := blank(moment("a", 40, time.Minute), all...)
	small := moment("a", 2, time.Minute)
	// The larger moment is all blank: it takes no place, nor adds to the count.
	if p := Select(Highlights, []Moment{dark, small}); len(p[0]) != 0 || len(p[1]) != 1 {
		t.Error("blank moment took a place:", p)
	}
	// Also when what there is to show is in no moment.
	loose := small
	loose.Loose = true
	if p := Select(Highlights, []Moment{dark, loose}); len(p[0]) != 0 || len(p[1]) != 1 {
		t.Error("loose:", p)
	}
	// A favourite in it still counts.
	if p := Select(Highlights, []Moment{favour(dark, 5), small}); !slices.Equal(p[0], []int{5}) {
		t.Error("favourite:", p)
	}
	// A day of nothing else is covered by one, and other days are as before.
	other := moment("b", 20, time.Minute)
	p := Select(Highlights, []Moment{dark, dark, other})
	if total(p[:2]) != 1 || !reflect.DeepEqual(p[2], Select(Highlights, []Moment{other})[0]) {
		t.Error("blank day:", p)
	}
}

// A picture that scores 0 without being blank, or has not been looked at, is
// chosen as before.
func TestSoftIsNotBlank(t *testing.T) {
	m := sharpened(3, func(i int) float64 { return []float64{.07, 0, .07}[i] })
	m.Cover = 1
	if got := Select(Story, []Moment{m})[0]; !slices.Equal(got, []int{0, 1, 2}) {
		t.Error(got)
	}
	if got := Select(Highlights, []Moment{m})[0]; !slices.Equal(got, []int{1}) {
		t.Error("cover:", got)
	}
}
