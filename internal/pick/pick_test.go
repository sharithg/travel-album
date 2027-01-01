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
