package campaignpdf

import (
	"fmt"
	"html"
	"math"
	"strings"
)

type Point struct {
	Latitude, Longitude float64
	Label, Color        string
	Hidden              bool
}
type View struct {
	Latitude, Longitude float64
	Zoom                int
}

func world(lat, lon float64) (float64, float64) {
	lat = max(-85.0511, min(85.0511, lat))
	s := math.Sin(lat * math.Pi / 180)
	return (lon + 180) / 360 * 256, (.5 - math.Log((1+s)/(1-s))/(4*math.Pi)) * 256
}
func Viewport(points []Point, detail bool) View {
	v := View{Latitude: 39, Longitude: -98, Zoom: 3}
	if len(points) == 0 {
		return v
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range points {
		x, y := world(p.Latitude, p.Longitude)
		minX = min(minX, x)
		maxX = max(maxX, x)
		minY = min(minY, y)
		maxY = max(maxY, y)
	}
	cx, cy := (minX+maxX)/2, (minY+maxY)/2
	v.Longitude = cx/256*360 - 180
	v.Latitude = math.Atan(math.Sinh(math.Pi*(1-2*cy/256))) * 180 / math.Pi
	if maxX == minX && maxY == minY {
		v.Zoom = 11
		if detail {
			v.Zoom = 17
		}
	} else {
		v.Zoom = int(math.Floor(math.Log2(min(550/max(.00001, maxX-minX), 310/max(.00001, maxY-minY)))))
		v.Zoom = max(1, min(17, v.Zoom))
	}
	return v
}
func SVG(points []Point, v View, background string) string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="640" height="400" viewBox="0 0 640 400" role="img" aria-label="Campaign location map"><rect width="640" height="400" fill="#f0f5f9"/>`)
	if background != "" {
		fmt.Fprintf(&b, `<image href="%s" width="640" height="400"/>`, html.EscapeString(background))
	} else {
		for x := 0; x <= 640; x += 64 {
			fmt.Fprintf(&b, `<path d="M %d 0 V 400" stroke="#d9e5ed" stroke-width="1"/>`, x)
		}
		for y := 0; y <= 400; y += 50 {
			fmt.Fprintf(&b, `<path d="M 0 %d H 640" stroke="#d9e5ed" stroke-width="1"/>`, y)
		}
		fmt.Fprintf(&b, `<text x="12" y="384" font-family="Arial" font-size="11" fill="#52697a">Coordinate overview - %.4f, %.4f - no street background</text>`, v.Latitude, v.Longitude)
	}
	cx, cy := world(v.Latitude, v.Longitude)
	scale := math.Exp2(float64(v.Zoom))
	for _, p := range points {
		if p.Hidden {
			continue
		}
		x, y := world(p.Latitude, p.Longitude)
		x = 320 + (x-cx)*scale
		y = 200 + (y-cy)*scale
		fmt.Fprintf(&b, `<g><circle cx="%.3f" cy="%.3f" r="12" fill="%s" stroke="white" stroke-width="2"/><text x="%.3f" y="%.3f" text-anchor="middle" dominant-baseline="central" font-family="Arial" font-size="10" font-weight="bold" fill="white">%s</text></g>`, x, y, p.Color, x, y, html.EscapeString(p.Label))
	}
	b.WriteString(`</svg>`)
	return b.String()
}
