package services

import (
	"gohst/app/models"
	"testing"
)

func pdfFloat(n float64) *float64 { return &n }
func TestPDFTargetsAndSharedPins(t *testing.T) {
	d := models.CampaignPDFSnapshot{MaxProximity: 10, Radius: 100, Markets: []models.CampaignPDFMarket{{ID: 1, Boards: []models.CampaignPDFBoard{{ID: 1, Found: true, ShowMap: true, Latitude: pdfFloat(40), Longitude: pdfFloat(-75)}, {ID: 2, Found: true, ShowMap: true, Latitude: pdfFloat(40), Longitude: pdfFloat(-75)}, {ID: 3, Latitude: pdfFloat(41), Longitude: pdfFloat(-75), Archived: true}}}}}
	AssignPDFTargets(&d, []models.CampaignPDFTarget{{ID: 10, Name: "Near", Latitude: pdfFloat(40.001), Longitude: pdfFloat(-75)}, {ID: 20, Name: "Outside campaign proximity", Latitude: pdfFloat(40.5), Longitude: pdfFloat(-75)}})
	PlanPDFPins(&d)
	if len(d.Markets[0].Targets) != 1 || d.Markets[0].Targets[0].ID != 10 {
		t.Fatal("targets did not honor campaign proximity")
	}
	b := d.Markets[0].Boards
	if b[0].Pin != "A" || b[1].Pin != "A" || b[2].Pin != "" {
		t.Fatal("shared/archived coordinates handled incorrectly")
	}
	if b[0].InRange != 1 {
		t.Fatal("excluded target included in radius count", b[0].InRange)
	}
}
