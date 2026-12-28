package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
)

type StreetViewOptions struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Heading   float64 `json:"heading"`
	Pitch     float64 `json:"pitch"`
	FOV       float64 `json:"fov"`
	Approach  string  `json:"approach"`
}

func (p *InventoryImageProcessor) streetView(ctx context.Context, options json.RawMessage) (models.ImageProcessResult, error) {
	var o StreetViewOptions
	var out models.ImageProcessResult
	if json.Unmarshal(options, &o) != nil {
		return out, errors.New("invalid street view options")
	}
	distance := map[string]float64{"near": 0, "medium": 50, "far": 150}[o.Approach]
	cameraLat := o.Latitude - distance*math.Cos(o.Heading*math.Pi/180)/111320
	cameraLon := o.Longitude - distance*math.Sin(o.Heading*math.Pi/180)/(111320*math.Cos(o.Latitude*math.Pi/180))
	client := p.Client
	if client == nil {
		client = &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	}
	base := p.StreetViewURL
	if base == "" {
		base = "https://maps.googleapis.com/maps/api/streetview"
	}
	values := url.Values{"location": {fmt.Sprintf("%.7f,%.7f", cameraLat, cameraLon)}, "key": {p.StreetViewKey}, "source": {"outdoor"}, "radius": {"100"}}
	request, e := http.NewRequestWithContext(ctx, "GET", base+"/metadata?"+values.Encode(), nil)
	if e != nil {
		return out, e
	}
	response, e := client.Do(request)
	if e != nil {
		return out, errors.New("street view metadata unavailable")
	}
	defer response.Body.Close()
	var meta struct {
		Status   string `json:"status"`
		Pano     string `json:"pano_id"`
		Location struct {
			Lat float64 `json:"lat"`
			Lng float64 `json:"lng"`
		} `json:"location"`
		Date      string `json:"date"`
		Copyright string `json:"copyright"`
	}
	if response.StatusCode != 200 || json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&meta) != nil || meta.Status != "OK" || meta.Pano == "" {
		return out, errors.New("no outdoor panorama available")
	}
	values = url.Values{"pano": {meta.Pano}, "key": {p.StreetViewKey}, "size": {"640x640"}, "heading": {strconv.FormatFloat(o.Heading, 'f', 2, 64)}, "pitch": {strconv.FormatFloat(o.Pitch, 'f', 2, 64)}, "fov": {strconv.FormatFloat(o.FOV, 'f', 2, 64)}, "return_error_code": {"true"}}
	request, e = http.NewRequestWithContext(ctx, "GET", base+"?"+values.Encode(), nil)
	if e != nil {
		return out, e
	}
	response, e = client.Do(request)
	if e != nil {
		return out, errors.New("street view image unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return out, errors.New("street view image unavailable")
	}
	out.Image, e = io.ReadAll(io.LimitReader(response.Body, (16<<20)+1))
	if e != nil {
		return out, e
	}
	out.Metadata, _ = json.Marshal(map[string]any{"provider": "Google Street View", "panorama_id": meta.Pano, "date": meta.Date, "attribution": meta.Copyright, "camera": meta.Location, "view": o})
	return out, nil
}
