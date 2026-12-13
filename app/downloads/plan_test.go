package downloads

import (
	"gohst/app/models"
	"strings"
	"testing"
)

func TestPackageCanonicalAndSafePaths(t *testing.T) {
	src := models.DownloadSource{PDF: models.CampaignPDFPayload{Document: models.CampaignPDFSnapshot{Campaign: models.Campaign{ID: 42}, Markets: []models.CampaignPDFMarket{{ID: 9, Name: "A/B", Boards: []models.CampaignPDFBoard{{Selected: true, Found: true}}}, {ID: 2, Name: "AB", Boards: []models.CampaignPDFBoard{{Selected: true, Found: true}}}}}}}
	src.Markets = []models.DownloadMarket{{ID: 9, Name: "A/B"}, {ID: 2, Name: "AB"}}
	o := models.DownloadOptions{Kind: "package", Format: "both", Selections: []models.DownloadSelection{{MarketID: 9, Types: []string{"shipping", "specs"}}, {MarketID: 2, Types: []string{"campaign"}}, {MarketID: 9, Types: []string{"specs"}}}}
	p, e := Plan(src, o)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Members) != 3 || p.Members[0].MarketID != 2 || p.Members[1].Kind != "specs" || !strings.Contains(p.Members[1].Name, "AB-2/") {
		t.Fatal(p.Members)
	}
	o.Selections = []models.DownloadSelection{{MarketID: 2, Types: []string{"campaign"}}, {MarketID: 9, Types: []string{"specs", "shipping"}}}
	other, e := Plan(src, o)
	if e != nil || p.Fingerprint != other.Fingerprint {
		t.Fatal("canonicalization changed", e)
	}
	for _, s := range []string{"../../", "CON", "prn", "LPT1"} {
		v := Part(s, "market")
		if v == s || strings.ContainsAny(v, "./\\") {
			t.Fatal(v)
		}
	}
	o.Selections = []models.DownloadSelection{{MarketID: 500, Types: []string{"specs"}}}
	if _, e = Plan(src, o); e == nil {
		t.Fatal("foreign market accepted")
	}
}
func TestDueDatesAndPhotoOccurrences(t *testing.T) {
	d, s := Due("2026-12-14 00:00:00")
	if d != "Dec 7, 2026" || s != "Dec 7, 2026" {
		t.Fatal(d, s)
	}
	d, s = Due("2026-12-16T12:00:00Z")
	if d != "Dec 9, 2026" || s != "Dec 9, 2026" {
		t.Fatal(d, s)
	}
	if d, _ = Due(""); d != "TBD" {
		t.Fatal(d)
	}
	src := models.DownloadSource{Photos: []models.DownloadPhoto{{BoardID: 1, Market: "Market", Assigned: true}, {BoardID: 1, Market: "Market", Assigned: true}, {BoardID: 2, Assigned: false}}}
	p, e := Plan(src, models.DownloadOptions{Kind: "photos", Format: "id"})
	if e != nil || len(p.Members) != 2 || p.Members[0].Name == p.Members[1].Name {
		t.Fatal(p, e)
	}
}
