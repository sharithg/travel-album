package match

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"testing"
)

// blocks is blocks of colour over a gradient, 1600×1200.
func blocks(seed uint64) *image.RGBA {
	r := rand.New(rand.NewPCG(seed, 11))
	img := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	for y := range 1200 {
		for x := range 1600 {
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(80+y/10), uint8(110+y/12), 170, 255
		}
	}
	for range 120 {
		x, y, w, h := r.IntN(1550), r.IntN(1150), 20+r.IntN(160), 20+r.IntN(140)
		c := [3]uint8{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256))}
		for j := y; j < min(1200, y+h); j++ {
			for k := x; k < min(1600, x+w); k++ {
				copy(img.Pix[img.PixOffset(k, j):], c[:])
			}
		}
	}
	return img
}

// blurred is a box blur of the given radius.
func blurred(src *image.RGBA, radius int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	pass := func(in *image.RGBA, dx, dy int) *image.RGBA {
		out := image.NewRGBA(in.Rect)
		for y := range h {
			for x := range w {
				var s [3]int
				for d := -radius; d <= radius; d++ {
					i := in.PixOffset(min(w-1, max(0, x+d*dx)), min(h-1, max(0, y+d*dy)))
					for c := range 3 {
						s[c] += int(in.Pix[i+c])
					}
				}
				o := out.PixOffset(x, y)
				for c := range 3 {
					out.Pix[o+c] = uint8(s[c] / (2*radius + 1))
				}
				out.Pix[o+3] = 255
			}
		}
		return out
	}
	return pass(pass(src, 1, 0), 0, 1)
}

func changed(src *image.RGBA, f func(v float64) float64) *image.RGBA {
	out := image.NewRGBA(src.Rect)
	for i, v := range src.Pix {
		if i%4 == 3 {
			out.Pix[i] = 255
			continue
		}
		out.Pix[i] = uint8(max(0, min(255, f(float64(v)))))
	}
	return out
}

func noisy(src *image.RGBA, sigma float64, seed uint64) *image.RGBA {
	r := rand.New(rand.NewPCG(seed, 3))
	return changed(src, func(v float64) float64 { return v + r.NormFloat64()*sigma })
}

// night is dark, low in contrast and grainy.
func night(src *image.RGBA) *image.RGBA {
	return noisy(changed(src, func(v float64) float64 { return 4 + v*0.22 }), 5, 9)
}

func flat(c uint8) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	draw.Draw(img, img.Rect, image.Black, image.Point{}, draw.Src)
	return changed(img, func(float64) float64 { return float64(c) })
}

func stored(img *image.RGBA, long, quality int) *image.RGBA {
	if img.Rect.Dx() != long {
		img = Average(img, long, img.Rect.Dy()*long/img.Rect.Dx())
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: quality})
	d, _ := jpeg.Decode(&b)
	out := image.NewRGBA(d.Bounds())
	draw.Draw(out, out.Rect, d, image.Point{}, draw.Src)
	return out
}

func TestSharpness(t *testing.T) {
	for seed := range uint64(3) {
		img := blocks(seed)
		sharp, soft := Sharpness(img), Sharpness(blurred(img, 10))
		grain := Sharpness(noisy(img, 14, seed))
		softGrain := Sharpness(noisy(blurred(img, 10), 14, seed))
		dark, darkSoft := Sharpness(night(img)), Sharpness(night(blurred(img, 10)))
		t.Logf("scene %d: sharp %.3f blurred %.3f noisy %.3f noisy+blurred %.3f night %.3f night+blurred %.3f",
			seed, sharp, soft, grain, softGrain, dark, darkSoft)
		if soft <= 0 || soft > sharp/2 || softGrain > grain/2 || darkSoft > dark/2 {
			t.Error("blur not told apart")
		}
		if grain < sharp/2 || dark < sharp/2 {
			t.Error("noise or night taken for blur")
		}
		// The same picture at the sizes the album meets.
		for _, long := range []int{1600, 1280, 800, SharpSide} {
			got, gotSoft := Sharpness(stored(img, long, 82)), Sharpness(stored(blurred(img, 10), long, 82))
			t.Logf("  at %d: %.3f blurred %.3f", long, got, gotSoft)
			if math.Abs(got-sharp) > sharp*0.2 || gotSoft > got/2 {
				t.Error("size changes the answer:", long)
			}
		}
	}
	// A sharp subject under a plain sky is sharp.
	sky := blocks(1)
	draw.Draw(sky, image.Rect(0, 0, 1600, 900), image.NewUniform(sky.At(0, 0)), image.Point{}, draw.Src)
	if got, whole := Sharpness(noisy(sky, 4, 1)), Sharpness(blocks(1)); got < whole/2 {
		t.Error("sky:", got, whole)
	}
	for name, img := range map[string]*image.RGBA{"black": flat(0), "grey": flat(140), "noise": noisy(flat(120), 12, 2), "tiny": image.NewRGBA(image.Rect(0, 0, 8, 8))} {
		if got := Sharpness(img); got != 0 {
			t.Error(name, "has nothing to judge:", got)
		}
	}
}

// What scores 0 is not all blank.
func TestBlank(t *testing.T) {
	grad := func(from, to int) *image.RGBA {
		img := flat(0)
		for y := range 1200 {
			v := uint8(from + (to-from)*y/1199)
			draw.Draw(img, image.Rect(0, y, 1600, y+1), image.NewUniform(color.Gray{Y: v}), image.Point{}, draw.Src)
		}
		return img
	}
	faded := func(k, base float64) *image.RGBA {
		return changed(blocks(1), func(v float64) float64 { return base + v*k })
	}
	// A few stray bright pixels do not make a black frame something to see.
	hot := flat(0)
	draw.Draw(hot, image.Rect(100, 100, 140, 140), image.White, image.Point{}, draw.Src)
	for _, c := range []struct {
		name  string
		img   *image.RGBA
		blank bool
	}{
		{"black", flat(0), true},
		{"black with noise", noisy(flat(6), 6, 1), true},
		{"black with stray pixels", hot, true},
		{"white", flat(255), true},
		{"flat colour", flat(140), true},
		{"noise", noisy(flat(120), 12, 2), true},
		{"plain sky", grad(140, 210), false},
		{"faint sky", grad(170, 195), false},
		{"fog", faded(.1, 170), false},
		{"dim", faded(.08, 2), false},
	} {
		if got := Blank(Of(c.img).Thumb); got != c.blank {
			t.Error(c.name, "blank:", got)
		}
		// Blank frames are among what cannot be judged, and so are soft ones.
		if got := Sharpness(c.img); c.name != "black with stray pixels" && got != 0 {
			t.Error(c.name, "sharpness:", got)
		}
	}
	if Blank(nil) {
		t.Error("no thumb")
	}
}

func BenchmarkSharpness(b *testing.B) {
	img := blocks(1)
	small := Average(img, 480, 360)
	b.Run("1600", func(b *testing.B) {
		for b.Loop() {
			Sharpness(img)
		}
	})
	b.Run("480", func(b *testing.B) {
		for b.Loop() {
			Sharpness(small)
		}
	})
}
