package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/production"
	"gohst/app/services"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Production struct{ db *sql.DB }

func NewProduction(db *sql.DB) *Production { return &Production{db} }
func productionJSON(v any) string          { b, _ := json.Marshal(v); return string(b) }
func productionAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, write bool) (models.Campaign, error) {
	if a.Role != "admin" {
		return models.Campaign{}, services.ErrForbidden
	}
	p, _, e := documentAccess(ctx, tx, a, c, 0, write)
	if e == nil && write && p.RowStatus != 1 {
		return p, services.ErrDeleted
	}
	return p, e
}
func (r *Production) Page(ctx context.Context, a models.StaffProfile, c int64) (models.ProductionPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_production_source.go.Page")
	if e != nil {
		return models.ProductionPage{}, e
	}
	defer tx.Rollback()
	d, e := productionSource(ctx, tx, a, c)
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
func productionSource(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64) (models.ProductionPage, error) {
	d := models.ProductionPage{Lines: []models.ProductionLine{}, Options: map[string][]models.ProductionChoice{}, SourceHistory: []json.RawMessage{}, Orders: []models.ProductionOrder{}, History: []models.ProductionEvent{}}
	var e error
	d.Campaign, e = productionAccess(ctx, tx, a, c, false)
	if e != nil {
		return d, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT coalesce(data->>'printerOrderId','0') FROM campaign.effective r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='proposal' AND source_id=$1`, c).Scan(&d.LegacyOrderRef); e != nil {
		return d, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM production.import)`).Scan(&d.SourceImported); e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT source_table,source_id,CASE WHEN source_table='lu_production_status' THEN coalesce(nullif(data->>'altContent',''),data->>'content','') ELSE coalesce(data->>'content','') END,coalesce(data->>'parentId',''),coalesce(data->>'rowStatus','1')='1' FROM production.source s JOIN production.import i ON i.snapshot_id=s.snapshot_id WHERE source_table IN('lu_production_material','lu_production_ship_method','lu_production_status') ORDER BY 3,2`)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var t string
		var o models.ProductionChoice
		if e = rows.Scan(&t, &o.ID, &o.Name, &o.Code, &o.Active); e != nil {
			break
		}
		kind := map[string]string{"lu_production_material": "materials", "lu_production_ship_method": "shipping", "lu_production_status": "statuses"}[t]
		d.Options[kind] = append(d.Options[kind], o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT c.id,c.name,c.business_status=1 AND NOT c.is_deleted FROM crm.companies c WHERE c.type_id=7 ORDER BY c.name,c.id`)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var o models.ProductionChoice
		if e = rows.Scan(&o.ID, &o.Name, &o.Active); e != nil {
			break
		}
		d.Options["printers"] = append(d.Options["printers"], o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	rows, e = tx.QueryContext(ctx, `WITH lines AS (SELECT 'assignment:'||r.id k,r.id,r.campaign_id,r.flight_id,r.creative_id,r.data,r.is_deleted FROM flights.records r WHERE kind='assignment' AND campaign_id=$1 UNION ALL SELECT 'legacy:'||s.source_id,s.source_id,$1,0,0,s.data,s.data->>'rowStatus' IS DISTINCT FROM '1' FROM production.source s JOIN production.import i ON i.snapshot_id=s.snapshot_id WHERE s.source_table='proposal_billboard_details' AND (s.data->>'proposalId')::bigint=$1) SELECT l.k,l.id,l.flight_id,l.creative_id,l.data,l.is_deleted,(l.k LIKE 'legacy:%' OR cr.id IS NOT NULL AND NOT cr.is_deleted AND f.id IS NOT NULL AND NOT f.is_deleted),coalesce(b.data,'{}'),coalesce(v.name,''),coalesce(t.data,'{}'),coalesce(cr.data,'{}'),coalesce(f.data,'{}'),coalesce(loc.data,'{}'),coalesce(st.code,''),coalesce(p.revision,0),coalesce(p.source_hash,''),p.data FROM lines l CROSS JOIN legacy.current_snapshot cs LEFT JOIN inventory.effective b ON b.snapshot_id=cs.snapshot_id AND b.source_table='billboard' AND b.source_id=nullif(l.data->>'billboardId','')::bigint LEFT JOIN crm.companies v ON v.id=coalesce(nullif(l.data->>'companyId','')::bigint,nullif(b.data->>'companyId','')::bigint) LEFT JOIN legacy.records t ON t.snapshot_id=cs.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=coalesce(nullif(l.data->>'advertisingType','')::bigint,nullif(b.data->>'typeId','')::bigint) LEFT JOIN flights.records cr ON cr.kind='creative' AND cr.id=l.creative_id AND cr.campaign_id=$1 LEFT JOIN flights.records f ON f.kind='flight' AND f.id=l.flight_id AND f.campaign_id=$1 LEFT JOIN grid_source.import gi ON true LEFT JOIN grid_source.source loc ON loc.snapshot_id=gi.snapshot_id AND loc.source_table='location' AND loc.source_id=coalesce(nullif(l.data->>'shipToLocationId','')::bigint,nullif(b.data->>'shipToLocationId','')::bigint) LEFT JOIN crm.states st ON st.id=nullif(loc.data->>'state','')::bigint LEFT JOIN production.plans p ON p.campaign_id=$1 AND p.line_key=l.k ORDER BY l.flight_id,l.creative_id,l.id,l.k LIMIT 5001`, c)
	if e != nil {
		return d, e
	}
	catalogHash := production.Hash(d.Options)
	for rows.Next() {
		var l models.ProductionLine
		var raw, b, t, cr, f, loc, plan []byte
		var state string
		if e = rows.Scan(&l.Key, &l.ID, &l.FlightID, &l.CreativeID, &raw, &l.Deleted, &l.ContextValid, &b, &l.Vendor, &t, &cr, &f, &loc, &state, &l.Revision, &l.PlanSourceHash, &plan); e != nil {
			break
		}
		v, bv, tv, cv, fv, lv := contractValues(raw), contractValues(b), contractValues(t), contractValues(cr), contractValues(f), contractValues(loc)
		n := func(s string) int64 { x, _ := strconv.ParseInt(s, 10, 64); return x }
		pick := func(k string) string {
			if s := v[k]; s != "" {
				return s
			}
			return bv[k]
		}
		l.Found = len(bv) > 0
		l.Kind = strings.Split(l.Key, ":")[0]
		l.BoardID = n(v["billboardId"])
		l.EntryID = n(v["proposalBillboardId"])
		l.Number = pick("unitNumber")
		l.Type = tv["content"]
		l.Digital = tv["isDigital"] == "1"
		l.SourceStatus = production.Label(d.Options, "statuses", n(v["printStatus"]))
		defaults := []string{}
		for _, material := range d.Options["materials"] {
			if material.Code != "" && material.Code == tv["defaultProduct"] {
				defaults = append(defaults, material.Name)
			}
		}
		l.DefaultMaterial = strings.Join(defaults, "; ")
		l.OriginalMaterial = n(v["printProductOrg"])
		l.OriginalShipping = n(v["printShipMethodOrg"])
		l.Plan = models.ProductionPlan{PrinterID: n(v["printerId"]), MaterialID: n(v["printProduct"]), ShippingID: n(v["printShipMethod"]), Quantity: v["quantity"], Height: pick("height"), Width: pick("width"), PostDate: fv["startDate"], Design: cv["creativeName"], ShipTo: models.ProductionAddress{Name: lv["locationName"], Address: lv["address"], City: lv["city"], State: state, ZIP: lv["zip"]}}
		if l.Kind == "legacy" {
			l.Plan.PostDate = v["flightStart"]
			l.Plan.Design = v["creativeName"]
		}
		if len(l.Plan.PostDate) > 10 {
			l.Plan.PostDate = l.Plan.PostDate[:10]
		}
		l.SourceHash = production.Hash([]any{json.RawMessage(raw), json.RawMessage(b), json.RawMessage(t), json.RawMessage(cr), json.RawMessage(f), json.RawMessage(loc), l.Deleted, l.ContextValid, state, l.Vendor, catalogHash})
		if len(plan) > 0 {
			if e = json.Unmarshal(plan, &l.Plan); e != nil {
				break
			}
		}
		for _, option := range d.Options["materials"] {
			if option.ID == l.Plan.MaterialID {
				l.MaterialName = option.Name
				l.MaterialCode = option.Code
			}
		}
		for _, option := range d.Options["shipping"] {
			if option.ID == l.Plan.ShippingID {
				l.ShippingName = option.Name
				l.ShippingCode = option.Code
			}
		}
		l.Issues = production.Issues(l, d.Options)
		d.Lines = append(d.Lines, l)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if len(d.Lines) > 5000 {
		return d, &services.ValidationError{Fields: map[string]string{"_form": "This campaign exceeds the 5,000-placement production limit. Split the campaign before preparing orders."}}
	}
	// Retained order bindings are separate from the placement's source/revision fingerprint.
	bindings, err := tx.QueryContext(ctx, `SELECT o.id,o.state,line->>'key' FROM production.orders o CROSS JOIN LATERAL jsonb_array_elements(o.snapshot->'lines') line WHERE o.campaign_id=$1 AND o.state<>'cancelled' ORDER BY o.id DESC`, c)
	if err != nil {
		return d, err
	}
	bound := map[string]struct {
		id    int64
		state string
	}{}
	for bindings.Next() {
		var id int64
		var state, key string
		if err = bindings.Scan(&id, &state, &key); err != nil {
			break
		}
		if _, ok := bound[key]; !ok {
			bound[key] = struct {
				id    int64
				state string
			}{id, state}
		}
	}
	if err == nil {
		err = bindings.Err()
	}
	bindings.Close()
	if err != nil {
		return d, err
	}
	for i := range d.Lines {
		if b, ok := bound[d.Lines[i].Key]; ok {
			d.Lines[i].OrderID = b.id
			d.Lines[i].OrderState = b.state
			d.Lines[i].Issues = production.Issues(d.Lines[i], d.Options)
		}
	}
	// All original rows, including deleted/unmatched provider records, remain inspectable.
	rows, e = tx.QueryContext(ctx, `SELECT jsonb_build_object('table',source_table,'id',source_id,'data',data) FROM production.source s JOIN production.import i ON i.snapshot_id=s.snapshot_id WHERE source_table IN('production_status','proposalPrinterOrderNumber') AND (data->>'proposalId')::bigint=$1 ORDER BY source_table,source_id`, c)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var raw json.RawMessage
		if e = rows.Scan(&raw); e != nil {
			break
		}
		d.SourceHistory = append(d.SourceHistory, raw)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	sort.SliceStable(d.Lines, func(i, j int) bool { return d.Lines[i].Key < d.Lines[j].Key })
	refs := []models.ProductionRef{}
	for _, l := range d.Lines {
		if !l.Deleted {
			refs = append(refs, models.ProductionRef{Key: l.Key, Revision: l.Revision, SourceHash: l.SourceHash})
		}
	}
	d.ScopeHash = production.Hash(refs)
	d.ActiveCount = len(refs)
	return d, nil
}
func productionFailure(s string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": s}}
}
func productionSelected(d models.ProductionPage, refs []models.ProductionRef) ([]models.ProductionLine, error) {
	if len(refs) < 1 || len(refs) > 5000 {
		return nil, productionFailure("Choose 1–250 placements.")
	}
	by := map[string]models.ProductionLine{}
	for _, l := range d.Lines {
		by[l.Key] = l
	}
	out := []models.ProductionLine{}
	seen := map[string]bool{}
	for _, ref := range refs {
		l, ok := by[ref.Key]
		if !ok || seen[ref.Key] {
			return nil, services.ErrNotFound
		}
		seen[ref.Key] = true
		if l.Deleted {
			return nil, services.ErrDeleted
		}
		if ref.SourceHash != l.SourceHash || ref.Revision != l.Revision {
			return nil, services.ErrConflict
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}
