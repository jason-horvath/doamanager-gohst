package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/commercial"
	"gohst/app/services"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// References are checked in the write transaction. Retaining a broken source reference
// is allowed; selecting a new one or changing its owning company requires a
// verified active relationship.
func validateCommercialReferences(ctx context.Context, tx *sql.Tx, w commercial.Workspace, after map[string]string, c commercial.Command) error {
	companyIDs := []int64{commercial.ID(after["agencyId"]), commercial.ID(after["clientId"]), commercial.ID(after["plantId"])}
	rows, e := tx.QueryContext(ctx, `SELECT id,type_id,business_status=1 AND NOT is_deleted FROM crm.companies WHERE id=ANY($1)FOR SHARE`, pq.Array(companyIDs))
	if e != nil {
		return e
	}
	types := map[int64]int{}
	active := map[int64]bool{}
	for rows.Next() {
		var id int64
		var typ int
		var ok bool
		if e = rows.Scan(&id, &typ, &ok); e != nil {
			break
		}
		types[id] = typ
		active[id] = ok
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return e
	}
	bad := map[string]string{}
	for _, key := range []string{"agencyId", "clientId", "plantId"} {
		id := commercial.ID(after[key])
		if id <= 0 {
			continue
		}
		changed := after[key] != w.Fields[key] || c.Action == "duplicate" || c.Action == "stage" && after["status"] == "2" && w.Fields["status"] != "2"
		expected := types[id] == 2
		if key == "clientId" {
			expected = types[id] == 1
		}
		if key == "plantId" {
			expected = types[id] == 2 || types[id] == 3
		}
		if changed && (!active[id] || !expected) {
			bad[key] = "Choose an active company of the matching type."
		}
	}
	changedOwner := after["clientId"] != w.Fields["clientId"] || after["agencyId"] != w.Fields["agencyId"] || c.Action == "duplicate" || c.Action == "stage" && after["status"] == "2" && w.Fields["status"] != "2"
	buyer := commercial.ID(after["contactId"])
	product := commercial.ID(after["productId"])
	if c.NewBuyer == nil && buyer > 0 && (changedOwner || after["contactId"] != w.Fields["contactId"]) {
		var ok bool
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.contacts WHERE id=$1 AND company_id IN($2,$3)AND business_status=1 AND NOT is_deleted)`, buyer, commercial.ID(after["agencyId"]), commercial.ID(after["clientId"])).Scan(&ok)
		if e != nil {
			return e
		}
		if !ok {
			bad["contactId"] = "Choose a buyer belonging to the selected agency or advertiser, or clear the buyer."
		}
	}
	if c.NewProduct == nil && product > 0 && (after["clientId"] != w.Fields["clientId"] || after["productId"] != w.Fields["productId"] || c.Action == "duplicate" || c.Action == "stage" && after["status"] == "2" && w.Fields["status"] != "2") {
		var ok bool
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM readmodel.effective_campaign_products p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=$1 AND p.company_id=$2 AND(EXISTS(SELECT 1 FROM crm.products n WHERE n.id=p.id AND NOT n.is_deleted)OR EXISTS(SELECT 1 FROM legacy.records r WHERE r.snapshot_id=p.snapshot_id AND r.source_table='products'AND r.source_id=p.id AND coalesce(r.data->>'rowStatus','1')='1')))`, product, commercial.ID(after["clientId"])).Scan(&ok)
		if e != nil {
			return e
		}
		if !ok {
			bad["productId"] = "Choose a product owned by the advertiser, or clear it."
		}
	}
	if c.NewProduct != nil {
		var exists bool
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.products WHERE company_id=$1 AND lower(code)=lower($2)AND NOT is_deleted UNION ALL SELECT 1 FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='products'AND (r.data->>'companyId')::bigint=$1 AND lower(r.data->>'productCode')=lower($2)AND coalesce(r.data->>'rowStatus','1')='1')`, commercial.ID(after["clientId"]), c.NewProduct.Code).Scan(&exists)
		if e != nil {
			return e
		}
		if exists {
			bad["new_product"] = "That product code already exists for the advertiser. Select the existing product or use a distinct code."
		}
	}
	if c.NewProduct != nil && !active[commercial.ID(after["clientId"])] {
		bad["new_product"] = "Select an active advertiser before creating a product."
	}
	if c.NewBuyer != nil {
		co := c.NewBuyer.CompanyID
		if co != commercial.ID(after["agencyId"]) && co != commercial.ID(after["clientId"]) || !active[co] {
			bad["new_buyer"] = "Create this buyer under an active selected agency or advertiser."
		}
	}
	for _, f := range append(append([]commercial.Field{}, commercial.Fields...), commercial.StageFields...) {
		if f.Lookup == "" || slices.Contains([]string{"agency", "client", "plant", "product", "buyer", "stage", "job_stage", "rating_by", "rating_range", "board_id", "strength"}, f.Lookup) {
			continue
		}
		v := after[f.Key]
		if v == w.Fields[f.Key] && c.Action != "duplicate" {
			continue
		}
		id := commercial.ID(v)
		if id <= 0 {
			continue
		}
		// Selected reference rows are added to the source state for preview via one
		// bounded, policy-filtered lookup, with exact ID validation below.
		var ok bool
		switch f.Lookup {
		case "person":
			e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='users'AND source_id=$1 AND coalesce(data->>'rowStatus','1')='1'AND coalesce(data->>'status','1')='1'AND coalesce(data->>'permissionId','0')IN('1','2','6'))`, id).Scan(&ok)
		case "team", "lost_reason":
			table := "team"
			if f.Lookup == "lost_reason" {
				table = "lu_rfplostreasons"
			}
			e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_catalog.source r JOIN campaign_catalog.import s ON s.snapshot_id=r.snapshot_id WHERE source_table=$1 AND source_id=$2 AND coalesce(data->>'rowStatus','1')='1'AND coalesce(data->>'status','1')='1')`, table, id).Scan(&ok)
		default:
			table := commercialCatalog[f.Lookup]
			e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table=$1 AND source_id=$2 AND coalesce(data->>'rowStatus','1')='1')`, table, id).Scan(&ok)
		}
		if e != nil {
			return e
		}
		if !ok {
			bad[f.Key] = "Choose an active catalog entry; an unresolved source value can only be retained or cleared."
		}
	}
	if commercial.ID(after["teamId"]) > 0 && (after["teamId"] != w.Fields["teamId"] || after["userId"] != w.Fields["userId"] || after["plantId"] != w.Fields["plantId"] || c.Action == "duplicate") {
		var ok bool
		e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_catalog.source t JOIN campaign_catalog.import s ON s.snapshot_id=t.snapshot_id JOIN campaign_catalog.source m ON m.snapshot_id=t.snapshot_id AND m.source_table='team_member'AND(m.data->>'teamId')::bigint=t.source_id WHERE t.source_table='team'AND t.source_id=$1 AND coalesce((t.data->>'plantId')::bigint,0) IN(0,$2)AND(m.data->>'userId')::bigint=$3)`, commercial.ID(after["teamId"]), commercial.ID(after["plantId"]), commercial.ID(after["userId"])).Scan(&ok)
		if e != nil {
			return e
		}
		if !ok {
			bad["teamId"] = "The sales lead must belong to this team and its business unit."
		}
	}
	if c.Markets != nil {
		rows, e = tx.QueryContext(ctx, `SELECT m.id FROM readmodel.markets m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id WHERE m.row_status=1 AND m.id=ANY($1)`, pq.Array(*c.Markets))
		if e != nil {
			return e
		}
		valid := map[int64]bool{}
		for rows.Next() {
			var id int64
			if e = rows.Scan(&id); e != nil {
				break
			}
			valid[id] = true
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return e
		}
		for _, id := range *c.Markets {
			if !valid[id] && !slices.Contains(w.Markets, id) {
				bad["markets"] = "Only active markets may be newly selected."
			}
		}
	}
	if c.Audiences != nil {
		rows, e = tx.QueryContext(ctx, `SELECT r.source_id FROM grid_source.source r JOIN grid_source.import s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='geopath_demo_category'AND r.data->>'rowStatus'='1'AND r.source_id=ANY($1)`, pq.Array(audienceIDs(*c.Audiences)))
		if e != nil {
			return e
		}
		valid := map[int64]bool{}
		for rows.Next() {
			var id int64
			if e = rows.Scan(&id); e != nil {
				break
			}
			valid[id] = true
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return e
		}
		for _, a := range *c.Audiences {
			if !valid[a.ID] && !slices.Contains(audienceIDs(w.Audiences), a.ID) {
				bad["audiences"] = "Only active audiences may be newly selected."
			}
		}
	}
	if len(bad) > 0 {
		return &commercial.Invalid{Fields: bad}
	}
	return nil
}

type commercialFlightChange struct {
	ID       int64           `json:"id"`
	Revision int64           `json:"revision"`
	Before   json.RawMessage `json:"before"`
	After    json.RawMessage `json:"after"`
}

func commercialPeriods(ctx context.Context, tx *sql.Tx, campaign int64, billing int, policy string) ([]commercialFlightChange, error) {
	changes := []commercialFlightChange{}
	if policy == "preserve" {
		return changes, nil
	}
	rows, e := tx.QueryContext(ctx, `SELECT id,revision,data FROM flights.records WHERE campaign_id=$1 AND kind='flight'AND NOT is_deleted ORDER BY id LIMIT 20001`, campaign)
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		var f commercialFlightChange
		if e = rows.Scan(&f.ID, &f.Revision, &f.Before); e != nil {
			break
		}
		v := contractValues(f.Before)
		periods, err := services.FlightPeriods(v["startDate"], v["endDate"], billing)
		if err != nil {
			e = &commercial.Invalid{Fields: map[string]string{"billingTypeId": "A current flight has invalid dates. Fix the flight or explicitly preserve custom periods."}}
			break
		}
		old, ok := new(big.Rat).SetString(v["periods"])
		next, _ := new(big.Rat).SetString(periods)
		if ok && old.Cmp(next) == 0 {
			continue
		}
		var data map[string]any
		if e = json.Unmarshal(f.Before, &data); e != nil {
			break
		}
		data["periods"] = periods
		f.After, e = json.Marshal(data)
		if e != nil {
			break
		}
		changes = append(changes, f)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return nil, e
	}
	if len(changes) > 20000 {
		return nil, commercialError("The campaign has too many flight rows for one interactive recalculation.")
	}
	return changes, nil
}
func mergeCommercialSource(raw []byte, fields map[string]string) ([]byte, error) {
	var data map[string]any
	if e := json.Unmarshal(raw, &data); e != nil {
		return nil, e
	}
	for key, v := range fields {
		data[key] = v
	}
	return json.Marshal(data)
}
func rawAudience(a []commercial.Audience) []map[string]any {
	v := []map[string]any{}
	for _, d := range a {
		v = append(v, map[string]any{"demoId": d.ID, "values": strings.Join(d.Metrics, ","), "sex": d.Sex})
	}
	return v
}
func orderedMarkets(g commercialGraph) []int64 {
	v := []int64{}
	seen := make(map[int64]bool, len(g.Markets))
	for _, m := range g.Markets {
		if m.ID > 0 && !seen[m.ID] {
			seen[m.ID] = true
			v = append(v, m.ID)
		}
	}
	return v
}
func formatInt(n int64) string { return strconv.FormatInt(n, 10) }
