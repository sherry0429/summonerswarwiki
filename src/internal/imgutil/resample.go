package imgutil

import "math"

type contribution struct {
	index   []int
	weights []float64
}

func lanczos3(x float64) float64 {
	if x == 0 {
		return 1
	}
	ax := math.Abs(x)
	if ax >= 3 {
		return 0
	}
	sinc := func(v float64) float64 {
		if v == 0 {
			return 1
		}
		pv := math.Pi * v
		return math.Sin(pv) / pv
	}
	return sinc(x) * sinc(x/3)
}

func buildContributions(dst, src int) []contribution {
	out := make([]contribution, dst)
	if dst <= 0 || src <= 0 {
		return out
	}
	scale := float64(src) / float64(dst)
	supportScale := 1.0
	if scale > 1 {
		supportScale = scale
	}
	support := 3.0 * supportScale
	for d := 0; d < dst; d++ {
		center := (float64(d) + 0.5) * scale
		lo := int(math.Ceil(center - support - 0.5))
		hi := int(math.Floor(center + support - 0.5))
		if lo < 0 {
			lo = 0
		}
		if hi >= src {
			hi = src - 1
		}
		if hi < lo {
			// Extremely small image: clamp to the nearest source pixel.
			idx := int(math.Floor(center))
			if idx < 0 {
				idx = 0
			}
			if idx >= src {
				idx = src - 1
			}
			out[d] = contribution{index: []int{idx}, weights: []float64{1}}
			continue
		}
		idx := make([]int, 0, hi-lo+1)
		weights := make([]float64, 0, hi-lo+1)
		var sum float64
		for i := lo; i <= hi; i++ {
			w := lanczos3((float64(i) + 0.5 - center) / supportScale)
			if w == 0 {
				continue
			}
			idx = append(idx, i)
			weights = append(weights, w)
			sum += w
		}
		if sum == 0 {
			idx = idx[:0]
			weights = weights[:0]
			nearest := int(math.Round(center - 0.5))
			if nearest < 0 {
				nearest = 0
			}
			if nearest >= src {
				nearest = src - 1
			}
			idx = append(idx, nearest)
			weights = append(weights, 1)
		} else {
			for i := range weights {
				weights[i] /= sum
			}
		}
		out[d] = contribution{index: idx, weights: weights}
	}
	return out
}

// ResizeRGB resizes an RGB image with a Lanczos-3 filter.
func ResizeRGB(im *RGB, dstW, dstH int) *RGB {
	if dstW <= 0 || dstH <= 0 || im.W <= 0 || im.H <= 0 {
		return NewRGB(maxInt(dstW, 0), maxInt(dstH, 0))
	}
	horizontal := im
	if dstW != im.W {
		contrib := buildContributions(dstW, im.W)
		tmp := NewRGB(dstW, im.H)
		for y := 0; y < im.H; y++ {
			for x := 0; x < dstW; x++ {
				c := contrib[x]
				var r, g, b float64
				row := y * im.W * 3
				for k, sx := range c.index {
					w := c.weights[k]
					p := row + sx*3
					r += w * float64(im.Pix[p])
					g += w * float64(im.Pix[p+1])
					b += w * float64(im.Pix[p+2])
				}
				p := (y*dstW + x) * 3
				tmp.Pix[p] = ClampUint8(r)
				tmp.Pix[p+1] = ClampUint8(g)
				tmp.Pix[p+2] = ClampUint8(b)
			}
		}
		horizontal = tmp
	}
	if dstH == im.H {
		return horizontal
	}
	contrib := buildContributions(dstH, im.H)
	out := NewRGB(dstW, dstH)
	for y := 0; y < dstH; y++ {
		c := contrib[y]
		for x := 0; x < dstW; x++ {
			var r, g, b float64
			for k, sy := range c.index {
				w := c.weights[k]
				p := (sy*dstW + x) * 3
				r += w * float64(horizontal.Pix[p])
				g += w * float64(horizontal.Pix[p+1])
				b += w * float64(horizontal.Pix[p+2])
			}
			p := (y*dstW + x) * 3
			out.Pix[p] = ClampUint8(r)
			out.Pix[p+1] = ClampUint8(g)
			out.Pix[p+2] = ClampUint8(b)
		}
	}
	return out
}

