package match

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The calibration set is made from scenes generated here, or, with
// MATCH_PHOTOS=<directory of JPEGs>, from real photographs:
//
//	MATCH_PHOTOS=/tmp/photos go test -run Calibrate -v ./internal/match

// scene draws a varied picture: a gradient sky, hills, shapes and grain.
func scene(seed uint64, w, h int) *image.RGBA {
	r := rand.New(rand.NewPCG(seed, 17))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	col := func() [3]float64 { return [3]float64{r.Float64() * 255, r.Float64() * 255, r.Float64() * 255} }
	top, bottom := col(), col()
	for y := range h {
		t := float64(y) / float64(h)
		for x := range w {
			i := img.PixOffset(x, y)
			for c := range 3 {
				img.Pix[i+c] = clamp(top[c]*(1-t) + bottom[c]*t)
			}
			img.Pix[i+3] = 255
		}
	}
	for range 60 {
		c := col()
		cx, cy := r.Float64()*float64(w), r.Float64()*float64(h)
		rx, ry := (0.02+r.Float64()*0.15)*float64(w), (0.02+r.Float64()*0.15)*float64(h)
		blob(img, cx, cy, rx, ry, c, r.IntN(2) == 0)
	}
	grain(img, seed, 6)
	return img
}

func blob(img *image.RGBA, cx, cy, rx, ry float64, c [3]float64, round bool) {
	b := img.Rect
	for y := max(0, int(cy-ry)); y < min(b.Dy(), int(cy+ry)+1); y++ {
		for x := max(0, int(cx-rx)); x < min(b.Dx(), int(cx+rx)+1); x++ {
			dx, dy := (float64(x)-cx)/rx, (float64(y)-cy)/ry
			if round && dx*dx+dy*dy > 1 {
				continue
			}
			i := img.PixOffset(x, y)
			for k := range 3 {
				img.Pix[i+k] = clamp(c[k])
			}
		}
	}
}

func grain(img *image.RGBA, seed uint64, sigma float64) {
	r := rand.New(rand.NewPCG(seed, 99))
	for i := 0; i < len(img.Pix); i += 4 {
		n := r.NormFloat64() * sigma
		for k := range 3 {
			img.Pix[i+k] = clamp(float64(img.Pix[i+k]) + n)
		}
	}
}

func rgba(src image.Image) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Rect, src, b.Min, draw.Src)
	return out
}

// resample scales with a Lanczos filter, unlike the app's own averaging, as
// another program would.
func resample(src *image.RGBA, long int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if max(w, h) <= long {
		return src
	}
	dw, dh := long, int(math.Round(float64(h)*float64(long)/float64(w)))
	if h > w {
		dw, dh = int(math.Round(float64(w)*float64(long)/float64(h))), long
	}
	pass := func(src *image.RGBA, n int, across bool) *image.RGBA {
		sw, sh := src.Rect.Dx(), src.Rect.Dy()
		from, ow, oh := sw, n, sh
		if !across {
			from, ow, oh = sh, sw, n
		}
		out := image.NewRGBA(image.Rect(0, 0, ow, oh))
		scale := float64(from) / float64(n)
		for i := range n {
			centre := (float64(i) + 0.5) * scale
			lo, hi := max(0, int(centre-3*scale)), min(from, int(centre+3*scale)+1)
			weights, sum := make([]float64, hi-lo), 0.0
			for k := range weights {
				x := (float64(lo+k) + 0.5 - centre) / scale
				v := 1.0
				if x != 0 {
					v = 0
					if math.Abs(x) < 3 {
						v = 3 * math.Sin(math.Pi*x) * math.Sin(math.Pi*x/3) / (math.Pi * math.Pi * x * x)
					}
				}
				weights[k], sum = v, sum+v
			}
			lines := sh
			if !across {
				lines = sw
			}
			for j := range lines {
				var c [3]float64
				for k, v := range weights {
					off := src.PixOffset(lo+k, j)
					if !across {
						off = src.PixOffset(j, lo+k)
					}
					for m := range 3 {
						c[m] += v * float64(src.Pix[off+m])
					}
				}
				o := out.PixOffset(i, j)
				if !across {
					o = out.PixOffset(j, i)
				}
				for m := range 3 {
					out.Pix[o+m] = clamp(c[m] / sum)
				}
				out.Pix[o+3] = 255
			}
		}
		return out
	}
	return pass(pass(src, dw, true), dh, false)
}

