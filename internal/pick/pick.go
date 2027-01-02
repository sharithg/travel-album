// Package pick chooses which photos the slideshow's shorter modes show. It is
// pure: no files, database or network, and the same photos always give the same
// choice.
//
// How a choice is made:
//
//   - How many. Story takes from every moment: all of up to 3 photos, then the
//     square root of the moment's size plus one, up to 12; a moment with more
//     favourites than that takes them all, up to 24. Highlights gives each day
//     one photo for every 8 it has, up to 5, or one for each favourite if that is
//     more, still up to 5. So every day is covered and the total stays short:
//     with very many favourites, 5 a day.
//   - Favourites first, in both. Highlights shares a day's photos between the
//     moments with favourites before any other. A moment with more favourites
//     than it may show gives those spread over its time. Two favourites that
//     look alike are both taken: the person chose them.
//   - Then the moment's cover, if there is room for it.
//   - Then the rest. The moment's time is cut into as many equal stretches as
//     there are photos to take, and from the stretches without one comes a
//     picture: the largest, then one that looks unlike those taken, then the one
//     nearest the middle. Stretches with nothing to give are made up with the
//     pictures furthest in time from those taken.
//   - Blur. A picture much less sharp than another taken within a stretch's
//     length of it is passed over, the cover too. Sharpness is only ever compared
//     like this, between neighbours in one moment, so that a night of soft
//     pictures is not shut out. A blurred picture is still taken rather than show
//     less than is due.
//   - Blank. A picture with nothing to see, such as one taken with the lens
//     covered, is passed over, the cover too, even if that shows less than is
//     due. One is taken only from a moment that would otherwise show nothing:
//     the cover, or else the first. In Highlights a blank picture counts for
//     nothing in sharing a day out, so a moment of them takes no place unless
//     the whole day is blank, and then the day gives one. A blank favourite is
//     a favourite like any other. A picture not yet looked at is not blank.
//   - Never two alike, favourites apart: not a pair the duplicate check knows,
//     not two frames taken within two seconds, not two whose prints are close. So
//     a moment of one burst gives one photo, however many it was due.
//
// Nothing here removes a photo: Complete shows them all.
package pick

