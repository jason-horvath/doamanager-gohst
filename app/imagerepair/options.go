package imagerepair

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
)

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}
type Region struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}
type AssistOptions struct {
	Traffic    string          `json:"traffic"`
	Framing    string          `json:"framing"`
	SideBySide bool            `json:"side_by_side"`
	GenericAds bool            `json:"generic_ads"`
	Panels     [][]Point       `json:"ad_panels"`
	Protected  *Region         `json:"protected_creative"`
	Recipe     json.RawMessage `json:"recipe"`
}

func ValidateOptions(raw []byte, width, height int) (json.RawMessage, error) {
	var o AssistOptions
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&o) != nil {
		return nil, errors.New("Review the image tool options.")
	}
	if o.Traffic == "" {
		o.Traffic = "medium"
	}
	if o.Framing == "" {
		o.Framing = "none"
	}
	if !contains([]string{"auto", "medium", "heavy"}, o.Traffic) || !contains([]string{"none", "professional", "elevated"}, o.Framing) {
		return nil, errors.New("Choose a valid traffic and framing setting.")
	}
	if len(o.Panels) > 6 {
		return nil, errors.New("Mark at most six ad panels.")
	}
	for _, panel := range o.Panels {
		if len(panel) != 4 {
			return nil, errors.New("Each ad panel requires four corners.")
		}
		sign := 0.0
		for idx, p := range panel {
			if math.IsNaN(p.X) || math.IsNaN(p.Y) || p.X < 0 || p.Y < 0 || p.X > 1 || p.Y > 1 {
				return nil, errors.New("Ad panel corners must be inside the image.")
			}
			b, c := panel[(idx+1)%4], panel[(idx+2)%4]
			cross := (b.X-p.X)*(c.Y-b.Y) - (b.Y-p.Y)*(c.X-b.X)
			if math.Abs(cross) < .000001 || sign != 0 && sign*cross <= 0 {
				return nil, errors.New("Mark a non-crossing four-sided ad panel.")
			}
			sign = cross
		}
	}
	if p := o.Protected; p != nil {
		if p.X < 0 || p.Y < 0 || p.Width <= 0 || p.Height <= 0 || p.X+p.Width > float64(width) || p.Y+p.Height > float64(height) {
			return nil, errors.New("The protected creative must be inside the image.")
		}
	}
	return json.Marshal(o)
}
