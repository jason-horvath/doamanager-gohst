package commercial

// Source keys are a compatibility adapter. The service exposes only this catalog.
var Fields = []Field{
	{Key: "campaignName", Label: "Campaign name", Kind: "text", Group: "Identity", Max: 250},
	{Key: "title", Label: "Internal title", Kind: "text", Group: "Identity", Max: 250},
	{Key: "agencyId", Label: "Agency", Kind: "reference", Lookup: "agency", Group: "Identity"},
	{Key: "clientId", Label: "Advertiser / client", Kind: "reference", Lookup: "client", Group: "Identity"},
	{Key: "productId", Label: "Product", Kind: "reference", Lookup: "product", Group: "Identity"},
	{Key: "contactId", Label: "Media buyer", Kind: "reference", Lookup: "buyer", Group: "Identity"},
	{Key: "userId", Label: "Sales lead", Kind: "reference", Lookup: "person", Group: "Assignments"},
	{Key: "csrId", Label: "CSR", Kind: "reference", Lookup: "person", Group: "Assignments"},
	{Key: "teamId", Label: "Team", Kind: "reference", Lookup: "team", Group: "Assignments"},
	{Key: "plantId", Label: "Business unit / plant", Kind: "reference", Lookup: "plant", Group: "Assignments"},
	{Key: "oohBudget", Label: "OOH budget", Kind: "money", Group: "Commercial", Help: "Planning budget; issued invoice and bill totals stay independent."},
	{Key: "cancellationId", Label: "Cancellation clause", Kind: "reference", Lookup: "cancellation", Group: "Commercial"},
	{Key: "billingTypeId", Label: "Billing type", Kind: "reference", Lookup: "billing_type", Group: "Commercial"},
	{Key: "billingTime", Label: "Billing timing", Kind: "reference", Lookup: "billing_time", Group: "Commercial"},
	{Key: "crPercent", Label: "Client rate-card percentage", Kind: "percent", Group: "Commercial", Help: "Default for future pricing calculations; existing agreed line prices are preserved."},
	{Key: "photoFee", Label: "Photo fee", Kind: "money", Group: "Commercial"},
	{Key: "strength", Label: "Proposal strength", Kind: "select", Lookup: "strength", Group: "Commercial"},
	{Key: "agencyApproval", Label: "Agency approval", Kind: "bool", Group: "Commercial"},
	{Key: "hideFromVendors", Label: "Hide from vendors", Kind: "bool", Group: "Commercial", Help: "Immediately restricts vendor access to current proposal tools."},
	{Key: "specsRequested", Label: "Specifications requested", Kind: "bool", Group: "Commercial"},
	{Key: "popsRequested", Label: "POPs requested", Kind: "bool", Group: "Commercial"},
	{Key: "startDate", Label: "Campaign start", Kind: "date", Group: "Dates"},
	{Key: "endDate", Label: "Campaign end", Kind: "date", Group: "Dates"},
	{Key: "dueDate", Label: "Vendor RFP deadline", Kind: "datetime", Group: "Dates", Help: "Eastern time. Canonical RFP deadlines are shared with the RFP screen."},
	{Key: "clientDueDate", Label: "Client RFP deadline", Kind: "datetime", Group: "Dates", Help: "Eastern time; must be on or after the vendor deadline."},
	{Key: "dateSubmitted", Label: "Proposal submitted", Kind: "date", Group: "Dates"},
	{Key: "holdUntilDate", Label: "Hold until", Kind: "date", Group: "Dates"},
	{Key: "hardTakeDownDate", Label: "Hard takedown", Kind: "date", Group: "Dates"},
	{Key: "coverageTypeId", Label: "Coverage type", Kind: "reference", Lookup: "coverage", Group: "Targeting"},
	{Key: "locationRadius1", Label: "Target radius (miles)", Kind: "distance", Group: "Targeting"},
	{Key: "locationRadius2", Label: "Secondary radius (miles)", Kind: "distance", Group: "Targeting"},
	{Key: "locationRadius3", Label: "Third radius (miles)", Kind: "distance", Group: "Targeting"},
	{Key: "maxClientProximity", Label: "Maximum mapped client proximity (miles)", Kind: "distance", Group: "Targeting", Help: "Limits displayed target locations; source libraries remain complete."},
	{Key: "zipCodes", Label: "Target ZIP codes", Kind: "zips", Group: "Targeting", Max: 200000, Brief: true},
	{Key: "counties", Label: "Target counties", Kind: "text", Group: "Targeting", Max: 200000, Brief: true},
	{Key: "geopathRange", Label: "Audience impression range", Kind: "select", Lookup: "rating_range", Group: "Targeting"},
	{Key: "geopathRatingsBy", Label: "Audience ratings geography", Kind: "select", Lookup: "rating_by", Group: "Targeting"},
	{Key: "creativeContactName", Label: "Creative contact name", Kind: "text", Group: "Creative contact", Max: 200, Brief: true},
	{Key: "creativeContactPhone", Label: "Creative contact phone", Kind: "text", Group: "Creative contact", Max: 80, Brief: true},
	{Key: "creativeContactEmail", Label: "Creative contact email", Kind: "email", Group: "Creative contact", Max: 254, Brief: true},
	{Key: "agencyCampaignId", Label: "Agency campaign reference", Kind: "text", Group: "References / PDF", Max: 150},
	{Key: "externalId", Label: "External numeric ID", Kind: "integer", Group: "References / PDF"},
	{Key: "showKey", Label: "Show key in campaign PDFs", Kind: "bool", Group: "References / PDF"},
	{Key: "vendorOnMap", Label: "Show vendor names in PDFs", Kind: "bool", Group: "References / PDF"},
	{Key: "agencyBillboardIdDisplayFormat", Label: "Board ID format", Kind: "select", Lookup: "board_id", Group: "References / PDF"},
}
var StageFields = []Field{
	{Key: "status", Label: "Proposal stage", Kind: "select", Lookup: "stage", Group: "Stage"},
	{Key: "jobStatus", Label: "Campaign job status", Kind: "select", Lookup: "job_stage", Group: "Stage"},
	{Key: "lostReasonId", Label: "Lost reason category", Kind: "reference", Lookup: "lost_reason", Group: "Stage"},
	{Key: "lostReason", Label: "Lost reason details", Kind: "text", Group: "Stage", Max: 5000, Brief: true},
}

func Definition(key string) (Field, bool) {
	for _, f := range append(append([]Field{}, Fields...), StageFields...) {
		if f.Key == key {
			return f, true
		}
	}
	return Field{}, false
}
func Groups() []string {
	return []string{"Identity", "Assignments", "Commercial", "Dates", "Targeting", "Creative contact", "References / PDF"}
}
func ReadableKeys() []string {
	out := []string{"id", "version", "rowStatus", "dateCreated", "dateToOpen", "dateToContract", "quickbooksInvoiceNumber", "createdByApi", "quickbooksInvoiceUnitIdPreference"}
	for _, f := range append(append([]Field{}, Fields...), StageFields...) {
		out = append(out, f.Key)
	}
	return out
}
func StageOptions() []Option {
	return []Option{{ID: 1, Label: "Open", Active: true}, {ID: 2, Label: "Won", Active: true}, {ID: 3, Label: "Lost", Active: true}, {ID: 4, Label: "Cancelled", Active: true}, {ID: 5, Label: "Hold", Active: true}, {ID: 6, Label: "Working", Active: true}, {ID: 7, Label: "Marketing", Active: true}}
}