import (
	"cmp"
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
	Favourite    bool     // the person marked it
	Sharpness    float64  // match.Sharpness; 0 = not known, and never held against it
	Blank        bool     // there is nothing to see in it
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
	favouriteMost  = 24 // favourites of one moment in Story

	blurred = 0.4 // under this much of the sharpest nearby is clearly blurred
	unalike = 28  // bits of both hashes apart at which two pictures look different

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
			out[i] = choose(m, max(storyCount(len(m.Photos)), min(favourites(m), favouriteMost)))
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

func favourites(m Moment) (n int) {
	for _, p := range m.Photos {
		if p.Favourite {
			n++
		}
	}
	return n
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
	// A moment's size is of the photos worth showing.
	sizes := make([]int, len(day))
	size := func(i int) int { return sizes[i] }
	total, marked := 0, 0
	favs := make([]int, len(day))
	order := make([]int, len(day))
	for i := range day {
		order[i] = i
		for _, p := range moments[day[i]].Photos {
			if !p.Blank || p.Favourite {
				sizes[i]++
			}
		}
		total += size(i)
		favs[i] = favourites(moments[day[i]])
		marked += favs[i]
	}
	budget := max(min(total, highlightMost, (total+highlightEvery-1)/highlightEvery), min(marked, highlightMost))
	if total == 0 { // a day with nothing but blanks is still covered
		for i := range day {
			sizes[i] = len(moments[day[i]].Photos)
			budget = max(budget, min(1, sizes[i]))
		}
	}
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
	// A favourite each to the moments that have most, then the others they have.
	first := slices.Clone(order)
	slices.SortStableFunc(first, func(a, b int) int {
		if d := loose(a) - loose(b); d != 0 {
			return d
		}
		return favs[b] - favs[a]
	})
	for given := true; given && budget > 0; {
		given = false
		for _, i := range first {
			if budget > 0 && share[i] < favs[i] {
				share[i]++
				budget--
				given = true
			}
		}
	}
	for _, i := range order {
		if budget > 0 && share[i] == 0 && size(i) > 0 {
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
	first, last := at[0], at[len(at)-1]
	stretch := (last - first) / float64(n)
	of := func(k int) int {
		if stretch <= 0 {
			return 0
		}
		return min(n-1, int((at[k]-first)/stretch))
	}
	// at is in order, so the neighbours of k are the run either side of it.
	soft := make([]bool, len(m.Photos))
	for k, p := range m.Photos {
		near := func(j int) bool { return j >= 0 && j < len(at) && math.Abs(at[j]-at[k]) <= stretch }
		for _, by := range []int{-1, 1} {
			for j := k + by; p.Sharpness > 0 && !soft[k] && near(j); j += by {
				soft[k] = p.Sharpness < blurred*m.Photos[j].Sharpness
			}
		}
	}

	var taken []int
	has := func(k int) bool { return slices.Contains(taken, k) }
	fits := func(k int) bool {
		return !m.Photos[k].Blank && !has(k) && !slices.ContainsFunc(taken, func(t int) bool { return alike(m.Photos[t], m.Photos[k]) })
	}
	sharp := func(k int) bool { return !soft[k] && fits(k) }
	marked := func(k int) bool { return m.Photos[k].Favourite && !has(k) }
	// different is 1 for a picture that looks unlike all those taken.
	different := func(k int) int {
		p := m.Photos[k]
		for _, t := range taken {
			q := m.Photos[t]
			if p.Hashed && q.Hashed && bits.OnesCount64(p.PHash^q.PHash)+bits.OnesCount64(p.DHash^q.DHash) < unalike {
				return 0
			}
		}
		return 1
	}

	// spread gives the stretches with nothing taken a photo each, evenly if
	// there are more of them than places left.
	spread := func(may func(int) bool) {
		// The stretches that can give one and have none.
		offers := make([]bool, n)
		for k := range m.Photos {
			offers[of(k)] = offers[of(k)] || may(k)
		}
		for _, k := range taken {
			offers[of(k)] = false
		}
		var empty []int
		for s, o := range offers {
			if o {
				empty = append(empty, s)
			}
		}
		if left := n - len(taken); left < len(empty) {
			some := make([]int, max(0, left))
			for i := range some {
				some[i] = empty[(2*i+1)*len(empty)/(2*len(some))]
			}
			empty = some
		}
		for _, s := range empty {
			middle := first + (float64(s)+.5)*stretch
			best, bestSize, bestDifferent, bestFar := -1, 0, 0, 0.0
			for k := range m.Photos {
				if of(k) != s || !may(k) {
					continue
				}
				z, d, far := size(m.Photos[k]), different(k), math.Abs(at[k]-middle)
				if best < 0 || cmp.Or(cmp.Compare(z, bestSize), cmp.Compare(d, bestDifferent), cmp.Compare(bestFar, far)) > 0 {
					best, bestSize, bestDifferent, bestFar = k, z, d, far
				}
			}
			if best >= 0 {
				taken = append(taken, best)
			}
		}
	}
	// fill makes up the number with the pictures furthest from those taken.
	fill := func(may func(int) bool) {
		for len(taken) < n {
			best, far := -1, 0.0
			for k := range m.Photos {
				if !may(k) {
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
				return
			}
			taken = append(taken, best)
		}
	}

	if favourites(m) > n {
		spread(marked)
		fill(marked)
	} else {
		for k, p := range m.Photos {
			if p.Favourite {
				taken = append(taken, k)
			}
		}
		if c := m.Cover; c >= 0 && c < len(m.Photos) && len(taken) < n && sharp(c) {
			taken = append(taken, c)
		}
		spread(sharp)
		fill(sharp)
		fill(fits)
	}
	// A blank picture only where there is nothing else.
	if len(taken) == 0 {
		k := 0
		if c := m.Cover; c >= 0 && c < len(m.Photos) {
			k = c
		}
		taken = append(taken, k)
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
