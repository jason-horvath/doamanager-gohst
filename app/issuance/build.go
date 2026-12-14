package issuance

import (
	"encoding/json"
	"fmt"
	"gohst/app/billing"
	"gohst/app/billingprep"
	"gohst/app/finance"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var NumberID = regexp.MustCompile(`^[1-9][0-9]{0,24}$`)
var Prefix = regexp.MustCompile(`^[A-Za-z0-9_-]{0,10}$`)

func Key(kind string, id int64, ordinal int, component string) string {
	return finance.Hash([]any{kind, id, ordinal, component})
}
func Claim(side, key string) string { return side + ":" + key }
func Money(v string) (*big.Rat, error) {
	n, ok := finance.Number(v)
	if !ok {
		return nil, fmt.Errorf("Unknown amount")
	}
	return n, nil
}
func sum(lines []Line) string {
	v := new(big.Rat)
	for _, l := range lines {
		if n, e := Money(l.Amount); e == nil {
			v.Add(v, n)
		}
	}
	return finance.Exact(v)
}
func ValidateQuery(q Query) (Query, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Kind == "" {
		q.Kind = "all"
	}
	if q.Page < 1 || q.Page > 100000 || len(q.Search) > 180 || (q.Kind != "all" && q.Kind != "invoice" && q.Kind != "bill") {
		return q, fmt.Errorf("Invalid issuance filters")
	}
	for _, d := range []string{q.From, q.Until} {
		if d != "" && finance.Day(d) != d {
			return q, fmt.Errorf("Invalid billing date")
		}
	}
	if q.From != "" && q.Until != "" && q.From > q.Until {
		return q, fmt.Errorf("Invalid date window")
	}
	return q, nil
}
func Build(in Input, q Query) (Preview, error) {
	q, e := ValidateQuery(q)
	if e != nil {
		return Preview{}, e
	}
	prep, e := billingprep.Build(in.Preparation, billingprep.Query{})
	if e != nil {
		return Preview{}, e
	}
	out := Preview{CampaignID: prep.Campaign.ID, Campaign: prep.Campaign.DisplayName(), Connection: in.Connection, Mapping: in.Mapping, Parties: in.Parties, Query: q, Groups: []Group{}, All: []Group{}, Issues: []string{}, Batches: []Batch{}}
	out.InputHash = finance.Hash([]any{Version, in.Preparation, in.Mapping, in.Connection.Namespace(), in.Connection.Signature})
	out.Fingerprint = finance.Hash([]any{out.InputHash, in.Claims, in.LegacyBlocked, in.PriorInvoices})
	if !in.Connection.Ready {
		out.Issues = append(out.Issues, "Connect the intended QuickBooks company and current app configuration before preparing issuance.")
	}
	if in.Mapping.Namespace != in.Connection.Namespace() {
		out.Issues = append(out.Issues, "Save mappings explicitly for this QuickBooks company/environment.")
	}
	if in.Mapping.CustomerCompanyID != prep.Campaign.AgencyID {
		out.Issues = append(out.Issues, "Reconfirm the customer mapping for the proposal's current agency/buyer.")
	}
	if in.LegacyBlocked {
		out.Issues = append(out.Issues, "This proposal has archived QuickBooks export attempts. Reconcile their historical lineage before native reissuance; absence of a native claim is not proof that a legacy charge was never issued.")
	}
	groups := map[string]*Group{}
	lineByID := map[string]billing.Line{}
	periodsByEvent := map[string]string{}
	clientCharges, e := billing.Calculate(in.Preparation.Billing.Source)
	if e != nil {
		return out, e
	}
	vendorInput := in.Preparation.Billing.Source
	vendorInput.Lines = append([]billing.Line{}, vendorInput.Lines...)
	for i := range vendorInput.Lines {
		l := &vendorInput.Lines[i]
		l.Rate = l.VendorRate
		l.Spots = l.VendorSpots
		l.Install = l.VendorInstall
		l.Production = l.VendorProduction
	}
	vendor, e := billing.Calculate(vendorInput)
	if e != nil {
		return out, e
	}
	ordinals := map[string]int{}
	eventOrdinal := map[string]int{}
	eventsByCharge := map[string]string{}
	counts := map[string]int{}
	allCharges := append(append([]billing.Charge{}, clientCharges.Charges...), vendor.Charges...)
	sort.SliceStable(allCharges, func(i, j int) bool {
		a, b := allCharges[i], allCharges[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Date < b.Date
	})
	seenDates := map[string]bool{}
	for _, c := range allCharges {
		owner := c.Kind + ":" + strconv.FormatInt(c.ID, 10)
		raw := owner + ":" + c.Date
		if seenDates[raw] {
			continue
		}
		seenDates[raw] = true
		ordinal := counts[owner]
		counts[owner]++
		eventOrdinal[raw] = ordinal
		eventsByCharge[raw] = Key(c.Kind, c.ID, ordinal, "")
		ordinals[raw] = ordinal
	}
	for _, charge := range clientCharges.Charges {
		periodsByEvent[charge.Kind+":"+strconv.FormatInt(charge.ID, 10)+":"+charge.Date] = charge.Periods
	}
	for _, l := range in.Preparation.Billing.Source.Lines {
		lineByID[l.Kind+":"+strconv.FormatInt(l.ID, 10)] = l
	}
	lineErrorMessages := map[string]bool{}
	for _, issue := range clientCharges.Issues {
		if issue.Error {
			lineErrorMessages[issue.Message] = true
		}
	}
	configIssues := []string{}
	for _, issue := range prep.Issues {
		if !lineErrorMessages[issue] {
			configIssues = append(configIssues, issue)
		}
	}
	for _, row := range prep.All {
		owner := row.RecordKind + ":" + strconv.FormatInt(row.AssignmentID, 10)
		l := lineByID[owner]
		raw := owner + ":" + row.Date
		ordinal := ordinals[raw]
		event := eventsByCharge[raw]
		key := Key(row.RecordKind, row.AssignmentID, ordinal, row.Kind)
		if in.Claims[Claim("invoice", key)] > 0 {
			out.AlreadyClaimed++
			continue
		}
		amount := ""
		if row.Amount != nil {
			amount = *row.Amount
		}
		if amount == "0.00" {
			out.ZeroLines++
			continue
		}
		ref := in.Mapping.GenericItem
		switch row.Kind {
		case "INSTALL_COST":
			ref = in.Mapping.InstallItem
		case "PRODUCTION_COST":
			ref = in.Mapping.ProductionItem
		default:
			if l.Digital == "1" || l.Digital == "true" {
				ref = in.Mapping.DigitalItem
			} else if l.Digital == "0" || l.Digital == "false" {
				ref = in.Mapping.StaticItem
			}
		}
		codes := []any{}
		for _, c := range row.Cells {
			codes = append(codes, []any{c.Type, c.Value})
		}
		groupKey := finance.Hash([]any{"invoice", prep.Campaign.AgencyID, row.Date, codes, row.Memo})
		if prep.BillingPreference == "ONE_INVOICE_PER_UNIT" {
			groupKey = finance.Hash([]any{groupKey, key})
		}
		g := groups[groupKey]
		if g == nil {
			g = &Group{Key: groupKey, Kind: "invoice", Date: row.Date, Party: in.Mapping.Customer, PartyName: prep.Campaign.AgencyName, Memo: row.Memo, Lines: []Line{}, Claims: []string{}, Events: []string{}, Issues: []string{}, InvoiceNumbers: []string{}}
			groups[groupKey] = g
			g.Issues = append(g.Issues, configIssues...)
		}
		description := fmt.Sprintf("%s | Advertiser: %s | Unit %s | Market: %s | %s through %s | %s", out.Campaign, prep.Campaign.ClientName, row.Identifier, row.Market, row.Date, row.End, row.Kind)
		g.Lines = append(g.Lines, Line{PriceInputs: l, Periods: periodsByEvent[raw], Key: key, Event: event, RecordKind: row.RecordKind, RecordID: row.AssignmentID, Ordinal: ordinal, Date: row.Date, End: row.End, ChargeType: row.Kind, Unit: row.Identifier, BoardID: row.BoardID, VendorID: l.VendorID, Vendor: l.Vendor, Description: description, Amount: amount, Reference: ref, Memo: row.Memo, Codes: row.Cells})
		g.Claims = append(g.Claims, Claim("invoice", key))
		g.Events = appendUnique(g.Events, event)
		g.Issues = append(g.Issues, row.Issues...)
		if row.Missing > 0 {
			g.Issues = append(g.Issues, "Required billing codes are missing or conflicting.")
		}
		if !NumberID.MatchString(ref) {
			g.Issues = append(g.Issues, "Map the product/service item for every invoice line.")
		}
		if n, e := Money(amount); e != nil || n.Sign() < 0 {
			g.Issues = append(g.Issues, "Unknown or negative charge requires a reviewed credit/correction workflow.")
		}
	}
	vendorIssues := []string{}
	vendorLineIssues := map[string][]string{}
	for _, issue := range vendor.Issues {
		if issue.Error {
			key := issue.Kind + ":" + strconv.FormatInt(issue.ID, 10)
			vendorLineIssues[key] = append(vendorLineIssues[key], issue.Message)
		}
	}
	if vendor.Unallocated != "0.00" {
		vendorIssues = append(vendorIssues, "Unallocated vendor extras require review.")
	}
	for _, c := range vendor.Charges {
		owner := c.Kind + ":" + strconv.FormatInt(c.ID, 10)
		raw := owner + ":" + c.Date
		ordinal, exists := eventOrdinal[raw]
		if !exists {
			vendorIssues = append(vendorIssues, "Client/vendor installment identities differ; review their dates.")
			continue
		}
		event := Key(c.Kind, c.ID, ordinal, "")
		if in.Claims[Claim("bill", event)] > 0 {
			out.AlreadyClaimed++
			continue
		}
		if c.Known && c.Amount == "0.00" {
			out.ZeroLines++
			continue
		}
		groupKey := finance.Hash([]any{"bill", c.VendorID, c.Date})
		g := groups[groupKey]
		if g == nil {
			g = &Group{Key: groupKey, Kind: "bill", Date: c.Date, Party: in.Mapping.Vendors[c.VendorID], PartyName: c.Vendor, Lines: []Line{}, Claims: []string{}, Events: []string{}, Issues: append([]string{}, vendorIssues...), InvoiceNumbers: []string{}}
			groups[groupKey] = g
		}
		g.Issues = append(g.Issues, vendorLineIssues[owner]...)
		combined := finance.Add("0.00", &c.Installation)
		combined = finance.Add(combined, &c.Production)
		media := c.Media
		if c.Known {
			media = *finance.Difference(&c.Amount, &combined)
		}
		for _, part := range []struct{ typ, value, ref string }{{"MEDIA_COST", media, in.Mapping.MediaAccount}, {"PRODUCTION_INSTALL", combined, in.Mapping.ProductionAccount}} {
			if part.value == "0.00" {
				continue
			}
			amount := part.value
			if !c.Known {
				amount = ""
			}
			g.Lines = append(g.Lines, Line{PriceInputs: lineByID[owner], Periods: c.Periods, Key: Key(c.Kind, c.ID, ordinal, part.typ), Event: event, RecordKind: c.Kind, RecordID: c.ID, Ordinal: ordinal, Date: c.Date, End: c.End, ChargeType: part.typ, Unit: c.Unit, BoardID: c.BoardID, VendorID: c.VendorID, Vendor: c.Vendor, Description: fmt.Sprintf("%s | Advertiser: %s | Vendor unit %s | %s through %s | %s", out.Campaign, prep.Campaign.ClientName, c.Unit, c.Date, c.End, part.typ), Amount: amount, Reference: part.ref})
			if !NumberID.MatchString(part.ref) {
				g.Issues = append(g.Issues, "Map the expense account for each vendor cost component.")
			}
			if n, e := Money(amount); e != nil || n.Sign() < 0 {
				g.Issues = append(g.Issues, "Unknown or negative vendor charge requires review.")
			}
		}
		g.Claims = appendUnique(g.Claims, Claim("bill", event))
		g.Events = appendUnique(g.Events, event)
		for _, number := range in.PriorInvoices[event] {
			g.InvoiceNumbers = appendUnique(g.InvoiceNumbers, number)
		}
	}
	for _, g := range groups {
		g.Advertiser = prep.Campaign.ClientName
		g.FlightRange = prep.DateRange
		g.LineCount = len(g.Lines)
		g.Total = sum(g.Lines)
		g.Issues = append(g.Issues, out.Issues...)
		if !NumberID.MatchString(in.Mapping.Customer) || !NumberID.MatchString(g.Party) {
			g.Issues = append(g.Issues, "An explicit customer/vendor mapping is required.")
		}
		if len(g.Lines) > MaxLines {
			g.Issues = append(g.Issues, "This group exceeds 500 lines; split its grouping before issuance.")
		}
		g.Issues = unique(g.Issues)
		out.All = append(out.All, *g)
	}
	if len(out.All) > 5000 {
		return out, fmt.Errorf("More than 5,000 issuance groups; narrow the proposal before issuing")
	}
	sort.Slice(out.All, func(i, j int) bool {
		a, b := out.All[i], out.All[j]
		if a.Kind != b.Kind {
			return a.Kind > b.Kind
		}
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if a.Party != b.Party {
			return a.Party < b.Party
		}
		return a.Key < b.Key
	})
	matching := Matching(out.All, q)
	out.Total = len(matching)
	out.GroupCount = len(out.All)
	start := (q.Page - 1) * 25
	if start < len(matching) {
		for _, g := range matching[start:min(start+25, len(matching))] {
			summary := g
			summary.Lines = append([]Line{}, g.Lines[:min(3, len(g.Lines))]...)
			summary.Claims = nil
			summary.Events = nil
			out.Groups = append(out.Groups, summary)
		}
	}
	return out, nil
}
func appendUnique(v []string, s string) []string {
	for _, x := range v {
		if x == s {
			return v
		}
	}
	return append(v, s)
}
func unique(v []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range v {
		if !seen[s] {
			out = append(out, s)
			seen[s] = true
		}
	}
	return out
}
func Matching(v []Group, q Query) []Group {
	out := []Group{}
	for _, g := range v {
		if q.Kind != "" && q.Kind != "all" && g.Kind != q.Kind || q.From != "" && g.Date < q.From || q.Until != "" && g.Date > q.Until {
			continue
		}
		if q.Search != "" && !strings.Contains(strings.ToLower(g.PartyName+" "+g.Memo+" "+g.Kind), strings.ToLower(q.Search)) {
			found := false
			for _, l := range g.Lines {
				if strings.Contains(strings.ToLower(l.Description), strings.ToLower(q.Search)) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		out = append(out, g)
	}
	return out
}
func Payload(g Group, number, marker string, m Mapping) json.RawMessage {
	lines := []any{}
	for _, l := range g.Lines {
		v := map[string]any{"Amount": json.Number(l.Amount), "Description": l.Description}
		if g.Kind == "invoice" {
			v["DetailType"] = "SalesItemLineDetail"
			v["SalesItemLineDetail"] = map[string]any{"ItemRef": map[string]string{"value": l.Reference}, "Qty": 1, "UnitPrice": json.Number(l.Amount), "TaxCodeRef": map[string]string{"value": "NON"}}
		} else {
			v["DetailType"] = "AccountBasedExpenseLineDetail"
			v["AccountBasedExpenseLineDetail"] = map[string]any{"AccountRef": map[string]string{"value": l.Reference}, "CustomerRef": map[string]string{"value": m.Customer}, "BillableStatus": "NotBillable"}
		}
		lines = append(lines, v)
	}
	ref := "CustomerRef"
	if g.Kind == "bill" {
		ref = "VendorRef"
	}
	note := marker
	if g.Kind == "bill" {
		note += "\nInvoice number(s): " + strings.Join(g.InvoiceNumbers, ", ")
	}
	v := map[string]any{ref: map[string]string{"value": g.Party}, "DocNumber": number, "TxnDate": g.Date, "DueDate": g.Date, "CurrencyRef": map[string]string{"value": "USD"}, "Line": lines, "PrivateNote": note}
	if g.Kind == "invoice" {
		v["CustomerMemo"] = map[string]string{"value": g.Memo}
		v["AllowOnlineACHPayment"] = m.ACH
		if m.Term != "" {
			v["SalesTermRef"] = map[string]string{"value": m.Term}
		}
		if m.Email != "" {
			v["BillEmail"] = map[string]string{"Address": m.Email}
		}
	}
	fields := []any{}
	if g.Kind == "invoice" {
		if m.AdvertiserField != "" {
			name := g.Advertiser
			if m.AdvertiserValue != "" {
				name = m.AdvertiserValue
			}
			fields = append(fields, map[string]string{"DefinitionId": m.AdvertiserField, "Name": "ADVERTISER", "Type": "StringType", "StringValue": name})
		}
		if m.FlightField != "" {
			fields = append(fields, map[string]string{"DefinitionId": m.FlightField, "Name": "FLIGHT DATE", "Type": "StringType", "StringValue": g.FlightRange})
		}
	} else if m.BillInvoicesField != "" {
		fields = append(fields, map[string]string{"DefinitionId": m.BillInvoicesField, "Name": "Invoice Number", "Type": "StringType", "StringValue": strings.Join(g.InvoiceNumbers, ", ")})
	}
	if len(fields) > 0 {
		v["CustomField"] = fields
	}
	raw, _ := json.Marshal(v)
	return raw
}
func Digest(documents []Document) string {
	v := []any{}
	for _, d := range documents {
		if d.State != "cancelled" {
			v = append(v, []any{d.ID, d.Digest, d.Number})
		}
	}
	return finance.Hash(v)
}
