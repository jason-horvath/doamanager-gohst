package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/contracts"
	"gohst/app/grid"
	"gohst/app/models"
	"gohst/app/services"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

func gridNumber(s string, places int, multiple int64) string {
	n, e := contracts.Decimal(s)
	if e != nil {
		return ""
	}
	n.Mul(n, big.NewRat(multiple, 1))
	v := n.FloatString(places)
	if places > 0 {
		v = strings.TrimRight(strings.TrimRight(v, "0"), ".")
	}
	return v
}
func gridDemoColumns(ctx context.Context, tx *sql.Tx, c int64, s *grid.Sheet) error {
	rows, e := tx.QueryContext(ctx, `SELECT pt.demoid,coalesce(nullif(d.title,''),'Demo '||pt.demoid::text) FROM grid_source.proposal_tab pt LEFT JOIN grid_source.geopath_demo_category d ON d.id=pt.demoid WHERE pt.proposalid=$1 AND pt.demoid>0 GROUP BY pt.demoid,d.title,d.parentid,d.id ORDER BY d.parentid,d.id`, c)
	if e != nil {
		return e
	}
	type demo struct {
		id    int64
		title string
	}
	demos := []demo{}
	for rows.Next() {
		var d demo
		if e = rows.Scan(&d.id, &d.title); e != nil {
			rows.Close()
			return e
		}
		demos = append(demos, d)
	}
	e = rows.Err()
	rows.Close()
	if e != nil || len(demos) == 0 {
		return e
	}
	idx := map[string]int{}
	for i, h := range s.Headers {
		idx[h] = i
	}
	get := func(row []string, h string) string {
		if i, ok := idx[h]; ok && i < len(row) {
			return row[i]
		}
		return ""
	}
	ids := []int64{}
	for _, r := range s.Rows {
		id, _ := strconv.ParseInt(get(r, "Billboard ID"), 10, 64)
		ids = append(ids, id)
	}
	demoIDs := []int64{}
	for _, d := range demos {
		demoIDs = append(demoIDs, d.id)
	}
	values, e := tx.QueryContext(ctx, `SELECT DISTINCT ON(b.billboardid,b.demoid) b.billboardid,b.demoid,b.total::text,b.reach::text,b.reachper::text,b.frequency::text,b.trpper::text,b.geoindex::text FROM grid_source.billboard_tab_data b CROSS JOIN grid_source.proposal p WHERE p.id=$1 AND b.billboardid=ANY($2) AND b.demoid=ANY($3) AND b.rowstatus=1 AND (coalesce(p.geopathratingsby,0)=0 OR b.geopathratingsby=p.geopathratingsby) AND (coalesce(p.geopathrange,0)=0 OR b.geopathrange=p.geopathrange) ORDER BY b.billboardid,b.demoid,b.id DESC`, c, pq.Array(ids), pq.Array(demoIDs))
	if e != nil {
		return e
	}
	lookup := map[string][]string{}
	for values.Next() {
		var bid, did int64
		v := make([]sql.NullString, 6)
		if e = values.Scan(&bid, &did, &v[0], &v[1], &v[2], &v[3], &v[4], &v[5]); e != nil {
			values.Close()
			return e
		}
		out := []string{}
		for _, n := range v {
			out = append(out, n.String)
		}
		lookup[fmt.Sprint(bid, ":", did)] = out
	}
	e = values.Err()
	values.Close()
	if e != nil {
		return e
	}
	used := map[string]bool{}
	fallback := map[int64]string{1: "TAB/Geopath Impressions", 133: "TAB 18-34", 147: "TAB 18-49", 163: "TAB 25-49"}
	for _, d := range demos {
		for _, suffix := range []string{"Impressions", "4-Week Impressions", "Reach", "Reach Percent", "Frequency", "TRP", "Index"} {
			h := "Geopath " + strings.TrimSpace(d.title) + " " + suffix
			base := h
			for n := 2; used[h]; n++ {
				h = fmt.Sprintf("%s %d", base, n)
			}
			used[h] = true
			s.Headers = append(s.Headers, h)
		}
		for i, row := range s.Rows {
			key := get(row, "Billboard ID") + ":" + strconv.FormatInt(d.id, 10)
			v, exists := lookup[key]
			if !exists {
				v = make([]string, 6)
				v[0] = get(row, fallback[d.id])
			}
			total := gridNumber(v[0], 0, 1)
			s.Rows[i] = append(s.Rows[i], total, gridNumber(total, 0, 4), gridNumber(v[1], 0, 1), gridNumber(v[2], 4, 1), gridNumber(v[3], 4, 1), gridNumber(v[4], 4, 1), gridNumber(v[5], 4, 1))
		}
	}
	for _, row := range s.Rows {
		first := demos[0].id
		if i, ok := idx["Selected Demo Impressions"]; ok && row[i] == "" {
			row[i] = gridNumber(get(row, fallback[first]), 0, 1)
		}
		if i, ok := idx["Selected Demo 4-Week Impressions"]; ok && row[i] == "" {
			row[i] = gridNumber(get(row, "Selected Demo Impressions"), 0, 4)
		}
		if i, ok := idx["4-Week Impressions"]; ok && row[i] == "" {
			for _, h := range []string{"Selected Demo 4-Week Impressions", "Geopath 18+ 4-Week Impressions", "4-Week Non-Geopath Impressions"} {
				if v := get(row, h); v != "" {
					row[i] = v
					break
				}
			}
		}
	}
	return nil
}
func gridLayoutDefinition(ctx context.Context, tx *sql.Tx, c int64) ([]grid.LayoutField, int64, error) {
	var raw []byte
	var rev int64
	native := tx.QueryRowContext(ctx, `SELECT fields,revision FROM grid.layouts WHERE campaign_id=$1`, c).Scan(&raw, &rev)
	if native == nil {
		var fields []grid.LayoutField
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, 0, err
		}
		return fields, rev, nil
	}
	if native != sql.ErrNoRows {
		return nil, 0, native
	}
	// Read the current layout, then the same contact / agency fallback as staff PHP.
	// Unlike PHP, browsing never creates a default proposal_spreadsheet row.
	e := tx.QueryRowContext(ctx, `WITH candidates AS (SELECT r.data,r.source_id,case when (r.data->>'proposalId')::bigint=$1 then 0 when p.contact_id=current.contact_id AND current.contact_id>0 then 1 when p.agency_id=current.agency_id AND current.agency_id>0 then 2 else 3 end priority FROM grid_source.source r JOIN grid_source.import i ON i.snapshot_id=r.snapshot_id LEFT JOIN readmodel.effective_campaigns p ON p.id=(r.data->>'proposalId')::bigint CROSS JOIN readmodel.effective_campaigns current JOIN legacy.current_snapshot snap ON snap.snapshot_id=current.snapshot_id WHERE (p.snapshot_id IS NULL OR p.snapshot_id=snap.snapshot_id) AND current.id=$1 AND r.source_table='proposal_spreadsheet' AND (r.data->>'rowStatus')::int=1 AND ((r.data->>'proposalId')::bigint=$1 OR p.contact_id=current.contact_id AND current.contact_id>0 OR p.agency_id=current.agency_id AND current.agency_id>0)) SELECT data FROM candidates ORDER BY priority,(data->>'proposalId')::bigint DESC,source_id LIMIT 1`, c).Scan(&raw)
	if e == sql.ErrNoRows {
		return nil, 0, sql.ErrNoRows
	}
	if e != nil {
		return nil, 0, e
	}
	layout := map[string]json.RawMessage{}
	if e = json.Unmarshal(raw, &layout); e != nil {
		return nil, 0, e
	}
	defs, e := gridSourceRecords(ctx, tx, "lu_spreadsheet_order")
	if e != nil {
		return nil, 0, e
	}
	customs, e := gridSourceRecords(ctx, tx, "proposalCustomFields")
	if e != nil {
		return nil, 0, e
	}
	names := map[string]string{}
	for _, n := range customs {
		if gridText(n["proposalId"]) == strconv.FormatInt(c, 10) {
			names[gridText(n["fieldName"])] = gridText(n["customName"])
		}
	}
	fields := []grid.LayoutField{}
	used := map[string]bool{}
	for _, d := range defs {
		if gridText(d["rowStatus"]) != "1" || gridText(d["spreadsheetType"]) != "1" {
			continue
		}
		k := gridText(d["content"])
		order, _ := strconv.ParseFloat(gridText(layout[k]), 64)
		if order <= 0 {
			continue
		}
		label := names[k]
		if label == "" {
			label = gridText(d["display"])
		}
		label = strings.ReplaceAll(label, "<br>", " - ")
		fields = append(fields, grid.LayoutField{Key: k, Label: label, Order: order})
		used[k] = true
	}
	sort.SliceStable(fields, func(i, j int) bool { return fields[i].Order < fields[j].Order })
	if len(fields) == 0 {
		return nil, 0, sql.ErrNoRows
	}
	return fields, 0, nil
}
func gridLayout(ctx context.Context, tx *sql.Tx, c int64, s grid.Sheet) (grid.Sheet, error) {
	fields, _, e := gridLayoutDefinition(ctx, tx, c)
	if e != nil && e != sql.ErrNoRows {
		return s, e
	}
	if len(fields) == 0 {
		return s, mediaProblem("Select and save Campaign Fields before capturing the campaign spreadsheet.")
	}
	used := map[string]bool{}
	for _, f := range fields {
		used[f.Key] = true
	}
	for _, f := range []grid.LayoutField{{Key: "cycleType", Label: "Cycle Type"}, {Key: "periods", Label: "Periods"}, {Key: "clientRateCard", Label: "Client Rate Card"}, {Key: "totalNetMediaCost", Label: "Total Net Media Cost"}, {Key: "agencyFee", Label: "Agency Fee"}, {Key: "otherFees", Label: "Tax"}, {Key: "totalNetCampaignCost", Label: "Total Program Cost"}, {Key: "orionEligible", Label: "Orion Eligible (Y/N)"}, {Key: "shipTo", Label: "Shipping Address"}} {
		if !used[f.Key] {
			fields = append(fields, f)
		}
	}
	if e = gridProximity(ctx, tx, c, &s, fields); e != nil {
		return s, e
	}
	idx := map[string]int{}
	for i, h := range s.Headers {
		idx[h] = i
	}
	out := grid.Sheet{Name: s.Name, HeaderRow: 1}
	labels := map[string]int{}
	for _, f := range fields {
		h := strings.TrimSpace(f.Label)
		if h == "" {
			h = f.Key
		}
		labels[h]++
		if labels[h] > 1 {
			h += " (" + f.Key + ")"
		}
		out.Headers = append(out.Headers, h)
	}
	for _, row := range s.Rows {
		v := []string{}
		for _, f := range fields {
			val := ""
			if i, ok := idx[grid.LayoutFields[f.Key]]; ok {
				val = row[i]
			}
			if f.Key == "dec7" || f.Key == "dec28" {
				if i, ok := idx["DEC"]; ok {
					m := int64(7)
					if f.Key == "dec28" {
						m = 28
					}
					val = gridNumber(row[i], 8, m)
				}
			}
			v = append(v, val)
		}
		out.Rows = append(out.Rows, v)
	}
	out.Count = len(out.Rows)
	return out, nil
}

