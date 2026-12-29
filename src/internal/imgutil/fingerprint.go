package imgutil

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"image"
	"math"
	"sort"
)

const (
	// Canon is the side of the colour fingerprint.
	Canon = 32
	// HashWeight is the contribution of the perceptual hash.
	HashWeight = 0.10
	// FeatureDim is the flattened colour-vector size.
	FeatureDim = Canon * Canon * 3
)

// Crops are the nested centre-crop fractions stored for each icon.
var Crops = []float64{1.0, 0.9, 0.8, 0.7, 0.6}

const (
	// VerifyHashThreshold is the structural gate for non-card queries.
	VerifyHashThreshold = 0.65
	// MinMatchScore is the minimum combined score for a candidate to match.
	MinMatchScore = 0.55
)

const (
	tileAspectMin      = 0.75
	tileBandDensityMin = 0.17
	tileBandDensityMax = 0.26
	tileBandSpanMin    = 0.58
	tileBandSpanMax    = 0.78
	tileFrameStdMax    = 0.18
)

// TileMetrics describes the UI-furniture measurements for an in-game card.
type TileMetrics struct {
	BandDensity float64
	BandSpan    float64
	BandY       int
	FrameStd    float64
	ElementHint string
	BadgeHue    *float64
	BadgeSat    *float64
}

// QueryFingerprint is the fingerprint of an uploaded query image.
type QueryFingerprint struct {
	Colour     []float32 // K*FeatureDim
	Hash       []int8    // 63
	CropHashes []int8    // K*63
	Crops      int
}

// StoredFingerprint is the fingerprint of a stored icon.
type StoredFingerprint struct {
	Colour      []float32 // 5*FeatureDim
	Hash        []int8
	CropHashes  []int8
	ContentHash string
}

var dct32 = makeDCT(32)

func makeDCT(n int) [][]float64 {
	mat := make([][]float64, n)
	for k := 0; k < n; k++ {
		mat[k] = make([]float64, n)
		scale := math.Sqrt(1.0 / float64(n))
		if k != 0 {
			scale = math.Sqrt(2.0 / float64(n))
		}
		for i := 0; i < n; i++ {
			mat[k][i] = math.Cos(math.Pi*float64(2*i+1)*float64(k)/(2*float64(n))) * scale
		}
	}
	return mat
}

// ColourVector computes the standardised luminance/opponent-colour vector of a
// 32x32 crop.
func ColourVector(im *RGB) []float32 {
	resized := ResizeRGB(im, Canon, Canon)
	blurred := GaussianBlurRGB(resized, 0.7)
	vec := make([]float64, FeatureDim)
	var sum float64
	for i := 0; i < Canon*Canon; i++ {
		r := float64(blurred.Pix[i*3]) / 255.0
		g := float64(blurred.Pix[i*3+1]) / 255.0
		b := float64(blurred.Pix[i*3+2]) / 255.0
		lum := 0.299*r + 0.587*g + 0.114*b
		c1 := r - g
		c2 := (r+g)*0.5 - b
		base := i * 3
		vec[base] = lum
		vec[base+1] = c1
		vec[base+2] = c2
		sum += lum + c1 + c2
	}
	mean := sum / float64(FeatureDim)
	var variance float64
	for i := range vec {
		d := vec[i] - mean
		vec[i] = d
		variance += d * d
	}
	std := math.Sqrt(variance / float64(FeatureDim))
	out := make([]float32, FeatureDim)
	if std < 1e-6 {
		for i, v := range vec {
			out[i] = float32(v)
		}
		return out
	}
	for i, v := range vec {
		out[i] = float32(v / std)
	}
	return out
}

// phashVector computes the 63-bit DCT perceptual hash as +-1 values.
func phashVector(im *RGB) []int8 {
	square := im.CenterSquare()
	gray := square.Gray()
	g := resizeGray(gray, 32, 32)
	tmp := make([]float64, 32*32)
	for r := 0; r < 32; r++ {
		for c := 0; c < 32; c++ {
			var sum float64
			for k := 0; k < 32; k++ {
				sum += dct32[r][k] * float64(g.Pix[k*32+c])
			}
			tmp[r*32+c] = sum
		}
	}
	d := make([]float64, 32*32)
	for r := 0; r < 32; r++ {
		for c := 0; c < 32; c++ {
			var sum float64
			for k := 0; k < 32; k++ {
				sum += tmp[r*32+k] * dct32[c][k]
			}
			d[r*32+c] = sum
		}
	}
	low := make([]float64, 0, 63)
	for r := 0; r < 8; r++ {
		for c := 0; c < 8; c++ {
			if r == 0 && c == 0 {
				continue
			}
			low = append(low, d[r*32+c])
		}
	}
	sorted := append([]float64(nil), low...)
	sort.Float64s(sorted)
	median := sorted[len(sorted)/2]
	out := make([]int8, len(low))
	for i, v := range low {
		if v > median {
			out[i] = 1
		} else {
			out[i] = -1
		}
	}
	return out
}

