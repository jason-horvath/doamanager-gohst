package commercial

import "slices"

func DuplicateDefaults(before map[string]string) map[string]string {
	v := map[string]string{}
	for k, x := range before {
		v[k] = x
	}
	name := []rune(v["campaignName"])
	if len(name) > 240 {
		name = name[:240]
	}
	v["campaignName"] = string(name) + " (copy)"
	for _, k := range []string{"startDate", "endDate", "dueDate", "clientDueDate", "dateSubmitted", "holdUntilDate", "hardTakeDownDate", "dateToOpen", "dateToContract", "agencyCampaignId", "quickbooksInvoiceNumber", "title", "lostReason"} {
		v[k] = ""
	}
	v["agencyApproval"] = "0"
	v["specsRequested"] = "0"
	v["popsRequested"] = "0"
	if ID(v["billingTypeId"]) <= 0 {
		v["billingTypeId"] = "1"
	}
	if ID(v["billingTime"]) <= 0 {
		v["billingTime"] = "1"
	}
	if !slices.Contains([]string{"10", "50", "75", "90", "100"}, v["strength"]) {
		v["strength"] = "50"
	}
	v["status"] = "1"
	v["jobStatus"] = "1"
	v["version"] = "1"
	v["externalId"] = "0"
	v["createdByApi"] = "0"
	v["lostReasonId"] = "0"
	v["rowStatus"] = "1"
	return v
}
