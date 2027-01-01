// Package pick chooses which photos the slideshow's shorter modes show. It is
// pure: no files, database or network, and the same photos always give the same
// choice.
//
// How a choice is made:
//
//   - How many. Story takes from every moment: all of up to 3 photos, then the
//     square root of the moment's size plus one, up to 12. Highlights gives each
//     day one photo for every 8 it has, up to 5, shared between its moments by
//     size, so a moment may have none.
//   - Which. The moment's cover first. The moment's time is then cut into as
//     many equal stretches as there are photos to take, and from each stretch
//     without one comes the largest picture nearest its middle. Stretches with
//     nothing in them are made up with the pictures furthest in time from those
//     taken.
//   - Never two alike: not a pair the duplicate check knows, not two frames
//     taken within two seconds, not two whose prints are close. So a moment of
//     one burst gives one photo, however many it was due.
//
// Nothing here removes a photo: Complete shows them all.
package pick

import (
	"math"
	"math/bits"
	"slices"
	"time"

	"travel-album/internal/match"
)

// Mode is how much of a trip a slideshow shows.
type Mode string

const (
	Highlights Mode = "highlights"
	Story      Mode = "story"
	Complete   Mode = "complete"
)

// Modes lists them, shortest first.
var Modes = []Mode{Highlights, Story, Complete}

// Photo is what choosing needs to know of a photo.
type Photo struct {
	ID            string
	TakenAt       *time.Time
	Width, Height int // 0 = not known
	// Hashed says PHash and DHash tell something about the picture.
	Hashed       bool
	PHash, DHash uint64
	Like         []string // photos the duplicate check pairs with this one
}

// Moment is the photos of one moment, or of a day's photos in none.
type Moment struct {
	Day    string
	Loose  bool // not a moment: ranks behind the moments of its day
	Cover  int  // index of the cover, or -1
	Photos []Photo
}

const (
	storyAll       = 3  // moments of this size or less are shown whole
	storyMost      = 12 // photos of one moment in Story
	highlightEvery = 8  // photos of a day for each highlight
	highlightMost  = 5  // highlights of one day

	burst = 2 * time.Second // frames this close are the same shot
	soon  = time.Minute     // within this, looser prints count as alike
)

// Select returns, for each moment, the indexes of the photos the mode shows, in
// the order given, which should be the order they were taken. A moment's choice
// depends only on the moments of its day.
func Select(mode Mode, moments []Moment) [][]int {
	out := make([][]int, len(moments))
	switch mode {
	case Highlights:
		days := map[string][]int{}
		for i, m := range moments {
			days[m.Day] = append(days[m.Day], i)
		}
		for _, list := range days {
			for i, n := range highlightShares(moments, list) {
				out[list[i]] = choose(moments[list[i]], n)
			}
		}
	case Story:
		for i, m := range moments {
			out[i] = choose(m, storyCount(len(m.Photos)))
		}
	default:
		for i, m := range moments {
			for k := range m.Photos {
				out[i] = append(out[i], k)
			}
		}
	}
	return out
}

func storyCount(n int) int {
	if n <= storyAll {
		return n
	}
	return min(storyMost, int(math.Ceil(math.Sqrt(float64(n))))+1)
}

