package finance

import (
	"math/big"
	"sort"
	"strings"
)

func movementKey(v Observation) string {
	return Key(v.Namespace, v.Kind, v.ExternalID+":"+v.TargetKind+":"+v.TargetID)
}
func sameValue(a, b Observation) bool {
	return Hash([]any{a.Amount, a.Balance, a.Currency, a.Date, a.Due, a.CampaignID}) == Hash([]any{b.Amount, b.Balance, b.Currency, b.Date, b.Due, b.CampaignID})
}
func Reconcile(in Input, q Query) Report {
	type reviewKey struct {
		campaign int64
		key      string
	}
	reviewIndex := map[reviewKey]Review{}
	for _, r := range in.Reviews {
		reviewIndex[reviewKey{r.CampaignID, r.Key}] = r
	}
	out := Report{Campaign: in.Campaign, SnapshotID: in.SnapshotID, CapturedAt: in.CapturedAt, Counts: in.Counts, Query: q, Items: []Document{}, Totals: []CurrencyTotals{}, Attempts: []Observation{}, Unapplied: []Observation{}, Statements: in.Statements, Unassigned: in.Unassigned, Warnings: []string{}}
	documents := map[string][]Observation{}
	movements := map[string][]Observation{}
	coverage := map[string]string{}
	coverageProof := map[string][]any{}
	for _, batch := range in.Statements {
		if batch.State != "confirmed" || batch.Deleted || !batch.Complete {
			continue
		}
		for _, v := range batch.Rows {
			kind, id := v.Kind, v.ExternalID
			if kind == "payment" || kind == "credit" {
				kind = v.TargetKind
				id = v.TargetID
			}
			if id == "" {
				continue
			}
			key := Key(batch.Namespace, kind, id)
			if batch.Observed > coverage[key] {
				coverage[key] = batch.Observed
			}
			coverageProof[key] = append(coverageProof[key], []any{batch.ID, batch.Revision, batch.Observed, batch.Complete})
		}
	}
	for _, v := range in.Facts {
		if v.Kind == "payment" || v.Kind == "credit" {
			if v.Status == "confirmed" || v.Status == "unresolved_application" {
				movements[movementKey(v)] = append(movements[movementKey(v)], v)
			}
			continue
		}
		if v.Status != "confirmed" || v.ExternalID == "" {
			out.AttemptCount++
			if len(out.Attempts) < 50 {
				out.Attempts = append(out.Attempts, v)
			}
			continue
		}
		key := Key(v.Namespace, v.Kind, v.ExternalID)
		documents[key] = append(documents[key], v)
	}
	applied := map[string][]Observation{}
	movementConflicts := map[string]bool{}

	for _, versions := range movements {
		sort.Slice(versions, func(i, j int) bool {
			if versions[i].Observed != versions[j].Observed {
				return versions[i].Observed > versions[j].Observed
			}
			return versions[i].ID > versions[j].ID
		})
		v := versions[0]
		key := Key(v.Namespace, v.TargetKind, v.TargetID)
		conflict := false
		for _, other := range versions[1:] {
			if other.Observed == v.Observed && !sameValue(v, other) {
				conflict = true
			}
		}
		if v.TargetID == "" || len(documents[key]) == 0 {
			out.UnappliedCount++
			if len(out.Unapplied) < 50 {
				out.Unapplied = append(out.Unapplied, v)
			}
			continue
		}
		applied[key] = append(applied[key], v)

		if conflict || v.Status == "unresolved_application" || v.Amount == nil {
			movementConflicts[key] = true
		}
	}
	all := []Document{}
	totals := map[string]*CurrencyTotals{}
	keys := []string{}
	for key := range documents {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		versions := documents[key]
		sort.Slice(versions, func(i, j int) bool {
			if versions[i].Observed != versions[j].Observed {
				return versions[i].Observed > versions[j].Observed
			}
			return versions[i].ID > versions[j].ID
		})
		v := versions[0]
		d := Document{Key: key, Namespace: v.Namespace, Kind: v.Kind, ExternalID: v.ExternalID, Number: v.Number, Currency: v.Currency, CampaignID: v.CampaignID, Amount: v.Amount, Reported: v.Balance, Requested: v.Requested, Date: v.Date, Due: v.Due, Observed: v.Observed, Coverage: coverage[key], ObservationCount: len(versions), Latest: v, Paid: "0.00", Credits: "0.00", Warnings: []string{}, Status: "unverified"}
		conflict := in.IdentityConflicts[key]
		for _, x := range versions[1:] {
			if x.Observed == v.Observed && !sameValue(v, x) {
				conflict = true
			}
		}
		if conflict {
			d.Warnings = append(d.Warnings, "Provider identity has conflicting same-date observations or campaign attribution. Resolve the source; no authoritative balance is calculated.")
		}
		payments := applied[key]
		sort.Slice(payments, func(i, j int) bool { return movementKey(payments[i]) < movementKey(payments[j]) })
		asOf := d.Observed
		if d.Coverage > asOf {
			asOf = d.Coverage
		}
		for _, p := range payments {
			if p.Date > asOf {
				continue
			}
			if p.Currency != d.Currency {
				d.Warnings = append(d.Warnings, "A supplied movement uses a different currency; it was not netted.")
				movementConflicts[key] = true
				continue
			}
			d.PaymentCount++
			if p.Kind == "credit" {
				d.Credits = Add(d.Credits, p.Amount)
			} else {
				d.Paid = Add(d.Paid, p.Amount)
			}
		}
		if d.Requested != nil {
			d.RequestDifference = Difference(d.Amount, d.Requested)
			if d.RequestDifference != nil && *d.RequestDifference != "0.00" {
				d.Warnings = append(d.Warnings, "Accepted total differs from the archived request. Tax, discounts, omissions or export changes require review.")
			}
		}
		switch {
		case conflict:
			d.Status = "identity_conflict"
		case movementConflicts[key]:
			d.Status = "movement_conflict"
		case d.Amount == nil:
			d.Status = "unknown_amount"
		case d.Currency == "":
			d.Status = "unknown_currency"
		case d.Coverage == "":
			d.Status = "incomplete_history"
		default:
			amount, _ := Number(*d.Amount)
			paid, _ := Number(d.Paid)
			credit, _ := Number(d.Credits)
			sum := new(big.Rat).Sub(amount, paid)
			sum.Sub(sum, credit)
			balance := Exact(sum)
			d.Calculated = &balance
			if d.Reported == nil {
				d.Status = "missing_balance"
			} else if d.Observed != d.Coverage {
				d.Status = "balance_not_aligned"
				d.Warnings = append(d.Warnings, "The reported balance and complete-history attestation are from different dates; no comparison was inferred.")
			} else {
				d.Difference = Difference(d.Reported, d.Calculated)
				if d.Difference != nil && *d.Difference == "0.00" {
					d.Status = "reconciled"
				} else {
					d.Status = "balance_variance"
				}
			}
			if sum.Sign() < 0 {
				d.Status = "overapplied"
			}
		}
		if d.Reported != nil && d.Due != "" && d.Due < d.Observed {
			n, ok := Number(*d.Reported)
			d.PastDue = ok && n.Sign() > 0
		}
		d.Fingerprint = Hash([]any{financialProof(versions), financialProof(payments), coverageProof[key], conflict, movementConflicts[key]})
		if review, ok := reviewIndex[reviewKey{d.CampaignID, key}]; ok {
			r := review
			r.Stale = r.Fingerprint != d.Fingerprint
			d.Review = &r
		}

		if q.Key == key {
			copy := d
			out.Detail = &copy
			evidence := append([]Observation{}, versions...)
			evidence = append(evidence, payments...)
			sort.Slice(evidence, func(i, j int) bool { return evidence[i].ID > evidence[j].ID })
			if len(evidence) > 100 {
				evidence = evidence[:100]
			}
			out.Evidence = evidence
		}
		groupKey := d.Namespace + ":" + d.Kind + ":" + d.Currency
		group := totals[groupKey]
		if group == nil {
			group = &CurrencyTotals{Namespace: d.Namespace, Kind: d.Kind, Currency: d.Currency, Amount: "0.00", Reported: "0.00", Calculated: "0.00", Payments: "0.00", Credits: "0.00"}
			totals[groupKey] = group
		}
		group.Documents++
		if conflict || d.Amount == nil {
			group.Unknown++
		} else {
			group.Amount = Add(group.Amount, d.Amount)
		}
		if !conflict && d.Reported != nil {
			group.Reported = Add(group.Reported, d.Reported)
			group.ReportedCount++
		}
		if d.Calculated != nil {
			group.Calculated = Add(group.Calculated, d.Calculated)
			group.CalculatedCount++
		}
		group.Payments = Add(group.Payments, &d.Paid)
		group.Credits = Add(group.Credits, &d.Credits)
		all = append(all, d)
	}
	// Canonical working documents are sorted independently of map iteration or pages.
	sort.Slice(all, func(i, j int) bool {
		if all[i].Observed != all[j].Observed {
			return all[i].Observed > all[j].Observed
		}
		return all[i].Key < all[j].Key
	})
	out.DocumentCount = len(all)
	sumKeys := []string{}
	for key := range totals {
		sumKeys = append(sumKeys, key)
	}
	sort.Strings(sumKeys)
	for _, key := range sumKeys {
		out.Totals = append(out.Totals, *totals[key])
	}
	for _, d := range all {
		if q.Kind != "all" && q.Kind != "" && q.Kind != d.Kind || q.Currency != "" && q.Currency != d.Currency {
			continue
		}
		if q.State != "all" && q.State != "" {
			matches := q.State == d.Status || q.State == "needs_review" && d.Status != "reconciled" || q.State == "unassigned" && d.CampaignID == 0
			if !matches {
				continue
			}
		}
		if q.Search != "" && !strings.Contains(strings.ToLower(d.Number+" "+d.ExternalID+" "+d.Namespace), strings.ToLower(q.Search)) {
			continue
		}
		out.Matching = append(out.Matching, d)
		if out.Total >= (q.Page-1)*25 && len(out.Items) < 25 {
			out.Items = append(out.Items, d)
		}
		out.Total++
	}
	// Sort attempts/unapplied before truncation is performed by the stable input order.
	batchProof := []any{}
	out.Statements = []Statement{}
	for _, v := range in.Statements {
		if v.State == "confirmed" {
			batchProof = append(batchProof, []any{v.ID, v.Revision, v.FileDigest, v.Observed, v.Complete, v.Deleted})
		}
		summary := v
		summary.Rows = nil
		out.Statements = append(out.Statements, summary)
	}
	out.Fingerprint = Hash([]any{in.SnapshotID, financialProof(in.Facts), batchProof, in.IdentityConflicts})
	out.Warnings = append(out.Warnings, "Archived provider balances are dated observations, not live balances or proof of payment. Payments/credits include only supplied application evidence. Complete-history assertions are made by the importing user; no accounting provider is contacted.", "Totals are separate for invoice receivables and vendor bills, and for every currency. Unknown/conflicting facts are never silently netted or treated as zero.")
	if in.SnapshotID == 0 {
		out.Warnings = append(out.Warnings, "Financial source has not been imported; absence is not a zero balance.")
	}
	return out
}

func financialProof(facts []Observation) []Observation {
	out := make([]Observation, len(facts))
	copy(out, facts)
	for i := range out {
		out[i].Details = nil
	}
	return out
}
