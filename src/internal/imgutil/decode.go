// Package imgutil implements the image decoding and preprocessing primitives
// used by the monster-icon matcher.
package imgutil

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"unicode"

	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	// MaxBody is the upload limit shared with the HTTP layer.
	MaxBody = 32 * 1024 * 1024
	// MaxImagePixels matches the Python server's decompression-bomb limit.
	MaxImagePixels = 40_000_000
)

// BadImageError marks an image that cannot be decoded or is not acceptable.
type BadImageError struct {
	Message string
}

func (e *BadImageError) Error() string { return e.Message }

// IsBadImage reports whether err was caused by invalid image input.
func IsBadImage(err error) bool {
	var target *BadImageError
	return errors.As(err, &target)
}

func bad(format string, args ...any) error {
	return &BadImageError{Message: fmt.Sprintf(format, args...)}
}

// DecodeBase64 decodes an upload supplied as base64 or a data URL.
func DecodeBase64(value string) (image.Image, error) {
	raw, err := DecodeBase64Bytes(value)
	if err != nil {
		return nil, err
	}
	return DecodeBytes(raw)
}

// DecodeBase64Bytes decodes a base64 or data URL payload to raw bytes without
// interpreting the image format.
func DecodeBase64Bytes(value string) ([]byte, error) {
	text := stripWhitespace(value)
	if text == "" {
		return nil, bad("empty image_base64")
	}
	if strings.HasPrefix(text, "data:") {
		header, payload, ok := strings.Cut(text, ",")
		if !ok {
			return nil, bad("malformed data URL")
		}
		if !strings.Contains(strings.ToLower(header), "base64") {
			return nil, bad("data URL must be base64-encoded")
		}
		text = payload
	}

	text = strings.ReplaceAll(text, "-", "+")
	text = strings.ReplaceAll(text, "_", "/")

	// Match Python's permissive base64 decoder: padding is added based on the
	// raw text length, non-alphabet characters are discarded, and the payload
	// must still end up with enough padding to complete the final quantum.
	padded := text + strings.Repeat("=", (4-len(text)%4)%4)
	var filtered strings.Builder
	filtered.Grow(len(padded))
	for i := 0; i < len(padded); i++ {
		c := padded[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=' {
			filtered.WriteByte(c)
		}
	}
	clean := filtered.String()
	padding := strings.Count(clean, "=")
	data := strings.ReplaceAll(clean, "=", "")
	if len(data)%4 == 1 {
		return nil, bad("invalid base64: data characters (mod 4) cannot be 1")
	}
	needed := (4 - len(data)%4) % 4
	if padding < needed {
		return nil, bad("invalid base64: incorrect padding")
	}
	raw, err := base64.StdEncoding.DecodeString(data + strings.Repeat("=", needed))
	if err != nil {
		return nil, bad("invalid base64: %v", err)
	}
	return raw, nil
}

// DecodeBytes decodes raw image bytes and applies EXIF orientation.
func DecodeBytes(raw []byte) (image.Image, error) {
	img, _, err := DecodeBytesWithFormat(raw)
	return img, err
}

// DecodeBytesWithFormat mirrors DecodeBytes but also returns the detected
// format name (png, jpeg, webp, ...).
func DecodeBytesWithFormat(raw []byte) (image.Image, string, error) {
	if len(raw) == 0 {
		return nil, "", bad("empty image data")
	}
	if len(raw) > MaxBody {
		return nil, "", bad("image is too large (max 32 MB)")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", bad("cannot decode image: %v", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 ||
		int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return nil, "", bad("image dimensions are too large")
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", bad("cannot decode image: %v", err)
	}
	if orientation := jpegOrientation(raw); orientation != 1 {
		img = ApplyOrientation(img, orientation)
	}
	return img, format, nil
}

// Decode is an alias for DecodeBytes.
func Decode(raw []byte) (image.Image, error) { return DecodeBytes(raw) }

func stripWhitespace(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ApplyOrientation transforms an image according to the EXIF orientation
// values 2..8. Values outside that range return the image unchanged.
func ApplyOrientation(img image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return img
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w == 0 || h == 0 {
		return img
	}
	dstW, dstH := w, h
	if orientation >= 5 {
		dstW, dstH = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		for x := 0; x < dstW; x++ {
			var sx, sy int
			switch orientation {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			dst.Set(x, y, img.At(bounds.Min.X+sx, bounds.Min.Y+sy))
		}
	}
	return dst
}

// ClampUint8 rounds and clamps a float value to the byte range.
func ClampUint8(v float64) uint8 {
	if math.IsNaN(v) {
		return 0
	}
	v = math.Round(v)
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}
