package finance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
)

func decode(v any) (any, error) {
	if s, ok := v.(string); ok {
		v = json.RawMessage(s)
	}
	if b, ok := v.(json.RawMessage); ok {
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		var x any
		e := d.Decode(&x)
		return x, e
	}
	return v, nil
}
func object(v any) map[string]any { x, _ := v.(map[string]any); return x }
func list(v any) []any {
	if v == nil {
		return nil
	}
	if a, ok := v.([]any); ok {
		return a
	}
	return []any{v}
}
func dateField(v any) string { return Day(Text(v)) }
func requestAmount(m map[string]any) *string {
	if v := Amount(m["TotalAmt"]); v != nil {
		return v
	}
	sum := new(big.Rat)
	known := false
	for _, l := range list(m["Line"]) {
		line := object(l)
		kind := Text(line["DetailType"])
		if kind == "SubTotalLineDetail" || kind == "DescriptionOnly" {
			continue
		}
		a := Amount(line["Amount"])
		if a == nil {
			if kind == "SalesItemLineDetail" {
				detail := object(line[kind])
				x, ok := Number(Text(detail["UnitPrice"]))
				y, yes := Number(Text(detail["Qty"]))
				if ok && yes {
					sum.Add(sum, new(big.Rat).Mul(x, y))
					known = true
					continue
				}
			}
			return nil
		}
		n, _ := Number(*a)
		if kind == "DiscountLineDetail" && n.Sign() > 0 {
			n.Neg(n)
		}
		sum.Add(sum, n)
		known = true
	}
	if !known {
		return nil
	}
	s := Exact(sum)
	return &s
}
func safeLines(m map[string]any) json.RawMessage {
	rows := []map[string]any{}
	all := list(m["Line"])
	for i, v := range all {
		if i >= 500 {
			break
		}
		line := object(v)
		rows = append(rows, map[string]any{"id": Safe(Text(line["Id"]), 100), "description": Safe(Text(line["Description"]), 1000), "amount": Amount(line["Amount"]), "type": Safe(Text(line["DetailType"]), 60)})
	}
	out, _ := json.Marshal(map[string]any{"lines": rows, "total_lines": len(all)})
	return out
}