// highlightShares divides a day's highlights between its moments: one each to
// the largest while they last, then by size.
func highlightShares(moments []Moment, day []int) []int {
	size := func(i int) int { return len(moments[day[i]].Photos) }
	total := 0
	order := make([]int, len(day))
	for i := range day {
		order[i] = i
		total += size(i)
	}
	budget := min(total, highlightMost, (total+highlightEvery-1)/highlightEvery)
	loose := func(i int) int {
		if moments[day[i]].Loose {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if d := loose(a) - loose(b); d != 0 {
			return d
		}
		return size(b) - size(a)
	})
	share := make([]int, len(day))
	for _, i := range order {
		if budget > 0 && size(i) > 0 {
			share[i] = 1
			budget--
		}
	}
	for ; budget > 0; budget-- {
		best := -1
		for _, i := range order {
			// The largest size per photo already given, counting the next.
			if share[i] < size(i) && (best < 0 || size(i)*(share[best]+1) > size(best)*(share[i]+1)) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		share[best]++
	}
	return share
}

// choose takes up to n photos of a moment.
func choose(m Moment, n int) []int {
	if n <= 0 || len(m.Photos) == 0 {
		return nil
	}
	at := positions(m.Photos)
	var taken []int
	fits := func(k int) bool {
		return !slices.ContainsFunc(taken, func(t int) bool { return t == k || alike(m.Photos[t], m.Photos[k]) })
	}
	if m.Cover >= 0 && m.Cover < len(m.Photos) {
		taken = append(taken, m.Cover)
	}

	first, last := at[0], at[len(at)-1]
	stretch := (last - first) / float64(n)
	of := func(k int) int {
		if stretch <= 0 {
			return 0
		}
		return min(n-1, int((at[k]-first)/stretch))
	}
	for s := 0; s < n && len(taken) < n; s++ {
		if slices.ContainsFunc(taken, func(k int) bool { return of(k) == s }) {
			continue
		}
		middle := first + (float64(s)+.5)*stretch
		best := -1
		for k := range m.Photos {
			if of(k) != s || !fits(k) {
				continue
			}
			if best < 0 || size(m.Photos[k]) > size(m.Photos[best]) ||
				size(m.Photos[k]) == size(m.Photos[best]) && math.Abs(at[k]-middle) < math.Abs(at[best]-middle) {
				best = k
			}
		}
		if best >= 0 {
			taken = append(taken, best)
		}
	}
	for len(taken) < n {
		best, far := -1, 0.0
		for k := range m.Photos {
			if !fits(k) {
				continue
			}
			near := math.Inf(1)
			for _, t := range taken {
				near = min(near, math.Abs(at[k]-at[t]))
			}
			if best < 0 || near > far || near == far && size(m.Photos[k]) > size(m.Photos[best]) {
				best, far = k, near
			}
		}
		if best < 0 {
			break
		}
		taken = append(taken, best)
	}
	slices.Sort(taken)
	return taken
}

// positions places photos along their moment: by time when every one has it,
// otherwise by their order.
func positions(photos []Photo) []float64 {
	at := make([]float64, len(photos))
	dated := !slices.ContainsFunc(photos, func(p Photo) bool { return p.TakenAt == nil })
	for i, p := range photos {
		at[i] = float64(i)
		if dated {
			at[i] = p.TakenAt.Sub(*photos[0].TakenAt).Seconds()
		}
	}
	if dated && at[len(at)-1] <= at[0] {
		for i := range at {
			at[i] = float64(i)
		}
	}
	return at
}

// size is a picture's area in half megapixels, so that a few rows of pixels
// decide nothing.
func size(p Photo) int { return p.Width * p.Height / 500_000 }

func alike(a, b Photo) bool {
	if slices.Contains(a.Like, b.ID) || slices.Contains(b.Like, a.ID) {
		return true
	}
	apart := time.Duration(math.MaxInt64)
	if a.TakenAt != nil && b.TakenAt != nil {
		apart = a.TakenAt.Sub(*b.TakenAt).Abs()
	}
	if apart < burst {
		return true
	}
	if !a.Hashed || !b.Hashed {
		return false
	}
	if bits.OnesCount64(a.PHash^b.PHash) <= 6 && bits.OnesCount64(a.DHash^b.DHash) <= 8 {
		return true
	}
	return apart <= soon && match.Near(
		match.Print{PHash: a.PHash, DHash: a.DHash, Width: max(1, a.Width), Height: max(1, a.Height)},
		match.Print{PHash: b.PHash, DHash: b.DHash, Width: max(1, b.Width), Height: max(1, b.Height)})
}