func encode(img *image.RGBA, q int) (*image.RGBA, int) {
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	n := b.Len()
	out, err := jpeg.Decode(&b)
	if err != nil {
		panic(err)
	}
	return rgba(out), n
}

func printOf(img *image.RGBA, q int) Print {
	img, n := encode(img, q)
	p := Of(img)
	p.Bytes, p.SrcBytes, p.SrcWidth, p.SrcHeight = int64(n), int64(n), p.Width, p.Height
	return p
}

func crop(img *image.RGBA, x, y, w, h int) *image.RGBA {
	return rgba(img.SubImage(image.Rect(x, y, x+w, y+h)))
}

// part cuts fractions of the picture.
func part(img *image.RGBA, fx, fy, fw, fh float64) *image.RGBA {
	w, h := float64(img.Rect.Dx()), float64(img.Rect.Dy())
	return crop(img, int(fx*w), int(fy*h), int(fw*w), int(fh*h))
}

func clone(img *image.RGBA) *image.RGBA { return rgba(img) }

func brighten(img *image.RGBA, by float64) *image.RGBA {
	out := clone(img)
	for i := 0; i < len(out.Pix); i += 4 {
		for k := range 3 {
			out.Pix[i+k] = clamp(float64(out.Pix[i+k]) + by)
		}
	}
	return out
}

func turn(img *image.RGBA, degrees float64) *image.RGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	out := image.NewRGBA(img.Rect)
	s, c := math.Sincos(degrees * math.Pi / 180)
	for y := range h {
		for x := range w {
			dx, dy := float64(x-w/2), float64(y-h/2)
			sx := min(w-1, max(0, int(c*dx-s*dy)+w/2))
			sy := min(h-1, max(0, int(s*dx+c*dy)+h/2))
			copy(out.Pix[out.PixOffset(x, y):][:4], img.Pix[img.PixOffset(sx, sy):][:4])
		}
	}
	return out
}

// subject draws a person-sized shape at x (fraction of the width), size a
// fraction of the width.
func subject(img *image.RGBA, x, size float64) *image.RGBA {
	out := clone(img)
	w, h := float64(img.Rect.Dx()), float64(img.Rect.Dy())
	rx := size * w / 2
	blob(out, x*w, h*0.65, rx, rx*2.2, [3]float64{150, 50, 45}, true)
	blob(out, x*w, h*0.65-rx*2.6, rx*0.6, rx*0.6, [3]float64{205, 165, 135}, true)
	return out
}

type variant struct {
	name string
	copy bool // a copy of the same picture; otherwise another, or an edit
	make func(base, frame *image.RGBA, seed uint64) (a, b Print)
}

// frame is the part of a source that stands for one shot, so that the camera
// can be moved within the source.
func frame(src *image.RGBA) *image.RGBA { return part(src, 0.02, 0.02, 0.94, 0.94) }