// Parse only explicit request/response evidence; never infer payments from balances.
func LegacyExport(data json.RawMessage, id int64, fallback string) []Observation {
	raw, e := decode(data)
	if e != nil {
		return []Observation{{ItemKey: "invalid", Status: "invalid_payload", Problem: "The original export could not be decoded.", Kind: "invoice", Namespace: "legacy-quickbooks", Observed: fallback, Details: json.RawMessage(`{}`)}}
	}
	m := object(raw)
	campaign := int64(0)
	if n, ok := Number(Text(m["proposalId"])); ok && n.IsInt() && n.Num().IsInt64() {
		campaign = n.Num().Int64()
	}
	observed := dateField(m["updatedAt"])
	if observed == "" {
		observed = dateField(m["createdAt"])
	}
	if observed == "" {
		observed = fallback
	}
	out := []Observation{}
	for _, spec := range []struct{ kind, request, response string }{{"invoice", "invoiceRequestPayload", "invoiceResponsePayload"}, {"bill", "billRequestPayload", "billResponsePayload"}} {
		requests, er := decode(m[spec.request])
		responses, es := decode(m[spec.response])
		if m[spec.request] == nil && m[spec.response] == nil {
			continue
		}
		if er != nil || es != nil {
			out = append(out, Observation{ItemKey: spec.kind + ":invalid", Kind: spec.kind, Status: "invalid_payload", Problem: "Malformed archived request/response; original retained.", Namespace: "legacy-quickbooks", CampaignID: campaign, SourceCampaignID: campaign, SourceID: id, Observed: observed, Details: json.RawMessage(`{}`)})
			continue
		}
		type item struct {
			key string
			bid string
			m   map[string]any
		}
		req := []item{}
		reqCounts := map[string]int{}
		res := map[string][]map[string]any{}
		order := []string{}
		for i, c := range list(requests) {
			for j, v := range list(object(c)["BatchItemRequest"]) {
				x := object(v)
				bid := Text(x["bId"])
				key := fmt.Sprintf("%d:%s", i, bid)
				if bid == "" {
					key = fmt.Sprintf("%d:missing:%d", i, j)
				}
				req = append(req, item{key, bid, x})
				reqCounts[key]++
			}
		}
		for i, c := range list(responses) {
			for j, v := range list(object(c)["BatchItemResponse"]) {
				x := object(v)
				bid := Text(x["bId"])
				key := fmt.Sprintf("%d:%s", i, bid)
				if bid == "" {
					key = fmt.Sprintf("%d:response-missing:%d", i, j)
				}
				if _, ok := res[key]; !ok {
					order = append(order, key)
				}
				res[key] = append(res[key], x)
			}
		}
		consumed := map[string]bool{}
		makeRow := func(key, bid string, request, response map[string]any, ambiguous bool) Observation {
			name := "Invoice"
			ref := "CustomerRef"
			if spec.kind == "bill" {
				name = "Bill"
				ref = "VendorRef"
			}
			r := object(response[name])
			p := object(request[name])
			v := Observation{SourceID: id, CampaignID: campaign, SourceCampaignID: campaign, Namespace: "legacy-quickbooks", Kind: spec.kind, TargetKind: spec.kind, ItemKey: spec.kind + ":" + key, BatchKey: Safe(bid, 150), Observed: observed, Status: "request_only", Number: Safe(Text(p["DocNumber"]), 100), Date: dateField(p["TxnDate"]), Due: dateField(p["DueDate"]), Requested: requestAmount(p), Details: safeLines(p)}
			if len(r) > 0 {
				v.Status = "confirmed"
				v.ExternalID = Safe(Text(r["Id"]), 150)
				v.Number = Safe(Text(r["DocNumber"]), 100)
				v.Amount = Amount(r["TotalAmt"])
				v.Balance = Amount(r["Balance"])
				v.Currency = strings.ToUpper(Safe(Text(object(r["CurrencyRef"])["value"]), 12))
				v.PartyRef = Safe(Text(object(r[ref])["value"]), 150)
				v.Date = dateField(r["TxnDate"])
				v.Due = dateField(r["DueDate"])
				if day := dateField(object(r["MetaData"])["LastUpdatedTime"]); day != "" {
					v.Observed = day
				}
				v.Details = safeLines(r)
				if v.ExternalID == "" {
					v.Status = "incomplete_response"
					v.Problem = "Provider response lacks an immutable document ID."
				}
				if len(p) == 0 {
					v.Problem = "Response retained without a matching request."
				}
			}
			if fault := object(response["Fault"]); len(fault) > 0 {
				v.Status = "provider_fault"
				codes := []string{}
				for _, f := range list(fault["Error"]) {
					x := object(f)
					codes = append(codes, Safe(Text(x["code"]), 50)+": "+Safe(Text(x["Detail"]), 500))
				}
				v.Problem = strings.Join(codes, "; ")
			}
			if ambiguous {
				v.Status = "ambiguous_batch"
				v.Problem = "Repeated batch identity cannot be paired safely."
				v.ExternalID = ""
				v.Amount = nil
				v.Balance = nil
			}
			if len(p) > 0 && v.Requested == nil {
				v.Problem = Safe(v.Problem+" Request amount is unknown.", 1000)
			}
			return v
		}
		for i, x := range req {
			matches := res[x.key]
			var response map[string]any
			if len(matches) == 1 {
				response = matches[0]
			}
			v := makeRow(x.key, x.bid, x.m, response, len(matches) > 1 || reqCounts[x.key] > 1)
			v.ItemKey += fmt.Sprintf(":request:%d", i)
			out = append(out, v)
			consumed[x.key] = len(matches) == 1
		}
		for _, key := range order {
			if consumed[key] {
				continue
			}
			for i, r := range res[key] {
				v := makeRow(key, Text(r["bId"]), nil, r, len(res[key]) > 1 || reqCounts[key] > 1)
				v.ItemKey += fmt.Sprintf(":response:%d", i)
				out = append(out, v)
			}
		}
	}
	if len(out) == 0 {
		out = append(out, Observation{SourceID: id, CampaignID: campaign, SourceCampaignID: campaign, Namespace: "legacy-quickbooks", Kind: "invoice", TargetKind: "invoice", ItemKey: "legacy-unitemized", Observed: observed, Status: "unitemized_export", Problem: "Export range/error metadata is retained, but no item-level provider response was recorded.", Details: json.RawMessage(`{}`)})
	}
	return out
}
