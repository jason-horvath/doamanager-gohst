package planner

import (
	"gohst/app/models"
	"strings"
	"testing"
)

func TestDiscoveryReferenceAndQuoteStates(t *testing.T) {
	for _, id := range ReferenceIDs() {
		if ReferenceBrand(id, "Regional inventory") == "" {
			t.Fatal("Missing source alias", id)
		}
	}
	for _, v := range []struct{ name, brand string }{{"  Lamar / Reading  ", "lamar"}, {"OUTFRONT Orlando", "outfront"}, {"Clear Channel Boston", "clear_channel"}, {"Other Lamar company", ""}, {"Map Vendor", ""}} {
		if got := ReferenceBrand(1, v.name); got != v.brand {
			t.Fatal(v, got)
		}
	}
	base := models.MediaQuote{Origin: "source", ID: 1, Available: 1, Rate: "100", Start: "2027-01-01", End: "2027-01-28"}
	for _, v := range []struct {
		state  string
		change func(*DiscoveryRow)
	}{{"missing", func(r *DiscoveryRow) { r.Quote = nil }}, {"declined", func(r *DiscoveryRow) { r.Quote.Available = 2 }}, {"hidden", func(r *DiscoveryRow) { r.Hidden = true }}, {"generated", func(r *DiscoveryRow) { r.Generated = true }}, {"invalid_price", func(r *DiscoveryRow) { r.Quote.Rate = "0" }}, {"dates", func(r *DiscoveryRow) { r.Quote.End = "2027-01-27" }}, {"dates", func(r *DiscoveryRow) { r.Quote.Start = "not a date" }}, {"unanswered", func(r *DiscoveryRow) { r.Quote.Available = 0 }}, {"available", func(r *DiscoveryRow) {}}} {
		quote := base
		r := DiscoveryRow{Quote: &quote}
		v.change(&r)
		if got := DiscoveryStatus(r, "2027-01-01", "2027-01-28"); got != v.state {
			t.Fatal(v.state, got)
		}
	}
	row := DiscoveryRow{Quote: &base, VendorRequestState: "declined"}
	if got := DiscoveryStatus(row, "2027-01-01", "2027-01-28"); got != "vendor_declined" {
		t.Fatal("Historical Yes quote overrode the whole RFP decline", got)
	}
	row.VendorRequestState = ""
	if got := DiscoveryStatus(row, "2027-01-01", "2027-01-28"); got != "available" {
		t.Fatal("Original board response was lost", got)
	}
}
func TestPlannerRejectsHiddenDraftAndReferenceCandidates(t *testing.T) {
	for _, mode := range []string{"hidden", "generated", "reference", "vendor_declined"} {
		s := calculationFixture()
		for i := range s.Candidates {
			switch mode {
			case "vendor_declined":
				s.Candidates[i].VendorRequestState = "declined"
			case "hidden":
				s.Candidates[i].QuoteHidden = true
			case "generated":
				s.Candidates[i].Quote.Origin = "source"
				s.Candidates[i].Quote.Notes = "ai_generated"
			case "reference":
				s.Candidates[i].Board.Vendor = "Lamar / Reading"
			}
		}
		if e := BuildFeatures(&s); e != nil {
			t.Fatal(e)
		}
		for _, b := range s.Candidates {
			if b.Eligible || b.Reason == "" {
				t.Fatal(mode, b)
			}
		}
		if got := Select(&s); len(got.Recommended) != 0 {
			t.Fatal("Diagnostic entered plan", mode, got)
		}
	}
	quote := models.MediaQuote{Rate: "100", Notes: "private vendor notes"}
	other := quote
	other.Notes = "different notes"
	if !DiscoveryQuoteEqual(quote, other) {
		t.Fatal("Display-only notes changed material quote")
	}
	other.Rate = "101"
	if DiscoveryQuoteEqual(quote, other) {
		t.Fatal("Changed price ignored")
	}
	if strings.Contains(ReferenceBrand(1, "Other vendor"), "reference") {
		t.Fatal("Unknown vendor invented brand")
	}
}