func (r *CampaignGrid) SaveLayout(ctx context.Context, a models.StaffProfile, c, revision int64, key string, fields []grid.LayoutField) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_grid_layout.go.SaveLayout")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	p, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return e
	}
	if p.RowStatus != 1 {
		return services.ErrDeleted
	}
	fingerprint := mediaHash(struct {
		Revision int64
		Fields   []grid.LayoutField
	}{revision, fields})
	var previous string
	e = tx.QueryRowContext(ctx, `SELECT fingerprint FROM grid.layout_events WHERE campaign_id=$1 AND actor_id=$2 AND request_key=$3`, c, a.ID, key).Scan(&previous)
	if e == nil {
		if previous != fingerprint {
			return services.ErrConflict
		}
		return tx.Commit()
	}
	if e != sql.ErrNoRows {
		return e
	}
	var rev int64
	var before []byte
	e = tx.QueryRowContext(ctx, `SELECT revision,fields FROM grid.layouts WHERE campaign_id=$1 FOR UPDATE`, c).Scan(&rev, &before)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if rev != revision {
		return services.ErrConflict
	}
	if before == nil {
		old, _, err := gridLayoutDefinition(ctx, tx, c)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		before = []byte(imageJSON(old))
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.layouts(campaign_id,fields,updated_by) VALUES($1,$2,$3) ON CONFLICT(campaign_id) DO UPDATE SET fields=excluded.fields,revision=grid.layouts.revision+1,updated_by=excluded.updated_by,updated_at=clock_timestamp()`, c, imageJSON(fields), a.ID); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO grid.layout_events(campaign_id,actor_id,request_key,fingerprint,before_state,after_state) VALUES($1,$2,$3,$4,$5,$6)`, c, a.ID, key, fingerprint, before, imageJSON(fields)); e != nil {
		return e
	}
	return tx.Commit()
}
func gridLayoutCatalog(ctx context.Context, tx *sql.Tx) ([]grid.LayoutField, error) {
	defs, e := gridSourceRecords(ctx, tx, "lu_spreadsheet_order")
	if e != nil {
		return nil, e
	}
	out := []grid.LayoutField{}
	seen := map[string]bool{}
	for _, d := range defs {
		if gridText(d["rowStatus"]) != "1" || gridText(d["spreadsheetType"]) != "1" {
			continue
		}
		k := gridText(d["content"])
		if seen[k] {
			continue
		}
		seen[k] = true
		label := strings.ReplaceAll(gridText(d["display"]), "<br>", " - ")
		out = append(out, grid.LayoutField{Key: k, Label: label})
	}
	return out, nil
}
