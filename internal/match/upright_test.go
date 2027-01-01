package match

import (
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestUpright(t *testing.T) {
	// 3×2, numbered 1 to 6 along the rows.
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for i := range 6 {
		src.SetRGBA(i%3, i/3, color.RGBA{R: uint8(i + 1), A: 255})
	}
	for o, want := range map[int][]uint8{
		1: {1, 2, 3, 4, 5, 6}, 2: {3, 2, 1, 6, 5, 4}, 3: {6, 5, 4, 3, 2, 1}, 4: {4, 5, 6, 1, 2, 3},
		5: {1, 4, 2, 5, 3, 6}, 6: {4, 1, 5, 2, 6, 3}, 7: {6, 3, 5, 2, 4, 1}, 8: {3, 6, 2, 5, 1, 4},
	} {
		got := Upright(src, o)
		var red []uint8
		for i := 0; i < len(got.Pix); i += 4 {
			red = append(red, got.Pix[i])
		}
		if w := got.Rect.Dx(); !slices.Equal(red, want) || (w == 2) != (o >= 5) {
			t.Errorf("orientation %d: %v, %d wide; want %v", o, red, w, want)
		}
	}
}
