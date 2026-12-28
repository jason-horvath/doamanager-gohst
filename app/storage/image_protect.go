package storage

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math"
)

func restoreProtectedImage(source, edited []byte, x, y, width, height float64) ([]byte, error) {
	a, _, e := image.Decode(bytes.NewReader(source))
	if e != nil {
		return nil, e
	}
	b, _, e := image.Decode(bytes.NewReader(edited))
	if e != nil {
		return nil, e
	}
	bounds := b.Bounds()
	if int64(bounds.Dx())*int64(bounds.Dy()) > 40000000 {
		return nil, errors.New("provider image too large")
	}
	out := image.NewRGBA(bounds)
	draw.Draw(out, bounds, b, bounds.Min, draw.Src)
	sx := float64(bounds.Dx()) / float64(a.Bounds().Dx())
	sy := float64(bounds.Dy()) / float64(a.Bounds().Dy())
	left, top, right, bottom := int(math.Round(x*sx)), int(math.Round(y*sy)), int(math.Round((x+width)*sx)), int(math.Round((y+height)*sy))
	for py := max(0, top); py < min(bounds.Dy(), bottom); py++ {
		for px := max(0, left); px < min(bounds.Dx(), right); px++ {
			ax, ay := int(float64(px)/sx), int(float64(py)/sy)
			out.Set(px, py, a.At(ax, ay))
		}
	}
	var encoded bytes.Buffer
	e = png.Encode(&encoded, out)
	return encoded.Bytes(), e
}
