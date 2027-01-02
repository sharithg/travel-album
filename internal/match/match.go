// Package match decides whether two pictures are the same one, from a small
// fingerprint of each. It is pure: no files, database or network.
package match

import (
	"image"
	"math"
	"math/bits"
	"slices"
	"time"
)

// Side is the long and short side of the square the picture is squashed into
// before it is fingerprinted.
const Side = 128

const (
	chromaSide = 16
	// ThumbLen is the length of Print.Thumb: Side² brightness values, then two
	// colour channels on a coarser grid.
	ThumbLen = Side*Side + 2*chromaSide*chromaSide
)

// Print is what is known about one copy of a picture.
type Print struct {
	SHA256, MD5 string // of the original file; "" = not known

	Width, Height       int    // of the copy the album holds, upright
	Bytes               int64  // of the copy the album holds
	SrcWidth, SrcHeight int    // of the original, upright
	SrcBytes            int64  // of the original
	SrcFormat           string // of the original: "jpeg", "png"…; "" = not known

	TakenAt *time.Time

	// The rest is filled by Look; Thumb is nil for a picture that cannot be
	// decoded, which then matches only by its file.
	PHash, DHash uint64
	Thumb        []byte
	LowDetail    bool

	Sharpness float64 // see Sharpness; 0 = nothing to judge by. Not used in matching.
}

// Look fingerprints a picture already squashed to Side×Side and turned upright.
func (p *Print) Look(img *image.RGBA) {
	t := make([]byte, ThumbLen)
	for y := range Side {
		for x := range Side {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			t[y*Side+x] = byte((299*r + 587*g + 114*b + 500) / 1000)
		}
	}
	const cell = Side / chromaSide
	for cy := range chromaSide {
		for cx := range chromaSide {
			var cb, cr float64
			for y := cy * cell; y < (cy+1)*cell; y++ {
				for x := cx * cell; x < (cx+1)*cell; x++ {
					i := img.PixOffset(x, y)
					r, g, b := float64(img.Pix[i]), float64(img.Pix[i+1]), float64(img.Pix[i+2])
					cb += -0.168736*r - 0.331264*g + 0.5*b
					cr += 0.5*r - 0.418688*g - 0.081312*b
				}
			}
			o := Side*Side + cy*chromaSide + cx
			t[o] = clamp(128 + cb/(cell*cell))
			t[o+chromaSide*chromaSide] = clamp(128 + cr/(cell*cell))
		}
	}
	p.Thumb = t
	luma := t[:Side*Side]
	p.PHash, p.DHash = phash(luma), dhash(luma)
	p.LowDetail = lowDetail(luma)
}

func clamp(v float64) byte { return byte(max(0, min(255, math.Round(v)))) }

// shrink averages the Side×Side brightness down to w×h.
func shrink(luma []byte, w, h int) []float64 {
	out := make([]float64, w*h)
	for y := range h {
		y0, y1 := y*Side/h, (y+1)*Side/h
		for x := range w {
			x0, x1 := x*Side/w, (x+1)*Side/w
			sum := 0
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					sum += int(luma[sy*Side+sx])
				}
			}
			out[y*w+x] = float64(sum) / float64((y1-y0)*(x1-x0))
		}
	}
	return out
}

// cosines[u][x] is the DCT-II basis for 32 samples.
var cosines = func() (c [8][32]float64) {
	for u := range 8 {
		for x := range 32 {
			c[u][x] = math.Cos(float64((2*x+1)*u) * math.Pi / 64)
		}
	}
	return c
}()

// phash is the signs, about their median, of the 64 lowest frequencies of a
// 32×32 copy.
func phash(luma []byte) (h uint64) {
	s := shrink(luma, 32, 32)
	var rows [32][8]float64
	for y := range 32 {
		for u := range 8 {
			for x := range 32 {
				rows[y][u] += s[y*32+x] * cosines[u][x]
			}
		}
	}
	var c [64]float64
	for v := range 8 {
		for u := range 8 {
			for y := range 32 {
				c[v*8+u] += rows[y][u] * cosines[v][y]
			}
		}
	}
	sorted := slices.Sorted(slices.Values(c[1:])) // the first is just brightness
	median := sorted[len(sorted)/2]
	for i, v := range c {
		if v > median {
			h |= 1 << i
		}
	}
	return h
}

