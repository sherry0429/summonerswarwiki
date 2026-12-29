package imgutil

import (
	"image"
	"image/color"
	"math"
	"sort"
)

// RGB is an 8-bit, three-channel image stored row-major.
type RGB struct {
	W   int
	H   int
	Pix []byte
}

// Gray is an 8-bit single-channel image stored row-major.
type Gray struct {
	W   int
	H   int
	Pix []byte
}

// NewRGB allocates an empty RGB image.
func NewRGB(w, h int) *RGB {
	return &RGB{W: w, H: h, Pix: make([]byte, w*h*3)}
}

// At returns the RGB value at (x, y).
func (im *RGB) At(x, y int) (uint8, uint8, uint8) {
	i := (y*im.W + x) * 3
	return im.Pix[i], im.Pix[i+1], im.Pix[i+2]
}

// ToRGB flattens any decoded image to RGB, compositing transparency over white
// in the same way as PIL's “paste“ with an alpha mask.
func ToRGB(img image.Image) *RGB {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	out := NewRGB(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBAModel.Convert(img.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA)
			a := int(c.A)
			r := (int(c.R)*a + 255*(255-a)) / 255
			g := (int(c.G)*a + 255*(255-a)) / 255
			b := (int(c.B)*a + 255*(255-a)) / 255
			i := (y*w + x) * 3
			out.Pix[i] = uint8(r)
			out.Pix[i+1] = uint8(g)
			out.Pix[i+2] = uint8(b)
		}
	}
	return out
}

// Gray converts an RGB image to 8-bit luminance using PIL's RGB-to-L weights.
func (im *RGB) Gray() *Gray {
	out := &Gray{W: im.W, H: im.H, Pix: make([]byte, im.W*im.H)}
	for i := 0; i < len(out.Pix); i++ {
		r := float64(im.Pix[i*3])
		g := float64(im.Pix[i*3+1])
		b := float64(im.Pix[i*3+2])
		v := 0.299*r + 0.587*g + 0.114*b
		out.Pix[i] = ClampUint8(v)
	}
	return out
}

// Crop returns a copy of the given rectangle. Coordinates are clamped to the
// image bounds.
func (im *RGB) Crop(x, y, w, h int) *RGB {
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	if x+w > im.W {
		w = im.W - x
	}
	if y+h > im.H {
		h = im.H - y
	}
	if w <= 0 || h <= 0 {
		return NewRGB(0, 0)
	}
	out := NewRGB(w, h)
	for row := 0; row < h; row++ {
		src := ((y+row)*im.W + x) * 3
		dst := (row * w) * 3
		copy(out.Pix[dst:dst+w*3], im.Pix[src:src+w*3])
	}
	return out
}

// CenterSquare returns the largest centred square crop.
func (im *RGB) CenterSquare() *RGB {
	side := im.W
	if im.H < side {
		side = im.H
	}
	if side <= 0 {
		return NewRGB(0, 0)
	}
	left := (im.W - side) / 2
	top := (im.H - side) / 2
	return im.Crop(left, top, side, side)
}

// CropFraction returns a centred crop whose side is the given fraction of the
// image's shorter side.
func (im *RGB) CropFraction(frac float64) *RGB {
	short := im.W
	if im.H < short {
		short = im.H
	}
	side := int(math.Round(float64(short) * frac))
	if side < 8 {
		side = 8
	}
	if side > short {
		side = short
	}
	left := (im.W - side) / 2
	top := (im.H - side) / 2
	return im.Crop(left, top, side, side)
}

// TrimUniformBorder removes solid-colour borders around an image. It mirrors
// the Python implementation's conservative row/column predicate.
func (im *RGB) TrimUniformBorder(tol int, ratio float64) *RGB {
	h, w := im.H, im.W
	if h < 8 || w < 8 {
		return im
	}
	patch := h
	if w < patch {
		patch = w
	}
	patch /= 50
	if patch < 1 {
		patch = 1
	}

	cornerValues := make([][]int, 3)
	for c := 0; c < 3; c++ {
		values := make([]int, 0, 4*patch*patch)
		addPatch := func(x0, y0 int) {
			for y := y0; y < y0+patch; y++ {
				for x := x0; x < x0+patch; x++ {
					values = append(values, int(im.Pix[(y*w+x)*3+c]))
				}
			}
		}
		addPatch(0, 0)
		addPatch(w-patch, 0)
		addPatch(0, h-patch)
		addPatch(w-patch, h-patch)
		cornerValues[c] = values
	}
	var bg [3]float64
	for c := 0; c < 3; c++ {
		bg[c] = medianInts(cornerValues[c])
	}

	nearBG := func(x, y int) bool {
		i := (y*w + x) * 3
		for c := 0; c < 3; c++ {
			diff := math.Abs(float64(im.Pix[i+c]) - bg[c])
			if diff > float64(tol) {
				return false
			}
		}
		return true
	}

	rowOK := make([]bool, h)
	colOK := make([]bool, w)
	for y := 0; y < h; y++ {
		count := 0
		for x := 0; x < w; x++ {
			if nearBG(x, y) {
				count++
			}
		}
		rowOK[y] = float64(count)/float64(w) >= ratio
	}
	for x := 0; x < w; x++ {
		count := 0
		for y := 0; y < h; y++ {
			if nearBG(x, y) {
				count++
			}
		}
		colOK[x] = float64(count)/float64(h) >= ratio
	}

	span := func(ok []bool) (int, int, bool) {
		first, last := -1, -1
		for i, v := range ok {
			if !v {
				if first == -1 {
					first = i
				}
				last = i
			}
		}
		if first == -1 {
			return 0, len(ok) - 1, false
		}
		return first, last, true
	}

	y0, y1, hasRows := span(rowOK)
	x0, x1, hasCols := span(colOK)
	if !hasRows && !hasCols {
		return im
	}
	minY := int(float64(h) * 0.1)
	if minY < 8 {
		minY = 8
	}
	minX := int(float64(w) * 0.1)
	if minX < 8 {
		minX = 8
	}
	if y1-y0+1 < minY || x1-x0+1 < minX {
		return im
	}
	if x0 == 0 && y0 == 0 && x1+1 == w && y1+1 == h {
		return im
	}
	return im.Crop(x0, y0, x1-x0+1, y1-y0+1)
}

func medianInts(values []int) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int(nil), values...)
	sort.Ints(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return float64(sorted[mid])
	}
	return (float64(sorted[mid-1]) + float64(sorted[mid])) / 2
}

// truncInt converts a non-negative float to int by truncation.
func truncInt(v float64) int { return int(v) }
