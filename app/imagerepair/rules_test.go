package imagerepair

import (
	"gohst/app/models"
	"testing"
)

func TestSourceCompletenessRulesKeepIndependentRequirements(t *testing.T) {
	i := models.ImageRepairItem{Values: map[string]string{"unitNumber": "U1", "locationName": "Main at Oak", "city": "City", "zip": "12345", "description": "Recorded description", "marketId": "1", "typeId": "2", "state": "1", "bbRead": "1", "direction": "1", "imageId": "4", "poorImage": "0", "tab18plus": "1000", "dailyEffectiveCirculation": "0", "latitude": "40", "longitude": "-70", "height": "168", "width": "576", "isIlluminated": "2"}}
	if len(Issues(i)) != 0 {
		t.Fatal(Issues(i))
	}
	i.Digital = true
	if len(Issues(i)) != 3 {
		t.Fatal("digital requirements conflated", Issues(i))
	}
	i.Values["adLength"] = "7"
	i.Values["loopLength"] = "56"
	i.Values["adWidth"] = "576"
	i.Values["adHeight"] = "1856"
	if len(Issues(i)) != 0 {
		t.Fatal(Issues(i))
	}
	i.Values["tab18plus"] = "0"
	if len(Issues(i)) != 1 {
		t.Fatal("audience missing not detected")
	}
}
func TestPanelAndProtectedRegionValidation(t *testing.T) {
	if _, e := ValidateOptions([]byte(`{"ad_panels":[[{"x":0,"y":0},{"x":1,"y":1},{"x":1,"y":0},{"x":0,"y":1}]]}`), 100, 50); e == nil {
		t.Fatal("crossing panel accepted")
	}
	if _, e := ValidateOptions([]byte(`{"protected_creative":{"x":90,"y":0,"width":30,"height":20}}`), 100, 50); e == nil {
		t.Fatal("out-of-bounds protected area accepted")
	}
	if _, e := ValidateOptions([]byte(`{"traffic":"heavy","framing":"professional","ad_panels":[[{"x":0,"y":0},{"x":1,"y":0},{"x":1,"y":1},{"x":0,"y":1}]]}`), 100, 50); e != nil {
		t.Fatal(e)
	}
}
