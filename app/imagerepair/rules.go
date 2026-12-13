package imagerepair

import (
	"encoding/json"
	"fmt"
	"gohst/app/media"
	"gohst/app/models"
	"strconv"
	"strings"
	"unicode/utf8"
)

var Flags = []string{"blurry", "low_resolution", "too_dark", "too_bright", "poor_crop", "billboard_too_small", "obstructed", "cluttered", "wrong_face_unclear", "vendor_logo_visible", "ad_logo_detected_but_should_keep", "needs_photoshop", "no_photo", "no_issue"}
var TextFields = map[string]int{"unitNumber": 100, "locationName": 255, "address": 255, "city": 100, "zip": 20, "description": 20000}
var LookupFields = map[string]string{"marketId": "lu_market", "typeId": "lu_advertisingtype", "state": "plu_states", "bbRead": "lu_billboardread", "direction": "lu_direction"}
var NumericFields = []string{"tab18plus", "dailyEffectiveCirculation", "latitude", "longitude", "width", "height", "adWidth", "adHeight", "adLength", "loopLength"}

func Issues(i models.ImageRepairItem) []string {
	v := i.Values
	out := []string{}
	add := func(ok bool, label string) {
		if ok {
			out = append(out, label)
		}
	}
	for _, f := range []struct{ key, label string }{{"unitNumber", "Unit number"}, {"locationName", "Location"}, {"city", "City"}, {"zip", "ZIP"}, {"description", "Marketing description"}} {
		add(strings.TrimSpace(v[f.key]) == "", f.label)
	}
	for _, f := range []struct{ key, label string }{{"marketId", "Market"}, {"typeId", "Media type"}, {"state", "State"}, {"bbRead", "Read"}, {"direction", "Facing"}} {
		add(media.Zero(v[f.key]).Sign() == 0, f.label)
	}
	add(media.Zero(v["imageId"]).Sign() == 0, "Cover image")
	add(v["poorImage"] == "1", "Poor image")
	add(media.Zero(v["tab18plus"]).Sign() == 0 && media.Zero(v["dailyEffectiveCirculation"]).Sign() == 0, "Audience or DEC")
	add(media.Zero(v["latitude"]).Sign() == 0 || media.Zero(v["longitude"]).Sign() == 0, "Coordinates")
	if i.Digital {
		add(media.Zero(v["adLength"]).Sign() == 0, "Spot length")
		add(media.Zero(v["loopLength"]).Sign() == 0, "Loop length")
		add(media.Zero(v["adWidth"]).Sign() == 0 || media.Zero(v["adHeight"]).Sign() == 0, "Artwork pixels")
	} else {
		add(media.Zero(v["width"]).Sign() == 0 || media.Zero(v["height"]).Sign() == 0, "Physical dimensions")
		add(media.Zero(v["isIlluminated"]).Sign() == 0, "Illumination")
	}
	return out
}
func Validate(c models.ImageRepairCommand) map[string]string {
	p := map[string]string{}
	if len(c.Reason) > 1000 || !utf8.ValidString(c.Reason) || strings.ContainsRune(c.Reason, 0) {
		p["reason"] = "Use a reason up to 1,000 characters."
	}
	for k, v := range c.Fields {
		if n, ok := TextFields[k]; ok {
			if len(v) > n || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
				p[k] = "This value is too long or invalid."
			}
			continue
		}
		if _, ok := LookupFields[k]; ok {
			n, e := strconv.ParseInt(v, 10, 64)
			if e != nil || n < 0 {
				p[k] = "Choose a valid lookup value."
			}
			continue
		}
		if k == "isIlluminated" || k == "poorImage" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 0 || n > 2 {
				p[k] = "Choose a recorded state."
			}
			continue
		}
		found := false
		for _, f := range NumericFields {
			if f == k {
				found = true
			}
		}
		if !found {
			p[k] = "This inventory field cannot be edited here."
			continue
		}
		n, e := media.Number(v)
		if e != nil || len(v) > 24 {
			p[k] = "Enter a finite decimal number."
			continue
		}
		if k == "latitude" || k == "longitude" {
			max := "90"
			if k == "longitude" {
				max = "180"
			}
			if n.Cmp(media.Zero("-"+max)) < 0 || n.Cmp(media.Zero(max)) > 0 {
				p[k] = "Coordinate is outside the valid range."
			}
		} else if n.Sign() < 0 || n.Cmp(media.Zero("100000000000")) > 0 {
			p[k] = "Enter a nonnegative amount within the supported range."
		}
	}
	if c.Review.Rating < 0 || c.Review.Rating > 5 {
		p["rating"] = "Choose no rating or one to five stars."
	}
	if !contains([]string{"", "none", "low", "medium", "high"}, c.Review.Vehicles) {
		p["vehicles"] = "Choose a vehicle presence value."
	}
	if len(c.Review.Flags) > len(Flags) {
		p["flags"] = "Too many review flags."
	}
	for _, f := range c.Review.Flags {
		if !contains(Flags, f) {
			p["flags"] = "Choose a known review flag."
		}
	}
	for _, r := range []json.RawMessage{c.Recipe, c.Detections, c.Suggestions} {
		if len(r) > 256<<10 || len(r) > 0 && !json.Valid(r) {
			p["recipe"] = "Invalid or oversized image edit metadata."
		}
	}
	return p
}
func contains(a []string, v string) bool {
	for _, s := range a {
		if s == v {
			return true
		}
	}
	return false
}
func CheckImageSize(width, height int) error {
	if width < 1 || height < 1 || width > 16000 || height > 16000 || int64(width)*int64(height) > 40000000 {
		return fmt.Errorf("Use an image up to 16,000 pixels per side and 40 million pixels total.")
	}
	return nil
}
