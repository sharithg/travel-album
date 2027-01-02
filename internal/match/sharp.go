package match

import (
	"image"
	"math"
	"slices"
)

// SharpSide is the long side of the grey copy sharpness is measured on, so that
// pictures of different sizes compare fairly. It is the size of the album's
// small copies, which therefore measure like the pictures they were made from.
const SharpSide = 480

const (
	sharpTiles  = 8  // tiles across and down
	sharpDetail = 8  // a tile with less spread of brightness than this says nothing
	sharpFloor  = 16 // added to a tile's spread, so that faint detail cannot score high
)

// blankRange is the spread of brightness, in levels of 255, under which there is
// nothing to see. Sensor noise averaged into a Thumb spreads under 5.
const blankRange = 8

// Blank reports whether a print's Thumb shows nothing at all: a covered lens, a
// white-out, a flat colour. It is for pictures whose Sharpness is 0, which fog,
// a plain sky and dim scenes also score, though there is something in those to
// see. All but the darkest and lightest hundredth of the pixels must be close in
// brightness. A thumb that is not one is not known to be blank.
func Blank(thumb []byte) bool {
	if len(thumb) < Side*Side {
		return false
	}
	var count [256]int
	for _, v := range thumb[:Side*Side] {
		count[v]++
	}
	// at is the brightness that n pixels are darker than.
	at := func(n int) (v int) {
		for seen := count[0]; seen <= n; seen += count[v] {
			v++
		}
		return v
	}
	const odd = Side * Side / 100
	return at(Side*Side-1-odd)-at(odd) < blankRange
}

// Sharpness says how crisp a picture's edges are; larger is sharper. It is 0 for
// a picture with nothing to judge by, such as a flat colour or plain noise, and
// above 0 otherwise.
//
// The picture is reduced to a grey copy SharpSide long and smoothed a little, to
// quieten noise. It is cut into tiles. Each tile with something in it scores the
// variance of its Laplacian (how fast brightness changes at an edge) over the
// variance of its brightness (how much there is to see), so that a dark or hazy
// picture is not called blurred for being low in contrast. The result is the
// mean of the best quarter of those tiles, so that a sharp subject against a
// plain sky or a soft background counts as sharp.
//
// It says nothing absolute: compare pictures of the same scene or moment.
func Sharpness(img *image.RGBA) float64 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if long := max(w, h); long > SharpSide {
		w, h = max(1, w*SharpSide/long), max(1, h*SharpSide/long)
		img = Average(img, w, h)
	}
	if w < 3*sharpTiles || h < 3*sharpTiles {
		return 0
	}
	grey := make([]float64, w*h)
	for y := range h {
		row := img.Pix[y*img.Stride:]
		for x := range w {
			p := row[x*4:]
			grey[y*w+x] = 0.299*float64(p[0]) + 0.587*float64(p[1]) + 0.114*float64(p[2])
		}
	}
	// A 3×3 mean.
	soft := make([]float64, w*h)
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			soft[i] = (grey[i-w-1] + grey[i-w] + grey[i-w+1] + grey[i-1] + grey[i] + grey[i+1] +
				grey[i+w-1] + grey[i+w] + grey[i+w+1]) / 9
		}
	}
	// The margin the mean and the Laplacian cannot reach is left out.
	const edge = 2
	var scores []float64
	for ty := range sharpTiles {
		y0, y1 := edge+ty*(h-2*edge)/sharpTiles, edge+(ty+1)*(h-2*edge)/sharpTiles
		for tx := range sharpTiles {
			x0, x1 := edge+tx*(w-2*edge)/sharpTiles, edge+(tx+1)*(w-2*edge)/sharpTiles
			var sum, squares, lsum, lsquares float64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					i := y*w + x
					v := soft[i]
					l := soft[i-1] + soft[i+1] + soft[i-w] + soft[i+w] - 4*v
					sum, squares = sum+v, squares+v*v
					lsum, lsquares = lsum+l, lsquares+l*l
				}
			}
			n := float64((y1 - y0) * (x1 - x0))
			if n == 0 {
				continue
			}
			spread := squares/n - (sum/n)*(sum/n)
			if spread < sharpDetail*sharpDetail {
				continue
			}
			scores = append(scores, (lsquares/n-(lsum/n)*(lsum/n))/(spread+sharpFloor))
		}
	}
	if len(scores) == 0 {
		return 0
	}
	slices.Sort(scores)
	best := scores[len(scores)-max(1, len(scores)/4):]
	var total float64
	for _, s := range best {
		total += s
	}
	return math.Max(total/float64(len(best)), 1e-4)
}