func variants() []variant {
	var out []variant
	copyOf := func(name string, long, q int) {
		out = append(out, variant{name, true, func(_, f *image.RGBA, _ uint64) (Print, Print) {
			return printOf(f, 92), printOf(resample(f, long), q)
		}})
	}
	for _, q := range []int{30, 45, 60, 80} {
		copyOf(fmt.Sprintf("recompressed q%d", q), 1<<20, q)
	}
	copyOf("WhatsApp 1600 q80", 1600, 80)
	copyOf("WhatsApp 1600 q65", 1600, 65)
	copyOf("WhatsApp 1280 q70", 1280, 70)
	copyOf("WhatsApp 1280 q50", 1280, 50)
	copyOf("resized 800 q60", 800, 60)
	copyOf("resized 480 q75", 480, 75)
	other := func(name string, change func(base, f *image.RGBA, seed uint64) *image.RGBA) {
		out = append(out, variant{name, false, func(base, f *image.RGBA, seed uint64) (Print, Print) {
			return printOf(f, 92), printOf(change(base, f, seed), 88)
		}})
		// The same again with both sent through WhatsApp.
		out = append(out, variant{name + ", WhatsApp", false, func(base, f *image.RGBA, seed uint64) (Print, Print) {
			return printOf(resample(f, 1600), 75), printOf(resample(change(base, f, seed), 1600), 75)
		}})
	}
	for _, c := range []float64{0.02, 0.05, 0.10} {
		other(fmt.Sprintf("crop %g%%", c*100), func(_, f *image.RGBA, _ uint64) *image.RGBA {
			return part(f, c/2, c/2, 1-c, 1-c)
		})
		other(fmt.Sprintf("crop %g%% one side", c*100), func(_, f *image.RGBA, _ uint64) *image.RGBA {
			return part(f, c, 0, 1-c, 1)
		})
	}
	for _, by := range []float64{8, 20, 40} {
		other(fmt.Sprintf("brightness +%g", by), func(_, f *image.RGBA, _ uint64) *image.RGBA { return brighten(f, by) })
	}
	other("turned 1 degree", func(_, f *image.RGBA, _ uint64) *image.RGBA { return turn(f, 1) })
	for _, s := range []float64{0.01, 0.02, 0.04} {
		other(fmt.Sprintf("burst: camera moved %g%%", s*100), func(base, _ *image.RGBA, seed uint64) *image.RGBA {
			moved := part(base, 0.02+s, 0.02+s/3, 0.94, 0.94)
			grain(moved, seed, 2)
			return moved
		})
	}
	for _, size := range []float64{0.01, 0.015, 0.02, 0.03, 0.06, 0.12} {
		out = append(out, variant{fmt.Sprintf("burst: subject %g%% wide steps", size*100), false, func(_, f *image.RGBA, seed uint64) (Print, Print) {
			x := 0.2 + float64(seed%6)/10
			b := subject(f, x+size*0.8, size)
			grain(b, seed, 2)
			return printOf(subject(f, x, size), 90), printOf(b, 90)
		}})
		out = append(out, variant{fmt.Sprintf("burst: subject %g%% wide steps, WhatsApp", size*100), false, func(_, f *image.RGBA, seed uint64) (Print, Print) {
			x := 0.2 + float64(seed%6)/10
			return printOf(resample(subject(f, x, size), 1600), 75), printOf(resample(subject(f, x+size*0.8, size), 1600), 75)
		}})
	}
	// A blink or a changed expression: a small patch alters.
	for _, size := range []float64{0.01, 0.02, 0.04} {
		out = append(out, variant{fmt.Sprintf("burst: patch %g%% wide changes, WhatsApp", size*100), false, func(_, f *image.RGBA, seed uint64) (Print, Print) {
			b := clone(f)
			w, h := float64(b.Rect.Dx()), float64(b.Rect.Dy())
			cx, cy := w*(0.25+float64(seed%5)/10), h*(0.3+float64(seed%4)/10)
			at := b.PixOffset(int(cx), int(cy))
			dark := [3]float64{25, 20, 20}
			if int(b.Pix[at])+int(b.Pix[at+1])+int(b.Pix[at+2]) < 250 {
				dark = [3]float64{210, 190, 170}
			}
			blob(b, cx, cy, size*w/2, size*w/3, dark, true)
			return printOf(resample(f, 1600), 75), printOf(resample(b, 1600), 75)
		}})
	}
	return out
}

func sources(t *testing.T) (names []string, out []*image.RGBA) {
	dir := os.Getenv("MATCH_PHOTOS")
	if dir == "" {
		for i := range 8 {
			w, h := 2000, 1500
			if i%4 == 3 {
				w, h = h, w
			}
			names, out = append(names, fmt.Sprint("scene", i)), append(out, scene(uint64(i+1), w, h))
		}
		return names, out
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.jpg"))
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(p, err)
		}
		names, out = append(names, filepath.Base(p)), append(out, rgba(img))
	}
	return names, out
}

type tally struct {
	verdicts   [4]int
	low        int
	mean, blk  []float64
	ph, dh     []int
	aspect     []float64
	excess     []float64
	shift, col []float64
}

