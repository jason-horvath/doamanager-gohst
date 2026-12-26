package commercial

import (
	"fmt"
	"math/big"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Invalid struct{ Fields map[string]string }

func (e *Invalid) Error() string { return "Review the highlighted proposal fields." }

var decimal = regexp.MustCompile(`^\d{1,12}(?:\.\d{1,5})?$`)
var integer = regexp.MustCompile(`^\d{1,18}$`)
var zip = regexp.MustCompile(`^\d{5}(?:-\d{4})?$`)

func Normalize(c Command) (Command, error) {
	if c.Copy == nil {
		c.Copy = DefaultCopy()
	} else {
		copy := *c.Copy
		c.Copy = &copy
	}
	if !slices.Contains([]string{"edit", "stage", "duplicate", "version", "archive", "restore"}, c.Action) || c.Revision < 0 || len(c.Proof) != 64 || len(c.RequestKey) < 12 || len(c.RequestKey) > 100 {
		return c, &Invalid{Fields: map[string]string{"_form": "This proposal action is incomplete or invalid. Reload the proposal and review it again."}}
	}
	if !regexp.MustCompile(`^[A-Za-z0-9:_-]+$`).MatchString(c.RequestKey) {
		return c, &Invalid{Fields: map[string]string{"_form": "The request identifier contains unsupported characters. Reload the proposal and review it again."}}
	}
	c.Reason = strings.TrimSpace(c.Reason)
	bad := map[string]string{}
	if !validText(c.Reason, 1000) || c.Reason == "" {
		bad["reason"] = "Add a change reason of 1–1,000 characters."
	}
	if c.PeriodPolicy == "" {
		c.PeriodPolicy = "recalculate"
	}
	if c.PeriodPolicy != "recalculate" && c.PeriodPolicy != "preserve" {
		bad["period_policy"] = "Choose recalculation or preserved custom periods."
	}
	if len(c.Fields) > len(Fields)+len(StageFields) {
		bad["_form"] = "Too many fields."
	}
	fields := map[string]string{}
	for k, v := range c.Fields {
		f, ok := Definition(k)
		if !ok || c.Action != "stage" && slices.ContainsFunc(StageFields, func(f Field) bool { return f.Key == k }) || c.Action == "stage" && !slices.ContainsFunc(StageFields, func(f Field) bool { return f.Key == k }) || !slices.Contains([]string{"stage", "edit", "duplicate"}, c.Action) {
			bad[k] = "This field is not editable in this action."
			continue
		}
		v = strings.TrimSpace(v)
		limit := f.Max
		if limit == 0 {
			limit = 1000
		}
		if !validText(v, limit) {
			bad[k] = "Enter valid text within the allowed length."
			continue
		}
		switch f.Kind {
		case "integer", "reference":
			if v == "" {
				v = "0"
			}
			if !integer.MatchString(v) {
				bad[k] = "Choose a valid nonnegative identifier."
			} else if _, e := strconv.ParseInt(v, 10, 64); e != nil {
				bad[k] = "Identifier is too large."
			}
		case "bool":
			if v != "0" && v != "1" {
				bad[k] = "Choose yes or no."
			}
		case "date":
			if v != "" {
				d, e := time.Parse("2006-01-02", v)
				if e != nil || d.Year() < 1 {
					bad[k] = "Use a real calendar date (YYYY-MM-DD)."
				}
			}
		case "datetime":
			if v != "" {
				found := false
				for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02"} {
					if d, e := time.Parse(layout, v); e == nil && d.Year() > 0 {
						v = d.Format("2006-01-02 15:04:05")
						found = true
						break
					}
				}
				if !found {
					bad[k] = "Enter a calendar date and time in Eastern time."
				}
			}
		case "money", "percent", "distance":
			if v != "" {
				parts := strings.Split(v, ".")
				scale := 2
				if f.Kind == "distance" {
					scale = 5
				}
				if !decimal.MatchString(v) || len(parts) > 1 && len(parts[1]) > scale {
					bad[k] = fmt.Sprintf("Enter a nonnegative decimal with at most %d fractional digits.", scale)
				} else {
					n, _ := new(big.Rat).SetString(v)
					v = n.FloatString(scale)
				}
			}
		case "email":
			if v != "" {
				a, e := mail.ParseAddress(v)
				if e != nil || a.Address != v {
					bad[k] = "Enter one email address."
				}
			}
		case "select":
			allowed := map[string][]string{"strength": {"10", "50", "75", "90", "100"}, "rating_range": {"1", "4"}, "rating_by": {"1", "2"}, "board_id": {"both", "id", "unitNumber"}, "stage": {"1", "2", "3", "4", "5", "6", "7"}, "job_stage": {"0", "1", "2", "3"}}
			if v != "" && !slices.Contains(allowed[f.Lookup], v) {
				bad[k] = "Choose a supported option."
			}
		case "zips":
			if v != "" {
				items := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' || r == ' ' })
				if len(items) > 15000 {
					bad[k] = "Choose at most 15,000 ZIP codes."
				}
				seen := map[string]bool{}
				out := []string{}
				for _, z := range items {
					if !zip.MatchString(z) {
						bad[k] = "Use five-digit or ZIP+4 codes, separated by commas or spaces."
					}
					if !seen[z] {
						seen[z] = true
						out = append(out, z)
					}
				}
				v = strings.Join(out, ",")
			}
		}
		fields[k] = v
	}
	c.Fields = fields
	if c.Markets != nil {
		if len(*c.Markets) > 5000 {
			bad["markets"] = "Choose at most 5,000 markets."
		}
		seen := map[int64]bool{}
		out := []int64{}
		for _, id := range *c.Markets {
			if id <= 0 || seen[id] {
				bad["markets"] = "Choose each market once using a valid identifier."
			}
			seen[id] = true
			out = append(out, id)
		}
		c.Markets = &out
	}
	if c.Audiences != nil {
		copy := append([]Audience{}, (*c.Audiences)...)
		c.Audiences = &copy
		if len(*c.Audiences) > 100 {
			bad["audiences"] = "Choose at most 100 audience datasets."
		}
		seen := map[int64]bool{}
		for i, a := range *c.Audiences {
			if a.ID <= 0 || seen[a.ID] || a.Sex < 0 || a.Sex > 2 {
				bad["audiences"] = "Choose each valid audience once."
			}
			seen[a.ID] = true
			metrics := []string{}
			for _, m := range a.Metrics {
				if !slices.Contains([]string{"reach", "reachPer", "frequency", "trpPer", "geoIndex"}, m) {
					bad["audiences"] = "Choose supported audience metrics."
				}
				if !slices.Contains(metrics, m) {
					metrics = append(metrics, m)
				}
			}
			(*c.Audiences)[i].Metrics = metrics
		}
	}
	if c.NewProduct != nil {
		copy := *c.NewProduct
		c.NewProduct = &copy
		p := c.NewProduct
		p.Name = strings.TrimSpace(p.Name)
		p.Code = strings.TrimSpace(p.Code)
		if !validText(p.Name, 200) || p.Name == "" || !validText(p.Code, 80) || p.Code == "" {
			bad["new_product"] = "Enter a product name and code."
		}
	}
	if c.NewBuyer != nil {
		copy := *c.NewBuyer
		c.NewBuyer = &copy
		p := c.NewBuyer
		p.First = strings.TrimSpace(p.First)
		p.Last = strings.TrimSpace(p.Last)
		p.Email = strings.TrimSpace(p.Email)
		if p.CompanyID <= 0 || !validText(p.First, 150) || !validText(p.Last, 150) || p.First == "" && p.Last == "" || !validText(p.Phone, 80) {
			bad["new_buyer"] = "Enter a buyer name and one of this proposal's companies."
		}
		if p.Email != "" {
			a, e := mail.ParseAddress(p.Email)
			if e != nil || a.Address != p.Email {
				bad["new_buyer"] = "Enter a valid buyer email address."
			}
		}
	}
	if c.Action != "edit" && c.Action != "duplicate" && (c.Markets != nil || c.Audiences != nil || c.NewProduct != nil || c.NewBuyer != nil) {
		bad["_form"] = "Use commercial editing for these selections."
	}
	if len(bad) > 0 {
		return c, &Invalid{bad}
	}
	return c, nil
}
func validText(s string, n int) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= n
}
func Merged(before map[string]string, c Command) (map[string]string, []Change, error) {
	after := map[string]string{}
	for k, v := range before {
		after[k] = v
	}
	changes := []Change{}
	for k, v := range c.Fields {
		if before[k] != v {
			after[k] = v
			f, _ := Definition(k)
			changes = append(changes, Change{k, f.Label, before[k], v})
		}
	}
	bad := map[string]string{}
	if after["campaignName"] == "" {
		bad["campaignName"] = "A campaign name is required."
	}
	if ID(after["agencyId"]) <= 0 && ID(after["clientId"]) <= 0 {
		bad["clientId"] = "Choose an advertiser or agency."
	}
	if c.Fields["startDate"] != "" || c.Fields["endDate"] != "" || has(c.Fields, "startDate") || has(c.Fields, "endDate") {
		if (after["startDate"] == "") != (after["endDate"] == "") || after["endDate"] < after["startDate"] {
			bad["endDate"] = "Enter both campaign dates with the end on or after the start."
		}
	}
	if has(c.Fields, "dueDate") || has(c.Fields, "clientDueDate") {
		if (after["dueDate"] == "") != (after["clientDueDate"] == "") || after["clientDueDate"] < after["dueDate"] {
			bad["clientDueDate"] = "Enter both RFP deadlines; client due must be on or after vendor due."
		}
	}
	if after["status"] == "3" && c.Action == "stage" && strings.TrimSpace(after["lostReason"]) == "" && ID(after["lostReasonId"]) <= 0 {
		bad["lostReason"] = "Record why the proposal was lost."
	}
	if after["status"] == "2" && c.Action == "stage" {
		s, e1 := time.Parse("2006-01-02", after["startDate"])
		e, e2 := time.Parse("2006-01-02", after["endDate"])
		if e1 != nil || e2 != nil || e.Before(s) {
			bad["status"] = "Save valid campaign dates before marking the proposal Won."
		}
	}
	if c.Action == "stage" && before["status"] == "2" && after["status"] != "2" {
		after["jobStatus"] = "0"
	}
	if after["status"] == "5" && ID(after["strength"]) < 75 {
		after["strength"] = "75"
		changes = append(changes, Change{"strength", "Proposal strength", before["strength"], "75"})
	}
	if len(bad) > 0 {
		return after, changes, &Invalid{bad}
	}
	changes = []Change{}
	for k, v := range after {
		if v != before[k] {
			if f, ok := Definition(k); ok {
				changes = append(changes, Change{k, f.Label, before[k], v})
			}
		}
	}
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.Key, b.Key) })
	return after, changes, nil
}
func has(m map[string]string, k string) bool { _, ok := m[k]; return ok }
func ID(s string) int64                      { v, _ := strconv.ParseInt(s, 10, 64); return v }