func dedupeCrops(crops []*RGB) []*RGB {
	seen := make(map[string]bool, len(crops))
	out := make([]*RGB, 0, len(crops))
	for _, crop := range crops {
		sum := sha1.Sum(crop.Pix)
		key := fmt.Sprintf("%dx%d:%s", crop.W, crop.H, hex.EncodeToString(sum[:]))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, crop)
	}
	return out
}

// QueryFingerprintOf builds a fingerprint for an uploaded image.
func QueryFingerprintOf(img image.Image) *QueryFingerprint {
	rgb := ToRGB(img)
	maxSide := rgb.W
	if rgb.H > maxSide {
		maxSide = rgb.H
	}
	if maxSide > 1200 {
		scale := 1200.0 / float64(maxSide)
		newW := int(float64(rgb.W) * scale)
		newH := int(float64(rgb.H) * scale)
		if newW < 1 {
			newW = 1
		}
		if newH < 1 {
			newH = 1
		}
		rgb = ResizeRGB(rgb, newW, newH)
	}
	trimmed := rgb.TrimUniformBorder(16, 0.98)
	square := trimmed.CenterSquare()
	crops := []*RGB{trimmed, square}
	for _, f := range Crops {
		crops = append(crops, square.CropFraction(f))
	}
	crops = dedupeCrops(crops)
	out := &QueryFingerprint{
		Colour:     make([]float32, 0, len(crops)*FeatureDim),
		CropHashes: make([]int8, 0, len(crops)*63),
		Crops:      len(crops),
	}
	for _, crop := range crops {
		out.Colour = append(out.Colour, ColourVector(crop)...)
		out.CropHashes = append(out.CropHashes, phashVector(crop)...)
	}
	out.Hash = phashVector(square)
	return out
}

// StoredFingerprintOf builds a fingerprint for a stored icon.
func StoredFingerprintOf(img image.Image) *StoredFingerprint {
	rgb := ToRGB(img)
	trimmed := rgb.TrimUniformBorder(16, 0.98)
	square := trimmed.CenterSquare()
	out := &StoredFingerprint{
		Colour:     make([]float32, 0, len(Crops)*FeatureDim),
		CropHashes: make([]int8, 0, len(Crops)*63),
	}
	for _, f := range Crops {
		crop := square.CropFraction(f)
		out.Colour = append(out.Colour, ColourVector(crop)...)
		out.CropHashes = append(out.CropHashes, phashVector(crop)...)
	}
	out.Hash = phashVector(square)
	sum := sha1.Sum(rgb.Pix)
	out.ContentHash = hex.EncodeToString(sum[:])
	return out
}

// DetectMonsterTile detects the PvP "monster card" frame used by the game.
func DetectMonsterTile(img image.Image) (bool, TileMetrics) {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w < 24 || h < 24 {
		return false, TileMetrics{}
	}
	minSide, maxSide := w, h
	if h < w {
		minSide, maxSide = h, w
	}
	if float64(minSide)/float64(maxSide) < tileAspectMin {
		return false, TileMetrics{}
	}
	rgb := ResizeRGB(ToRGB(img), 96, 96)
	a := make([]float64, 96*96*3)
	var sum, sumSq float64
	for i, v := range rgb.Pix {
		f := float64(v) / 255.0
		a[i] = f
		sum += f
		sumSq += f * f
	}
	n := float64(len(a))
	mean := sum / n
	variance := sumSq/n - mean*mean
	if variance < 0 {
		variance = 0
	}
	if math.Sqrt(variance) < 0.04 {
		return false, TileMetrics{}
	}

	magenta := make([]bool, 96*96)
	for i := 0; i < 96*96; i++ {
		r := a[i*3]
		g := a[i*3+1]
		b := a[i*3+2]
		magenta[i] = r > 0.28 && b > 0.24 && (r-g) > 0.18 && (b-g) > 0.14
	}

	bandH := truncInt(96 * 0.24)
	bestDensity, bestSpan := 0.0, 0.0
	bestY := 0
	for y := truncInt(96 * 0.02); y < truncInt(96*0.45)-bandH+1; y += 2 {
		spanCount := 0
		totalTrue := 0
		for x := 0; x < 96; x++ {
			count := 0
			for dy := 0; dy < bandH; dy++ {
				if magenta[(y+dy)*96+x] {
					count++
				}
			}
			totalTrue += count
			if float64(count)/float64(bandH) > 0.10 {
				spanCount++
			}
		}
		span := float64(spanCount) / 96.0
		if span < 0.5 {
			continue
		}
		density := float64(totalTrue) / float64(bandH*96)
		if density*span > bestDensity*bestSpan {
			bestDensity, bestSpan, bestY = density, span, y
		}
	}

	stripStd := func(y0, y1, x0, x1 int) float64 {
		total := (y1 - y0) * (x1 - x0)
		if total <= 0 {
			return 0
		}
		// Compute per-channel standard deviations and return their mean.
		var result float64
		for c := 0; c < 3; c++ {
			var channelSum, channelSq float64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					v := a[(y*96+x)*3+c]
					channelSum += v
					channelSq += v * v
				}
			}
			m := channelSum / float64(total)
			v := channelSq/float64(total) - m*m
			if v < 0 {
				v = 0
			}
			result += math.Sqrt(v)
		}
		return result / 3
	}

	frameStd := 0.0
	for _, s := range [][4]int{
		{2, 6, 8, 88},
		{90, 94, 8, 88},
		{8, 88, 2, 6},
		{8, 88, 90, 94},
	} {
		if v := stripStd(s[0], s[1], s[2], s[3]); v > frameStd {
			frameStd = v
		}
	}

	detected := bestDensity >= tileBandDensityMin && bestDensity <= tileBandDensityMax &&
		bestSpan >= tileBandSpanMin && bestSpan <= tileBandSpanMax &&
		frameStd < tileFrameStdMax && bestDensity < 0.60

	metrics := TileMetrics{
		BandDensity: round(bestDensity, 4),
		BandSpan:    round(bestSpan, 4),
		BandY:       bestY,
		FrameStd:    round(frameStd, 4),
	}
	if detected {
		hint, hue, sat := badgeElementHint(a)
		metrics.ElementHint = hint
		if hue != nil {
			v := round(*hue, 1)
			metrics.BadgeHue = &v
		}
		if sat != nil {
			v := round(*sat, 2)
			metrics.BadgeSat = &v
		}
	}
	return detected, metrics
}