func (t *tally) add(a, b Print) {
	t.verdicts[Compare(a, b)]++
	d := Measure(a, b)
	t.ph, t.dh, t.mean, t.blk = append(t.ph, d.PHash), append(t.dh, d.DHash), append(t.mean, d.Mean), append(t.blk, d.Block)
	t.excess = append(t.excess, d.Spike)
	t.shift, t.col, t.aspect = append(t.shift, d.Shift), append(t.col, d.Colour), append(t.aspect, d.Aspect)
	if a.LowDetail || b.LowDetail {
		t.low++
	}
}

func spread[T int | float64](v []T) string {
	if len(v) == 0 {
		return "-"
	}
	s := slices.Sorted(slices.Values(v))
	return fmt.Sprintf("%.3g/%.3g/%.3g/%.3g", float64(s[0]), float64(s[len(s)/2]), float64(s[len(s)*95/100]), float64(s[len(s)-1]))
}

func TestCalibrate(t *testing.T) {
	if os.Getenv("MATCH_PHOTOS") == "" && os.Getenv("MATCH_CALIBRATE") == "" {
		t.Skip("set MATCH_CALIBRATE=1, or MATCH_PHOTOS to a directory of photographs")
	}
	names, srcs := sources(t)
	all := variants()
	tallies := make([]tally, len(all))
	shots := make([]Print, len(srcs))
	var lows []string
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, runtime.NumCPU())
	for i, src := range srcs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			f := frame(src)
			shots[i] = printOf(f, 92)
			var made [][2]Print
			for _, v := range all {
				a, b := v.make(src, f, uint64(i+1))
				made = append(made, [2]Print{a, b})
			}
			mu.Lock()
			defer mu.Unlock()
			if p := shots[i]; p.LowDetail {
				c, fl, one := Detail(p.Thumb[:Side*Side])
				lows = append(lows, fmt.Sprintf("%s (contrast %.0f flat %.2f tone %.2f)", names[i], c, fl, one))
			}
			for j, m := range made {
				tallies[j].add(m[0], m[1])
			}
		})
	}
	wg.Wait()
	t.Logf("%d sources; low detail: %d %s", len(srcs), len(lows), strings.Join(lows, ", "))
	t.Logf("%-42s %-16s %-14s %-14s %-16s %-16s %s", "variant (min/median/95th/max)", "same/similar/diff", "pHash", "dHash", "mean", "block", "spike")
	var copies, missed, notSkipped, others, falseSkips, unflagged int
	for j, v := range all {
		x := tallies[j]
		t.Logf("%-42s %4d/%3d/%3d    %-14s %-14s %-16s %-16s %s", v.name, x.verdicts[Same]+x.verdicts[Exact], x.verdicts[Similar], x.verdicts[Different],
			spread(x.ph), spread(x.dh), spread(x.mean), spread(x.blk), spread(x.excess))
		if v.copy {
			copies += len(x.mean)
			missed += x.verdicts[Different]
			notSkipped += x.verdicts[Similar]
		} else {
			others += len(x.mean)
			falseSkips += x.verdicts[Same]
			unflagged += x.verdicts[Different]
		}
	}
	var pairs tally
	for i := range shots {
		for j := range i {
			pairs.add(shots[i], shots[j])
		}
	}
	n := len(shots) * (len(shots) - 1) / 2
	t.Logf("different pictures: %d pairs, %d same, %d similar; pHash %s dHash %s mean %s", n, pairs.verdicts[Same], pairs.verdicts[Similar], spread(pairs.ph), spread(pairs.dh), spread(pairs.mean))
	t.Logf("TOTAL copies %d: skipped automatically %d, left to the user %d, missed %d", copies, copies-missed-notSkipped, notSkipped, missed)
	t.Logf("TOTAL edits and burst frames %d: wrongly skipped %d (%.2f%%), not flagged %d", others, falseSkips, 100*float64(falseSkips)/float64(others), unflagged)
	if pairs.verdicts[Same] > 0 {
		t.Error("different pictures judged the same")
	}
}
