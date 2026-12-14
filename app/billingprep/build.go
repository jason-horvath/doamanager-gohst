package billingprep

import (
	"encoding/json"
	"fmt"
	"gohst/app/billing"
	"gohst/app/finance"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var token = regexp.MustCompile(`\{([^{}]+)\}`)

func Required(template string, raw json.RawMessage) ([]int64, []string) {
	ids := []int64{}
	issues := []string{}
	seen := map[int64]bool{}
	add := func(s string) {
		n, e := strconv.ParseInt(s, 10, 64)
		if e != nil || n < 0 {
			issues = append(issues, "Unsupported memo token {"+s+"}.")
			return
		}
		if !seen[n] {
			ids = append(ids, n)
			seen[n] = true
		}
	}
	if len(raw) > 0 && string(raw) != "null" && string(raw) != `""` {
		var wrapped string
		if json.Unmarshal(raw, &wrapped) == nil {
			raw = []byte(wrapped)
		}
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) != nil {
			issues = append(issues, "Declared memo columns are malformed; choose a reviewed custom template.")
		} else {
			for _, v := range values {
				var s string
				if json.Unmarshal(v, &s) != nil {
					s = string(v)
				}
				add(s)
			}
		}
	}
	for _, m := range token.FindAllStringSubmatch(template, -1) {
		add(m[1])
	}
	return ids, issues
}
func ValidateQuery(q Query) (Query, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.Kind == "" {
		q.Kind = "all"
	}
	if q.State == "" {
		q.State = "all"
	}
	if q.Sort == "" {
		q.Sort = "date"
	}
	if q.Page < 1 || q.Page > 100000 || len(q.Search) > 180 || strings.ContainsRune(q.Search, 0) || !one(q.Kind, "all", "MEDIA_COST", "INSTALL_COST", "PRODUCTION_COST") || !one(q.State, "all", "missing", "conflict", "ready") || !one(q.Sort, "date", "unit", "vendor_unit", "assignment") {
		return q, fmt.Errorf("Invalid preparation filters")
	}
	for _, d := range []string{q.From, q.Until} {
		if d != "" {
			if _, e := time.Parse("2006-01-02", d); e != nil {
				return q, fmt.Errorf("Invalid preparation date")
			}
		}
	}
	if q.From != "" && q.Until != "" && q.From > q.Until {
		return q, fmt.Errorf("Invalid date window")
	}
	return q, nil
}
func one(s string, vs ...string) bool {
	for _, v := range vs {
		if s == v {
			return true
		}
	}
	return false
}
func Build(in Input, q Query) (Report, error) {
	q, e := ValidateQuery(q)
	if e != nil {
		return Report{}, e
	}
	out := Report{Campaign: in.Billing.Campaign, Query: q, Profile: in.Profile, Agency: in.Agency, Parents: in.Parents, Catalog: in.Catalog, Rows: []Row{}, All: []Row{}, Issues: []string{}, Columns: []CodeType{}, SnapshotID: in.SnapshotID}
	out.Fingerprint = finance.Hash([]any{Version, in})
	p := &out.Profile
	if p.Mode == "" {
		p.Mode = "inherit"
	}
	if p.UnitPreference == "" {
		p.UnitPreference = in.SourcePreference
	}
	if !one(p.UnitPreference, "DOA_UNIT_ID", "VENDOR_UNIT_ID") {
		p.UnitPreference = "DOA_UNIT_ID"
	}
	if in.Agency.Blocked {
		out.Issues = append(out.Issues, "The source agency is deleted; review billing ownership before proceeding.")
	}
	agency := in.Agency
	out.TemplateSource = "Agency " + agency.Name
	if p.Mode == "inherit" && strings.TrimSpace(agency.Template) == "" {
		choice := -1
		for i, v := range in.Parents {
			if v.ID == p.ParentID {
				choice = i
			}
		}
		if p.ParentID > 0 && choice < 0 {
			out.Issues = append(out.Issues, "The selected template parent is no longer a recorded active parent.")
		}
		if p.ParentID == 0 && len(in.Parents) == 1 {
			choice = 0
		}
		if p.ParentID == 0 && len(in.Parents) > 1 {
			out.Issues = append(out.Issues, "Choose a parent agency explicitly; multiple relationships were recorded.")
		}
		if choice >= 0 {
			if in.Parents[choice].Blocked {
				out.Issues = append(out.Issues, "The parent relationship is circular or unresolved.")
			} else {
				agency = in.Parents[choice]
				out.TemplateSource = "Parent agency " + agency.Name
			}
		}
	}
	raw := agency.Columns
	out.BillingPreference = in.Agency.BillingPreference
	if p.Mode == "custom" {
		raw, _ = json.Marshal(p.Columns)
		out.TemplateSource = "Proposal override"
	} else {
		p.Template = agency.Template
	}
	if strings.TrimSpace(p.Template) == "" {
		out.Issues = append(out.Issues, "No invoice memo template is configured.")
	}
	if len(p.Template) > 8000 {
		return out, fmt.Errorf("Memo template exceeds 8 KB; use a shorter reviewed proposal template")
	}
	required, issues := Required(p.Template, raw)
	if len(required) > 50 {
		return out, fmt.Errorf("More than 50 required code columns; review the memo template")
	}
	out.Issues = append(out.Issues, issues...)
	p.Columns = required
	catalog := map[int64]CodeType{}
	for _, v := range in.Catalog {
		catalog[v.ID] = v
	}
	required = append([]int64{}, required...)
	for _, id := range required {
		if id == 0 {
			continue
		}
		v, ok := catalog[id]
		if !ok || !v.Active {
			out.Issues = append(out.Issues, fmt.Sprintf("Required code #%d is unknown or inactive.", id))
			if !ok {
				v = CodeType{ID: id, Label: fmt.Sprintf("Unknown code #%d", id)}
			}
		}
		out.Columns = append(out.Columns, v)
	}
	result, e := billing.Calculate(in.Billing.Source)
	if e != nil {
		return out, e
	}
	for _, v := range result.Issues {
		if v.Error {
			out.Issues = append(out.Issues, v.Message)
		}
	}
	if result.Unallocated != "0.00" {
		out.Issues = append(out.Issues, "Unallocated billing extras require review: "+result.Unallocated)
	}
	if in.SnapshotID == 0 || in.Billing.FlightImportedAt == nil || in.Billing.ContractImportedAt == nil {
		out.Issues = append(out.Issues, "Financial, Flight and Contract source imports must be available.")
	}
	if in.Billing.Campaign.StageID != 2 && in.Billing.Campaign.StageID != 5 {
		out.Issues = append(out.Issues, "Campaign is outside the source won/hold billing-preparation stages.")
	}
	source := map[string][]SourceCode{}
	for _, v := range in.Codes {
		k := finance.Hash([]any{v.Assignment, v.Date, v.Kind, v.Type})
		source[k] = append(source[k], v)
	}
	native := map[string]NativeCell{}
	for _, v := range in.Cells {
		native[v.RowKey+":"+strconv.FormatInt(v.Type, 10)] = v
	}
	start, end := "", ""
	for _, c := range result.Charges {
		if start == "" || c.Date < start {
			start = c.Date
		}
		if c.End > end {
			end = c.End
		}
	}
	if start != "" {
		out.DateRange = formatDate(start) + " - " + formatDate(end)
	}
	for _, c := range result.Charges {
		// Billing Dates rounds the complete dated charge, not each component.
		// Assign its cent residual to media so split rows sum to that same amount.
		mediaValue := c.Media
		if c.Known {
			afterInstall := finance.Difference(&c.Amount, &c.Installation)
			mediaValue = *finance.Difference(afterInstall, &c.Production)
		}
		for _, part := range []struct {
			kind, value string
			always      bool
		}{{"MEDIA_COST", mediaValue, true}, {"INSTALL_COST", c.Installation, false}, {"PRODUCTION_COST", c.Production, false}} {
			if !part.always && (part.value == "" || part.value == "0.00") {
				continue
			}
			row := Row{Key: finance.Hash([]any{c.Kind, c.ID, c.Date, part.kind}), Kind: part.kind, AssignmentID: c.ID, RecordKind: c.Kind, LegacyAssignment: in.LegacyAssignments[c.ID], BoardID: c.BoardID, Date: c.Date, End: c.End, Unit: c.Unit, Vendor: c.Vendor, Market: c.Market, Cells: []Cell{}, Issues: []string{}}
			if part.kind == "MEDIA_COST" && c.Known && mediaValue != c.Media {
				row.Issues = append(row.Issues, "Media includes the cent rounding residual so split rows equal the complete Billing Dates charge.")
			}
			row.Identifier = strconv.FormatInt(c.BoardID, 10)
			if p.UnitPreference == "VENDOR_UNIT_ID" {
				row.Identifier = c.Unit
				if c.BoardID > 0 && strings.TrimSpace(c.Unit) == "" {
					row.Issues = append(row.Issues, "Preferred vendor unit identifier is missing.")
				}
			}
			if c.BoardID <= 0 {
				row.Identifier = c.Unit
				row.LegacyAssignment = ""
			}
			if c.Known {
				value := part.value
				row.Amount = &value
			} else {
				row.Issues = append(row.Issues, "Unknown calculated amount.")
			}
			values := map[int64]string{0: out.DateRange}
			for _, typ := range out.Columns {
				cell := Cell{Type: typ.ID, Origin: "blank", SourceIDs: []int64{}}
				matches := source[finance.Hash([]any{row.LegacyAssignment, row.Date, row.Kind, typ.ID})]
				distinct := map[string]bool{}
				for _, v := range matches {
					cell.SourceIDs = append(cell.SourceIDs, v.ID)
					if v.Active {
						distinct[v.Value] = true
					} else {
						cell.Retained++
					}
				}
				if len(distinct) == 1 {
					for v := range distinct {
						cell.Value = v
					}
					cell.Origin = "source"
				}
				if len(distinct) > 1 {
					cell.Conflict = true
					cell.Origin = "conflict"
				}
				if n, ok := native[row.Key+":"+strconv.FormatInt(typ.ID, 10)]; ok {
					cell.Revision = n.Revision
					if !n.Source {
						cell.Value = n.Value
						cell.Conflict = false
						cell.Origin = "override"
						if n.Deleted {
							cell.Value = ""
							cell.Origin = "cleared"
							cell.CanRestore = n.Value != ""
						}
					}
				}
				if strings.TrimSpace(cell.Value) == "" || cell.Conflict {
					row.Missing++
					out.Missing++
				}
				if cell.Conflict {
					out.Conflicts++
				}
				out.Required++
				values[typ.ID] = cell.Value
				row.Cells = append(row.Cells, cell)
			}
			row.Memo = token.ReplaceAllStringFunc(p.Template, func(s string) string {
				n, e := strconv.ParseInt(s[1:len(s)-1], 10, 64)
				if e != nil {
					return "[unsupported " + s + "]"
				}
				v := values[n]
				if strings.TrimSpace(v) == "" {
					return "[missing " + s + "]"
				}
				return v
			})
			if row.Missing > 0 || len(row.Issues) > 0 {
				out.Unready++
			}
			if (len(out.All)+1)*len(out.Columns) > MaxCells {
				return out, fmt.Errorf("More than 100,000 code cells; reduce the required columns before editing")
			}
			out.All = append(out.All, row)
			if len(out.All) > MaxRows {
				return out, fmt.Errorf("More than 20,000 preparation rows; split the campaign before editing")
			}
		}
	}
	out.RowCount = len(out.All)
	out.Ready = out.RowCount > 0 && out.Unready == 0 && len(out.Issues) == 0
	matching := Matching(out.All, q)
	out.Total = len(matching)
	for i := range matching {
		matching[i].Below = len(matching) - i - 1
	}
	startPage := (q.Page - 1) * 25
	if startPage < len(matching) {
		out.Rows = matching[startPage:min(startPage+25, len(matching))]
	}
	return out, nil
}
func formatDate(v string) string {
	t, e := time.Parse("2006-01-02", v)
	if e != nil {
		return v
	}
	return t.Format("01/02/2006")
}
func Matching(all []Row, q Query) []Row {
	rows := []Row{}
	for _, v := range all {
		conflict := false
		for _, c := range v.Cells {
			conflict = conflict || c.Conflict
		}
		if q.Kind != "all" && q.Kind != "" && v.Kind != q.Kind || q.From != "" && v.Date < q.From || q.Until != "" && v.Date > q.Until || q.State == "missing" && v.Missing == 0 || q.State == "conflict" && !conflict || q.State == "ready" && (v.Missing > 0 || len(v.Issues) > 0) {
			continue
		}
		if q.Search != "" && !strings.Contains(strings.ToLower(v.Unit+" "+v.Identifier+" "+v.Vendor+" "+v.Market+" "+v.Memo), strings.ToLower(q.Search)) {
			continue
		}
		rows = append(rows, v)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if q.Sort == "vendor_unit" && strings.ToLower(a.Unit) != strings.ToLower(b.Unit) {
			return strings.ToLower(a.Unit) < strings.ToLower(b.Unit)
		}
		if q.Sort == "assignment" && a.AssignmentID != b.AssignmentID {
			return a.AssignmentID < b.AssignmentID
		}
		if q.Sort == "unit" && a.BoardID != b.BoardID {
			return a.BoardID < b.BoardID
		}
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if a.BoardID != b.BoardID {
			return a.BoardID < b.BoardID
		}
		if a.AssignmentID != b.AssignmentID {
			return a.AssignmentID < b.AssignmentID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Key < b.Key
	})
	return rows
}
