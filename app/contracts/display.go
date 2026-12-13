package contracts

// DisplayLines mirrors the DOA document's media/production/install breakdown.
// It copies every map: rendering never changes stored financial evidence.
func DisplayLines(lines []map[string]string) []map[string]string {
	out := []map[string]string{}
	clone := func(v map[string]string) map[string]string {
		m := map[string]string{}
		for k, s := range v {
			m[k] = s
		}
		return m
	}
	positive := func(s string) bool { n, e := Decimal(s); return e == nil && n.Sign() > 0 }
	for _, original := range lines {
		base := clone(original)
		if !positive(base["quantity"]) {
			base["quantity"] = "1"
		}
		children := []map[string]string{}
		subtract := func(amount string) bool {
			n, e := Decimal(amount)
			if e != nil {
				return false
			}
			n.Neg(n)
			sum, e := Sum(base["totalCost"], Exact(n))
			if e != nil {
				return false
			}
			base["totalCost"] = sum
			return true
		}
		for _, f := range []struct{ key, label string }{{"productionCost", "Production"}, {"installCost", "Initial install"}, {"taxesAndFees", "Taxes and fees"}} {
			if !positive(original[f.key]) {
				continue
			}
			if !subtract(original[f.key]) {
				continue
			}
			base[f.key] = "0"
			child := clone(original)
			child["totalCost"] = original[f.key]
			child["vendorQuote"] = original[f.key]
			child["spots"] = "1"
			child["numPeriods"] = "1"
			child["quantity"] = "1"
			if f.key == "productionCost" && positive(original["totalProductions"]) {
				child["spots"] = original["totalProductions"]
				child["numPeriods"] = original["totalProductions"]
				child["quantity"] = original["totalProductions"]
			}
			child["endDate"] = original["startDate"]
			child["installCost"] = "0"
			child["productionCost"] = "0"
			child["advertisingType"] = original["advertisingType"] + " - " + f.label
			children = append(children, child)
		}
		if positive(original["numberPaidInstalls"]) && positive(original["copyChangeCost"]) {
			amount, e := Cost(original["copyChangeCost"], "1", original["numberPaidInstalls"], "0", "0", 5)
			if e == nil && subtract(amount) {
				child := clone(original)
				child["advertisingType"] += " - Additional install"
				child["totalCost"] = amount
				child["vendorQuote"] = original["copyChangeCost"]
				child["quantity"] = original["numberPaidInstalls"]
				child["spots"] = child["quantity"]
				child["numPeriods"] = "1"
				child["endDate"] = original["startDate"]
				child["installCost"] = "0"
				child["productionCost"] = "0"
				children = append(children, child)
			}
		}
		if positive(original["agencyFee"]) {
			subtract(original["agencyFee"])
		}
		shown := append([]map[string]string{base}, children...)
		for _, line := range shown {
			n, e := Decimal(line["totalCost"])
			if original["displayZeroMediaCost"] == "0" && e == nil && n.Sign() == 0 {
				continue
			}
			out = append(out, line)
		}
	}
	return out
}