// dhash says, for a 9×8 copy, whether each pixel is darker than the next.
func dhash(luma []byte) (h uint64) {
	s := shrink(luma, 9, 8)
	for y := range 8 {
		for x := range 8 {
			if s[y*9+x] < s[y*9+x+1] {
				h |= 1 << (y*8 + x)
			}
		}
	}
	return h
}

// Limits below which a picture says too little to be skipped unasked.
const (
	minContrast = 16.0 // standard deviation of brightness
	maxFlat     = 0.55 // share of small blocks with hardly any detail
	maxOneTone  = 0.50 // share of pixels in the commonest narrow band of brightness
)

// Detail measures how much a Side×Side brightness picture has to tell.
func Detail(luma []byte) (contrast, flat, oneTone float64) {
	var hist [256]int
	var sum, sq float64
	for _, v := range luma {
		hist[v]++
		sum += float64(v)
		sq += float64(v) * float64(v)
	}
	n := float64(len(luma))
	contrast = math.Sqrt(max(0, sq/n-(sum/n)*(sum/n)))
	const block = 8
	blocks, quiet := 0, 0
	for by := 0; by+block <= Side; by += block {
		for bx := 0; bx+block <= Side; bx += block {
			var s, q float64
			for y := by; y < by+block; y++ {
				for x := bx; x < bx+block; x++ {
					v := float64(luma[y*Side+x])
					s += v
					q += v * v
				}
			}
			const m = block * block
			blocks++
			if q/m-(s/m)*(s/m) < 12 { // deviation under about 3.5
				quiet++
			}
		}
	}
	best, run := 0, 0
	for i, c := range hist {
		run += c
		if i >= 9 {
			run -= hist[i-9]
		}
		best = max(best, run)
	}
	return contrast, float64(quiet) / float64(blocks), float64(best) / n
}

func lowDetail(luma []byte) bool {
	contrast, flat, one := Detail(luma)
	return contrast < minContrast || flat > maxFlat || one > maxOneTone
}

// Distances are the measured differences between two prints.
type Distances struct {
	Aspect       float64 // relative difference of width/height
	PHash, DHash int     // differing bits, of 64
	Mean         float64 // mean brightness difference, overall shift removed
	Block        float64 // the worst small area's mean difference
	// Spike is how far that area stands out: resizing and recompression spread
	// their differences, something that moved does not.
	Spike  float64
	Shift  float64 // overall brightness shift
	Colour float64 // mean colour difference
}

const blockSide = 4

// Measure compares two prints that both have a Thumb.
func Measure(a, b Print) Distances {
	d := Distances{
		Aspect: aspect(a, b),
		PHash:  bits.OnesCount64(a.PHash ^ b.PHash),
		DHash:  bits.OnesCount64(a.DHash ^ b.DHash),
	}
	shift := 0
	for i := range Side * Side {
		shift += int(a.Thumb[i]) - int(b.Thumb[i])
	}
	mid := float64(shift) / (Side * Side)
	d.Shift = math.Abs(mid)
	total := 0.0
	for by := 0; by < Side; by += blockSide {
		for bx := 0; bx < Side; bx += blockSide {
			sum := 0.0
			for y := by; y < by+blockSide; y++ {
				for x := bx; x < bx+blockSide; x++ {
					sum += math.Abs(float64(int(a.Thumb[y*Side+x])-int(b.Thumb[y*Side+x])) - mid)
				}
			}
			total += sum
			d.Block = max(d.Block, sum/(blockSide*blockSide))
		}
	}
	d.Mean = total / (Side * Side)
	d.Spike = d.Block - 4*d.Mean
	colour := 0
	for i := Side * Side; i < ThumbLen; i++ {
		v := int(a.Thumb[i]) - int(b.Thumb[i])
		colour += max(v, -v)
	}
	d.Colour = float64(colour) / float64(ThumbLen-Side*Side)
	return d
}