// Comparable normalizes presentation differences only. Invalid source values are
// deliberately returned unchanged, so an unrelated sparse edit preserves them.
func Comparable(key, value string) string {
	f, ok := Definition(key)
	if !ok {
		return value
	}
	v := strings.TrimSpace(value)
	switch f.Kind {
	case "reference", "integer":
		if v == "" {
			return "0"
		}
		if n, e := strconv.ParseInt(v, 10, 64); e == nil {
			return strconv.FormatInt(n, 10)
		}
	case "select":
		if f.Lookup == "board_id" && (v == "" || !slices.Contains([]string{"both", "id", "unitNumber"}, v)) {
			return "both"
		}
	case "bool":
		if v == "" {
			return "0"
		}
	case "date":
		if len(v) >= 10 {
			if d, e := time.Parse("2006-01-02", v[:10]); e == nil && d.Year() > 0 {
				return d.Format("2006-01-02")
			}
		}
	case "datetime":
		for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02"} {
			if d, e := time.Parse(layout, v); e == nil && d.Year() > 0 {
				return d.Format("2006-01-02 15:04:05")
			}
		}
	case "money", "percent", "distance":
		if decimal.MatchString(v) {
			if n, ok := new(big.Rat).SetString(v); ok {
				scale := 2
				if f.Kind == "distance" {
					scale = 5
				}
				out := n.FloatString(scale)
				rounded, _ := new(big.Rat).SetString(out)
				if rounded.Cmp(n) == 0 {
					return out
				}
			}
		}
	}
	return value
}
