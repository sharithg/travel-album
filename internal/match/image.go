package match

import "image"

// Average scales src down to w by h, each pixel the mean of those it covers.
func Average(src *image.RGBA, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	for y := range h {
		y0, y1 := y*sh/h, max((y+1)*sh/h, y*sh/h+1)
		for x := range w {
			x0, x1 := x*sw/w, max((x+1)*sw/w, x*sw/w+1)
			var r, g, b, n int
			for sy := y0; sy < y1; sy++ {
				row := src.Pix[sy*src.Stride+x0*4 : sy*src.Stride+x1*4]
				for i := 0; i < len(row); i += 4 {
					r, g, b, n = r+int(row[i]), g+int(row[i+1]), b+int(row[i+2]), n+1
				}
			}
			o := y*dst.Stride + x*4
			dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = uint8(r/n), uint8(g/n), uint8(b/n), 255
		}
	}
	return dst
}

// Upright applies an EXIF orientation.
func Upright(src *image.RGBA, orientation int) *image.RGBA {
	if orientation < 2 || orientation > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	// Where the top left comes from, and how far one step right and one step
	// down move in src.
	right, down := 4, src.Stride
	var start int
	last, bottom := (w-1)*4, (h-1)*src.Stride
	switch orientation {
	case 2:
		start, right = last, -4
	case 3:
		start, right, down = bottom+last, -4, -src.Stride
	case 4:
		start, down = bottom, -src.Stride
	case 5:
		right, down = src.Stride, 4
	case 6:
		start, right, down = bottom, -src.Stride, 4
	case 7:
		start, right, down = bottom+last, -src.Stride, -4
	case 8:
		start, right, down = last, src.Stride, -4
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		from, row := start+y*down, dst.Pix[y*dst.Stride:]
		for x := range dw {
			copy(row[x*4:][:4], src.Pix[from:][:4])
			from += right
		}
	}
	return dst
}

// Of fingerprints a decoded picture, upright and drawn on white. Width and
// Height are set to its size.
func Of(img *image.RGBA) Print {
	var p Print
	p.Width, p.Height = img.Rect.Dx(), img.Rect.Dy()
	p.Look(Average(img, Side, Side))
	return p
}