func aspect(a, b Print) float64 {
	if a.Width <= 0 || a.Height <= 0 || b.Width <= 0 || b.Height <= 0 {
		return 1
	}
	x, y := float64(a.Width)/float64(a.Height), float64(b.Width)/float64(b.Height)
	return math.Abs(x-y) / max(x, y)
}

// Verdict is how alike two copies are.
type Verdict int

const (
	Different Verdict = iota
	Similar           // for the user to decide
	Same              // the same picture, resized or recompressed
	Exact             // the same file
)

// The limits, calibrated by TestCalibrate. Same is deliberately narrow: a
// wrongly skipped photo costs far more than a duplicate.
var (
	same = Distances{Aspect: 0.01, PHash: 4, DHash: 5, Mean: 3, Block: 18, Spike: 6, Shift: 2, Colour: 2}
	// near is what is worth showing to the user.
	near = Distances{Aspect: 0.09, PHash: 14, DHash: 16, Mean: 14, Block: 255, Spike: 255, Shift: 60, Colour: 12}
)

// Near reports whether two prints' hashes are close enough for their thumbnails
// to be worth comparing.
func Near(a, b Print) bool {
	return aspect(a, b) <= near.Aspect &&
		bits.OnesCount64(a.PHash^b.PHash) <= near.PHash && bits.OnesCount64(a.DHash^b.DHash) <= near.DHash
}

func (d Distances) within(l Distances) bool {
	return d.Aspect <= l.Aspect && d.PHash <= l.PHash && d.DHash <= l.DHash &&
		d.Mean <= l.Mean && d.Block <= l.Block && d.Spike <= l.Spike && d.Shift <= l.Shift && d.Colour <= l.Colour
}

// SameFile reports whether two prints come from identical files.
func SameFile(a, b Print) bool {
	return a.SHA256 != "" && a.SHA256 == b.SHA256 || a.MD5 != "" && a.MD5 == b.MD5
}

// Compare judges two prints.
func Compare(a, b Print) Verdict {
	if SameFile(a, b) {
		return Exact
	}
	if len(a.Thumb) != ThumbLen || len(b.Thumb) != ThumbLen || !Near(a, b) {
		return Different
	}
	d := Measure(a, b)
	if !d.within(near) {
		return Different
	}
	// Two capture times that differ mean two presses of the shutter.
	burst := a.TakenAt != nil && b.TakenAt != nil && a.TakenAt.Sub(*b.TakenAt).Abs() >= time.Second
	if burst || a.LowDetail || b.LowDetail || !d.within(same) {
		return Similar
	}
	return Same
}

// Better reports whether the copy a is worth having in place of b, both being
// the same picture: more pixels to show, or as many and from a file clearly
// less compressed. The stored files' sizes are not compared, as a converted
// copy's says nothing about its quality.
func Better(a, b Print) bool {
	x, y := float64(a.Width)*float64(a.Height), float64(b.Width)*float64(b.Height)
	switch {
	case x > y*1.02:
		return true
	case x < y*0.98:
		return false
	case a.TakenAt == nil && b.TakenAt != nil: // keep the file with the camera's data
		return false
	}
	// The originals' bytes tell how hard they were compressed only if they are
	// of one format and one size.
	if a.SrcFormat != b.SrcFormat && a.SrcFormat != "" && b.SrcFormat != "" {
		return false
	}
	if x, y = float64(a.SrcWidth)*float64(a.SrcHeight), float64(b.SrcWidth)*float64(b.SrcHeight); x > y*1.02 || x < y*0.98 {
		return false
	}
	return float64(a.SrcBytes) > float64(b.SrcBytes)*1.15
}