func resizeGray(im *Gray, dstW, dstH int) *Gray {
	if dstW <= 0 || dstH <= 0 || im.W <= 0 || im.H <= 0 {
		return &Gray{W: maxInt(dstW, 0), H: maxInt(dstH, 0), Pix: []byte{}}
	}
	horizontal := im
	if dstW != im.W {
		contrib := buildContributions(dstW, im.W)
		tmp := &Gray{W: dstW, H: im.H, Pix: make([]byte, dstW*im.H)}
		for y := 0; y < im.H; y++ {
			for x := 0; x < dstW; x++ {
				c := contrib[x]
				var sum float64
				row := y * im.W
				for k, sx := range c.index {
					sum += c.weights[k] * float64(im.Pix[row+sx])
				}
				tmp.Pix[y*dstW+x] = ClampUint8(sum)
			}
		}
		horizontal = tmp
	}
	if dstH == im.H {
		return horizontal
	}
	contrib := buildContributions(dstH, im.H)
	out := &Gray{W: dstW, H: dstH, Pix: make([]byte, dstW*dstH)}
	for y := 0; y < dstH; y++ {
		c := contrib[y]
		for x := 0; x < dstW; x++ {
			var sum float64
			for k, sy := range c.index {
				sum += c.weights[k] * float64(horizontal.Pix[sy*dstW+x])
			}
			out.Pix[y*dstW+x] = ClampUint8(sum)
		}
	}
	return out
}

// GaussianBlurRGB applies a separable Gaussian blur to an RGB image.
func GaussianBlurRGB(im *RGB, sigma float64) *RGB {
	if sigma <= 0 || im.W == 0 || im.H == 0 {
		return im
	}
	radius := int(math.Ceil(sigma * 3))
	if radius < 1 {
		radius = 1
	}
	kernel := make([]float64, 2*radius+1)
	var total float64
	for i := -radius; i <= radius; i++ {
		v := math.Exp(-0.5 * (float64(i) / sigma) * (float64(i) / sigma))
		kernel[i+radius] = v
		total += v
	}
	for i := range kernel {
		kernel[i] /= total
	}
	tmp := NewRGB(im.W, im.H)
	for y := 0; y < im.H; y++ {
		for x := 0; x < im.W; x++ {
			var r, g, b float64
			for k := -radius; k <= radius; k++ {
				sx := x + k
				if sx < 0 {
					sx = 0
				} else if sx >= im.W {
					sx = im.W - 1
				}
				p := (y*im.W + sx) * 3
				w := kernel[k+radius]
				r += w * float64(im.Pix[p])
				g += w * float64(im.Pix[p+1])
				b += w * float64(im.Pix[p+2])
			}
			p := (y*im.W + x) * 3
			tmp.Pix[p] = ClampUint8(r)
			tmp.Pix[p+1] = ClampUint8(g)
			tmp.Pix[p+2] = ClampUint8(b)
		}
	}
	out := NewRGB(im.W, im.H)
	for y := 0; y < im.H; y++ {
		for x := 0; x < im.W; x++ {
			var r, g, b float64
			for k := -radius; k <= radius; k++ {
				sy := y + k
				if sy < 0 {
					sy = 0
				} else if sy >= im.H {
					sy = im.H - 1
				}
				p := (sy*im.W + x) * 3
				w := kernel[k+radius]
				r += w * float64(tmp.Pix[p])
				g += w * float64(tmp.Pix[p+1])
				b += w * float64(tmp.Pix[p+2])
			}
			p := (y*im.W + x) * 3
			out.Pix[p] = ClampUint8(r)
			out.Pix[p+1] = ClampUint8(g)
			out.Pix[p+2] = ClampUint8(b)
		}
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