func badgeElementHint(a []float64) (string, *float64, *float64) {
	// Bottom-left badge area on the 96x96 card.
	y0, y1 := truncInt(96*0.71), truncInt(96*0.94)
	x0, x1 := truncInt(96*0.06), truncInt(96*0.28)
	type pixel struct{ r, g, b, hi, sat float64 }
	pixels := make([]pixel, 0, (y1-y0)*(x1-x0))
	var saturated []float64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := (y*96 + x) * 3
			r, g, b := a[i], a[i+1], a[i+2]
			hi := math.Max(r, math.Max(g, b))
			lo := math.Min(r, math.Min(g, b))
			sat := (hi - lo) / math.Max(hi, 1e-6)
			pixels = append(pixels, pixel{r, g, b, hi, sat})
			if hi > 0.22 {
				saturated = append(saturated, sat)
			}
		}
	}
	if len(saturated) < 30 {
		return "", nil, nil
	}
	sort.Float64s(saturated)
	satP75 := percentile75(saturated)
	if satP75 < 0.35 {
		v := satP75
		return "Light", nil, &v
	}
	threshold := math.Max(0.40, satP75)
	selected := make([]pixel, 0, len(pixels))
	for _, px := range pixels {
		if px.hi > 0.22 && px.sat >= threshold {
			selected = append(selected, px)
		}
	}
	if len(selected) < 20 {
		return "", nil, nil
	}
	var sumSin, sumCos float64
	valid := 0
	for _, px := range selected {
		diff := px.hi - math.Min(px.r, math.Min(px.g, px.b))
		if diff <= 1e-6 {
			continue
		}
		valid++
		var hue float64
		switch {
		case px.hi == px.r:
			hue = 60 * math.Mod((px.g-px.b)/diff, 6.0)
		case px.hi == px.g:
			hue = 60 * ((px.b-px.r)/diff + 2.0)
		default:
			hue = 60 * ((px.r-px.g)/diff + 4.0)
		}
		hue = math.Mod(hue, 360.0)
		rad := hue * math.Pi / 180.0
		sumSin += math.Sin(rad)
		sumCos += math.Cos(rad)
	}
	if valid < 20 {
		return "", nil, nil
	}
	if sumSin == 0 && sumCos == 0 {
		return "", nil, nil
	}
	mean := math.Atan2(sumSin/float64(valid), sumCos/float64(valid))
	H := math.Mod(mean*180.0/math.Pi+360.0, 360.0)
	sat := satP75
	var hint string
	switch {
	case H < 30.0 || H >= 330.0:
		hint = "Fire"
	case H < 170.0:
		hint = "Wind"
	case H < 255.0:
		hint = "Water"
	default:
		hint = "Dark"
	}
	return hint, &H, &sat
}

func percentile75(sorted []float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := float64(len(sorted)-1) * 0.75
	lower := int(math.Floor(rank))
	frac := rank - float64(lower)
	if lower+1 < len(sorted) {
		return sorted[lower]*(1-frac) + sorted[lower+1]*frac
	}
	return sorted[lower]
}

func round(v float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.Round(v*scale) / scale
}
