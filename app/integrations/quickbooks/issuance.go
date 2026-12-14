package quickbooks

import (
	"context"
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"gohst/app/issuance"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

func (c *Client) issuanceLocale(ctx context.Context, co Connection, token string) ([]json.RawMessage, error) {
	paths := []string{"/companyinfo/" + co.Realm, "/preferences"}
	raws := []json.RawMessage{}
	bodies := []map[string]any{}
	for _, p := range paths {
		raw, e := c.get(ctx, co, token, p)
		if e != nil {
			return raws, e
		}
		m, e := issuance.Decode(raw)
		if e != nil || m["Fault"] != nil {
			return raws, fmt.Errorf("QuickBooks company/currency could not be verified")
		}
		raws = append(raws, raw)
		bodies = append(bodies, m)
	}
	country := strings.ToUpper(finance.Text(issuance.Object(bodies[0]["CompanyInfo"])["Country"]))
	home := issuance.Ref(issuance.Object(issuance.Object(bodies[1]["Preferences"])["CurrencyPrefs"])["HomeCurrency"])
	if (country != "US" && country != "USA") || home != "USD" {
		return raws, fmt.Errorf("Native issuance currently requires a verified US company with USD home currency; no currency/tax basis is inferred")
	}
	return raws, nil
}
func (c *Client) issuanceQuery(ctx context.Context, co Connection, token, kind, where string) ([]map[string]any, json.RawMessage, error) {
	allowed := map[string]bool{"Invoice": true, "Bill": true, "Customer": true, "Vendor": true, "Item": true, "Account": true, "Term": true}
	if !allowed[kind] {
		return nil, nil, fmt.Errorf("Unsupported provider reference")
	}
	raw, e := c.get(ctx, co, token, "/query?query="+url.QueryEscape("select * from "+kind+" where "+where+" maxresults 1000"))
	if e != nil {
		return nil, nil, e
	}
	m, e := issuance.Decode(raw)
	if e != nil || m["Fault"] != nil || m["QueryResponse"] == nil {
		return nil, raw, fmt.Errorf("Provider reference lookup was incomplete or faulted")
	}
	out := []map[string]any{}
	for _, v := range issuance.Array(issuance.Object(m["QueryResponse"])[kind]) {
		out = append(out, issuance.Object(v))
	}
	return out, raw, nil
}
func (c *Client) VerifyIssuance(ctx context.Context, co Connection, token string, docs []issuance.Document) (issuance.Check, error) {
	out := issuance.Check{Passed: true, Issues: []string{}}
	evidence := []json.RawMessage{}
	locale, e := c.issuanceLocale(ctx, co, token)
	evidence = append(evidence, locale...)
	if e != nil {
		return out, e
	}
	preferences, _ := issuance.Decode(locale[1])
	for _, d := range docs {
		if d.Kind == "invoice" && d.State != "accepted" && d.State != "cancelled" {
			enabled, ok := issuance.Object(issuance.Object(preferences["Preferences"])["SalesFormsPrefs"])["CustomTxnNumbers"].(bool)
			if !ok || !enabled {
				out.Issues = append(out.Issues, "Enable custom transaction numbers in QuickBooks before approving reserved invoice numbers.")
			}
			break
		}
	}
	named := map[string]any{}
	var collect func(any)
	collect = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if name, ok := x["Name"].(string); ok {
				if b, yes := x["BooleanValue"].(bool); yes {
					named[name] = b
				}
				if str, yes := x["StringValue"].(string); yes {
					named[name] = str
				}
			}
			for _, child := range x {
				collect(child)
			}
		case []any:
			for _, child := range x {
				collect(child)
			}
		}
	}
	collect(preferences)
	needed := map[string]map[string]bool{}
	numbers := map[string][]string{}
	add := func(kind, id string) {
		if needed[kind] == nil {
			needed[kind] = map[string]bool{}
		}
		needed[kind][id] = true
	}
	for _, d := range docs {
		if d.State == "accepted" || d.State == "cancelled" {
			continue
		}
		p, e := issuance.Decode(d.Payload)
		if e != nil {
			return out, e
		}
		for _, field := range issuance.Array(p["CustomField"]) {
			f := issuance.Object(field)
			id := finance.Text(f["DefinitionId"])
			enabledName := "SalesFormsPrefs.UseSalesCustom" + id
			labelName := "SalesFormsPrefs.SalesCustomName" + id
			if d.Kind == "bill" {
				enabledName = "PurchasePrefs.UsePurchaseCustom" + id
				labelName = "PurchasePrefs.PurchaseCustomName" + id
			}
			enabled, ok := named[enabledName].(bool)
			label, _ := named[labelName].(string)
			if !ok || !enabled || strings.TrimSpace(label) == "" {
				out.Issues = append(out.Issues, d.Number+": custom field #"+id+" is not enabled in the connected company's legacy preferences.")
			}
		}
		party := "Customer"
		if d.Kind == "bill" {
			party = "Vendor"
		}
		add(party, issuance.Ref(p[party+"Ref"]))
		if d.Kind == "invoice" && p["SalesTermRef"] != nil {
			add("Term", issuance.Ref(p["SalesTermRef"]))
		}
		for _, line := range issuance.Array(p["Line"]) {
			l := issuance.Object(line)
			if d.Kind == "invoice" {
				add("Item", issuance.Ref(issuance.Object(l["SalesItemLineDetail"])["ItemRef"]))
			} else {
				detail := issuance.Object(l["AccountBasedExpenseLineDetail"])
				add("Account", issuance.Ref(detail["AccountRef"]))
				add("Customer", issuance.Ref(detail["CustomerRef"]))
			}
		}
		kind := "Invoice"
		if d.Kind == "bill" {
			kind = "Bill"
		}
		// Number syntax is locally generated; validate before constructing any query.
		if len(d.Number) == 0 || len(d.Number) > 21 || strings.IndexFunc(d.Number, func(r rune) bool {
			return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == '-')
		}) >= 0 {
			return out, fmt.Errorf("Invalid frozen document number")
		}
		numbers[kind] = append(numbers[kind], d.Number)
	}
	for _, kind := range []string{"Invoice", "Bill"} {
		ids := numbers[kind]
		sort.Strings(ids)
		for start := 0; start < len(ids); start += 50 {
			quoted := []string{}
			for _, id := range ids[start:min(start+50, len(ids))] {
				quoted = append(quoted, "'"+id+"'")
			}
			records, raw, e := c.issuanceQuery(ctx, co, token, kind, "DocNumber IN ("+strings.Join(quoted, ",")+")")
			if e != nil {
				return out, e
			}
			evidence = append(evidence, raw)
			for _, r := range records {
				out.Issues = append(out.Issues, finance.Text(r["DocNumber"])+": document number already exists; inspect/recover rather than overwrite.")
			}
		}
	}
	kinds := []string{}
	for kind := range needed {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		ids := []string{}
		for id := range needed[kind] {
			if !IDPattern.MatchString(id) {
				return out, fmt.Errorf("Invalid frozen provider reference")
			}
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for start := 0; start < len(ids); start += 100 {
			page := ids[start:min(start+100, len(ids))]
			quoted := []string{}
			for _, id := range page {
				quoted = append(quoted, "'"+id+"'")
			}
			records, raw, e := c.issuanceQuery(ctx, co, token, kind, "Id in ("+strings.Join(quoted, ",")+")")
			if e != nil {
				return out, e
			}
			evidence = append(evidence, raw)
			found := map[string]bool{}
			for _, r := range records {
				id := finance.Text(r["Id"])
				if found[id] {
					out.Issues = append(out.Issues, kind+" #"+id+": duplicate reference response.")
				}
				found[id] = true
				active, ok := r["Active"].(bool)
				if !ok || !active {
					out.Issues = append(out.Issues, kind+" #"+id+": reference is inactive or its status is unknown.")
				}
				cur := issuance.Ref(r["CurrencyRef"])
				if cur != "" && cur != "USD" {
					out.Issues = append(out.Issues, kind+" #"+id+": currency is not USD.")
				}
				if kind == "Item" {
					typ := finance.Text(r["Type"])
					if typ != "Service" && typ != "NonInventory" && typ != "Inventory" {
						out.Issues = append(out.Issues, "Item #"+id+": unsupported product/service type.")
					}
				}
				if kind == "Account" {
					typ := finance.Text(r["AccountType"])
					if typ != "Expense" && typ != "Cost of Goods Sold" && typ != "CostOfGoodsSold" && typ != "Other Expense" && typ != "OtherExpense" {
						out.Issues = append(out.Issues, "Account #"+id+": an expense/COGS account is required.")
					}
				}
			}
			for _, id := range page {
				if !found[id] {
					out.Issues = append(out.Issues, kind+" #"+id+": not returned by the connected company.")
				}
			}
		}
	}
	out.Passed = len(out.Issues) == 0
	out.Digest = issuance.Digest(docs)
	out.Evidence, _ = json.Marshal(evidence)
	if len(out.Evidence) > 16<<20 {
		return out, fmt.Errorf("Provider verification evidence exceeds 16 MB")
	}
	return out, nil
}
func (c *Client) FindIssuance(ctx context.Context, co Connection, token string, d issuance.Document, providerID string) (issuance.Result, error) {
	out := issuance.Result{State: "uncertain"}
	if _, e := c.issuanceLocale(ctx, co, token); e != nil {
		return out, e
	}
	kind := "Invoice"
	if d.Kind == "bill" {
		kind = "Bill"
	}
	var records []map[string]any
	var raw []byte
	var e error
	if providerID != "" {
		if !IDPattern.MatchString(providerID) {
			return out, fmt.Errorf("Invalid provider ID")
		}
		raw, e = c.get(ctx, co, token, "/"+d.Kind+"/"+providerID)
		if e == nil {
			var m map[string]any
			m, e = issuance.Decode(raw)
			if e == nil && m[kind] != nil {
				records = []map[string]any{issuance.Object(m[kind])}
			} else if e == nil {
				e = fmt.Errorf("Provider document was not returned")
			}
		}
	} else {
		records, raw, e = c.issuanceQuery(ctx, co, token, kind, "DocNumber = '"+d.Number+"'")
	}
	out.Body = raw
	if e != nil {
		return out, e
	}
	out.HTTPStatus = 200
	if len(records) == 0 {
		out.LookupEmpty = true
		out.Message = "No document was returned. This is not proof that a prior write was never applied."
		return out, nil
	}
	if len(records) != 1 {
		out.Message = "Multiple provider documents share this number; no record was adopted."
		return out, nil
	}
	if e = issuance.Match(d, records[0]); e != nil {
		out.Message = e.Error()
		return out, nil
	}
	out.State = "accepted"
	out.ProviderID = finance.Text(records[0]["Id"])
	out.Entity, _ = json.Marshal(records[0])
	out.Balance = finance.Amount(records[0]["Balance"])
	out.Message = "Exact frozen document recovered by a read-only lookup."
	return out, nil
}
func (c *Client) CreateIssuance(ctx context.Context, co Connection, token string, d issuance.Document) issuance.Result {
	out := issuance.Result{State: "uncertain", Message: "The provider outcome is uncertain. Inspect/recover this exact request before any replay."}
	locale, guardErr := c.issuanceLocale(ctx, co, token)
	if guardErr != nil {
		out.State = "blocked"
		out.Message = "Company/currency could not be verified immediately before posting; no create POST was made."
		return out
	}
	if d.Kind == "invoice" {
		prefs, _ := issuance.Decode(locale[1])
		enabled, ok := issuance.Object(issuance.Object(prefs["Preferences"])["SalesFormsPrefs"])["CustomTxnNumbers"].(bool)
		if !ok || !enabled {
			out.State = "blocked"
			out.Message = "Custom invoice numbering changed before posting; no create POST was made."
			return out
		}
	}
	request, e := http.NewRequestWithContext(ctx, http.MethodPost, c.apiBase(co.Environment)+"/v3/company/"+co.Realm+"/"+d.Kind+"?requestid="+url.QueryEscape(d.RequestID), strings.NewReader(string(d.Payload)))
	if e != nil {
		out.State = "blocked"
		out.Message = "Provider request could not be prepared; no POST was made."
		return out
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, e := c.HTTP.Do(request)
	if e != nil {
		return out
	}
	defer response.Body.Close()
	out.HTTPStatus = response.StatusCode
	raw, e := io.ReadAll(io.LimitReader(response.Body, (16<<20)+1))
	if e != nil || len(raw) > 16<<20 {
		return out
	}
	if json.Valid(raw) {
		out.Body = raw
	} else {
		out.Body, _ = json.Marshal(map[string]any{"non_json_response": true, "http_status": response.StatusCode})
		return out
	}
	m, e := issuance.Decode(raw)
	if e != nil || m == nil {
		out.Body, _ = json.Marshal(map[string]any{"non_object_json_response": true, "http_status": response.StatusCode})
		return out
	}
	kind := "Invoice"
	if d.Kind == "bill" {
		kind = "Bill"
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 && m[kind] != nil {
		entity := issuance.Object(m[kind])
		if e = issuance.Match(d, entity); e != nil {
			out.Message = e.Error()
			return out
		}
		out.State = "accepted"
		out.ProviderID = finance.Text(entity["Id"])
		out.Entity, _ = json.Marshal(entity)
		out.Balance = finance.Amount(entity["Balance"])
		out.Message = "Provider document accepted and matched to its frozen financial identity."
		return out
	}
	fault := issuance.Object(m["Fault"])
	if (response.StatusCode == 400 || response.StatusCode == 200) && finance.Text(fault["type"]) == "ValidationFault" {
		safe := true
		codes := []string{}
		for _, item := range issuance.Array(fault["Error"]) {
			code := finance.Text(issuance.Object(item)["code"])
			codes = append(codes, code)
			if code == "600" || code == "6140" || code == "" {
				safe = false
			}
		}
		if safe && len(codes) > 0 {
			out.State = "rejected"
			out.Message = "Provider validation rejected the document (codes " + strings.Join(codes, ",") + "). Retained payload/result require review before replacement."
		}
	}
	return out
}
