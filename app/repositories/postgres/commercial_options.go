package postgres

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"gohst/app/commercial"
	"gohst/app/models"
	"gohst/app/services"
	"slices"
	"strings"
	"time"
)

var commercialCatalog = map[string]string{"cancellation": "lu_cancellation_clause", "billing_type": "lu_billingTypes", "billing_time": "lu_billingTimes", "coverage": "lu_coveragetype"}

func splitMetrics(s string) []string {
	out := []string{}
	for _, m := range strings.Split(s, ",") {
		m = strings.TrimSpace(m)
		if m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}
func commercialOptions(ctx context.Context, tx *sql.Tx, w *commercial.Workspace) error {
	w.Options["strength"] = []commercial.Option{{ID: 10, Label: "10% · Cold / early", Active: true}, {ID: 50, Label: "50% · Neutral / qualified", Active: true}, {ID: 75, Label: "75% · Strong / likely", Active: true}, {ID: 90, Label: "90% · Very strong / verbal interest", Active: true}, {ID: 100, Label: "100% · Committed / certain", Active: true}}
	w.Options["stage"] = commercial.StageOptions()
	w.Options["job_stage"] = []commercial.Option{{ID: 0, Label: "Not contracted", Active: true}, {ID: 1, Label: "Open", Active: true}, {ID: 2, Label: "Completed", Active: true}, {ID: 3, Label: "Cancelled", Active: true}}
	w.Options["rating_range"] = []commercial.Option{{ID: 1, Label: "1 week", Active: true}, {ID: 4, Label: "4 weeks", Active: true}}
	w.Options["rating_by"] = []commercial.Option{{ID: 1, Label: "DMA", Active: true}, {ID: 2, Label: "CBSA", Active: true}}
	ids := []int64{}
	for _, f := range commercial.Fields {
		if f.Kind == "reference" {
			ids = append(ids, commercial.ID(w.Fields[f.Key]))
		}
	}
	rows, e := tx.QueryContext(ctx, `SELECT source_table,source_id,coalesce(data->>'content',data->>'title',''),coalesce(data->>'rowStatus','1')='1',0::bigint FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table IN('lu_cancellation_clause','lu_billingTypes','lu_billingTimes','lu_coveragetype')
 UNION ALL SELECT 'company',id,name,business_status=1 AND NOT is_deleted,type_id::bigint FROM crm.companies WHERE id=ANY($1)
 UNION ALL SELECT 'contact',id,concat_ws(' ',first_name,last_name),business_status=1 AND NOT is_deleted,coalesce(company_id,0)FROM crm.contacts WHERE id=ANY($1)
 UNION ALL SELECT 'product',p.id,p.name,(EXISTS(SELECT 1 FROM crm.products n WHERE n.id=p.id AND NOT n.is_deleted)OR EXISTS(SELECT 1 FROM legacy.records raw WHERE raw.snapshot_id=p.snapshot_id AND raw.source_table='products'AND raw.source_id=p.id AND coalesce(raw.data->>'rowStatus','1')='1')),coalesce(p.company_id,0) FROM readmodel.effective_campaign_products p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=ANY($1)
 UNION ALL SELECT 'person',source_id,concat_ws(' ',data->>'firstname',data->>'lastname'),coalesce(data->>'rowStatus','1')='1'AND coalesce(data->>'status','1')='1' AND coalesce(data->>'permissionId','0')IN('1','2','6'),0 FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='users'AND source_id=ANY($1)
 UNION ALL SELECT source_table,source_id,coalesce(data->>'teamName',data->>'content',''),coalesce(data->>'rowStatus','1')='1'AND coalesce(data->>'status','1')='1',coalesce(nullif(data->>'plantId','')::bigint,0) FROM campaign_catalog.source r JOIN campaign_catalog.import s ON s.snapshot_id=r.snapshot_id WHERE source_table IN('team','lu_rfplostreasons')`, pq.Array(ids))
	if e != nil {
		return e
	}
	reverse := map[string]string{}
	for k, t := range commercialCatalog {
		reverse[t] = k
	}
	reverse["team"] = "team"
	reverse["lu_rfplostreasons"] = "lost_reason"
	for rows.Next() {
		var kind string
		var o commercial.Option
		if e = rows.Scan(&kind, &o.ID, &o.Label, &o.Active, &o.OwnerID); e != nil {
			break
		}
		if k := reverse[kind]; k != "" {
			w.Options[k] = append(w.Options[k], o)
		}
		for _, f := range append(append([]commercial.Field{}, commercial.Fields...), commercial.StageFields...) {
			if f.Lookup == "" || commercial.ID(w.Fields[f.Key]) != o.ID {
				continue
			}
			match := false
			switch f.Lookup {
			case "agency", "client", "plant":
				match = kind == "company"
			case "buyer":
				match = kind == "contact"
			case "person":
				match = kind == "person"
			case "product":
				match = kind == "product"
			default:
				match = reverse[kind] == f.Lookup
			}
			if match {
				w.Labels[f.Key] = o.Label
				if f.Kind == "reference" && !slices.ContainsFunc(w.Options[f.Lookup], func(v commercial.Option) bool { return v.ID == o.ID }) {
					w.Options[f.Lookup] = append(w.Options[f.Lookup], o)
				}
			}
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return e
	}
	// Market/audience labels are batched; a 13,000-location list is never loaded.
	rows, e = tx.QueryContext(ctx, `SELECT 'market',id,coalesce(nullif(short_name,''),name),coalesce(row_status,0)=1 FROM readmodel.markets m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id WHERE id=ANY($1) UNION ALL SELECT 'audience',r.source_id,coalesce(r.data->>'title',''),r.data->>'rowStatus'='1' FROM grid_source.source r JOIN grid_source.import s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='geopath_demo_category'AND r.source_id=ANY($2)`, pq.Array(w.Markets), pq.Array(audienceIDs(w.Audiences)))
	if e != nil {
		return e
	}
	for rows.Next() {
		var kind string
		var o commercial.Option
		if e = rows.Scan(&kind, &o.ID, &o.Label, &o.Active); e != nil {
			break
		}
		w.Options[kind] = append(w.Options[kind], o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	return e
}
func audienceIDs(v []commercial.Audience) []int64 {
	ids := []int64{}
	for _, a := range v {
		ids = append(ids, a.ID)
	}
	return ids
}
func (r *Commercials) Options(ctx context.Context, a models.StaffProfile, c int64, kind, q string, owner int64) ([]commercial.Option, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out := []commercial.Option{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "commercial.options")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return out, e
	}
	query := ""
	args := []any{literalSearch(q)}
	switch kind {
	case "agency", "client", "plant":
		types := []int{2}
		if kind == "client" {
			types = []int{1}
		}
		if kind == "plant" {
			types = []int{2, 3}
		}
		args = append(args, pq.Array(types))
		query = `SELECT id,name,true,0::bigint FROM crm.companies WHERE type_id=ANY($2)AND business_status=1 AND NOT is_deleted AND name ILIKE $1 ORDER BY lower(name),id LIMIT 26`
	case "buyer":
		args = append(args, c)
		query = `SELECT ct.id,concat_ws(' ',ct.first_name,ct.last_name),true,coalesce(ct.company_id,0)FROM crm.contacts ct JOIN readmodel.effective_campaigns p ON p.id=$2 JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE ct.business_status=1 AND NOT ct.is_deleted AND ct.company_id IN(p.agency_id,p.client_id)AND concat_ws(' ',ct.first_name,ct.last_name)ILIKE $1 ORDER BY ct.first_name,ct.last_name,ct.id LIMIT 26`
		if owner > 0 {
			args = []any{literalSearch(q), owner}
			query = `SELECT ct.id,concat_ws(' ',ct.first_name,ct.last_name),true,coalesce(ct.company_id,0)FROM crm.contacts ct JOIN crm.companies co ON co.id=ct.company_id AND NOT co.is_deleted WHERE ct.business_status=1 AND NOT ct.is_deleted AND ct.company_id=$2 AND concat_ws(' ',ct.first_name,ct.last_name)ILIKE $1 ORDER BY ct.first_name,ct.last_name,ct.id LIMIT 26`
		}
	case "product":
		args = append(args, owner)
		query = `SELECT p.id,p.name,true,coalesce(p.company_id,0)FROM readmodel.effective_campaign_products p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.company_id=$2 AND (EXISTS(SELECT 1 FROM crm.products n WHERE n.id=p.id AND NOT n.is_deleted)OR EXISTS(SELECT 1 FROM legacy.records raw WHERE raw.snapshot_id=p.snapshot_id AND raw.source_table='products'AND raw.source_id=p.id AND coalesce(raw.data->>'rowStatus','1')='1'))AND p.name ILIKE $1 ORDER BY lower(p.name),p.id LIMIT 26`
	case "person":
		query = `SELECT r.source_id,concat_ws(' ',data->>'firstname',data->>'lastname'),true,0::bigint FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table='users'AND coalesce(data->>'rowStatus','1')='1'AND coalesce(data->>'status','1')='1'AND coalesce(data->>'permissionId','0')IN('1','2','6') AND concat_ws(' ',data->>'firstname',data->>'lastname')ILIKE $1 ORDER BY data->>'firstname',source_id LIMIT 26`
	case "market":
		query = `SELECT id,coalesce(nullif(short_name,''),name),true,0::bigint FROM readmodel.markets m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id WHERE row_status=1 AND concat_ws(' ',short_name,name)ILIKE $1 ORDER BY lower(name),id LIMIT 26`
	case "audience":
		query = `SELECT r.source_id,coalesce(data->>'title',''),true,0::bigint FROM grid_source.source r JOIN grid_source.import s ON s.snapshot_id=r.snapshot_id WHERE source_table='geopath_demo_category'AND data->>'rowStatus'='1'AND data->>'title'ILIKE $1 ORDER BY data->>'title',source_id LIMIT 26`
	case "team", "lost_reason":
		table := "team"
		label := "teamName"
		if kind == "lost_reason" {
			table = "lu_rfplostreasons"
			label = "content"
		}
		args = append(args, table)
		query = `SELECT r.source_id,coalesce(data->>'` + label + `',''),true,coalesce(nullif(data->>'plantId','')::bigint,0) FROM campaign_catalog.source r JOIN campaign_catalog.import s ON s.snapshot_id=r.snapshot_id WHERE source_table=$2 AND coalesce(data->>'rowStatus','1')='1'AND coalesce(data->>'status','1')='1'AND data->>'` + label + `'ILIKE $1 ORDER BY 2,1 LIMIT 26`
	default:
		table, ok := commercialCatalog[kind]
		if !ok {
			return out, services.ErrInvalidFilter
		}
		args = append(args, table)
		query = `SELECT r.source_id,coalesce(data->>'content',data->>'title',''),true,0::bigint FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table=$2 AND coalesce(data->>'rowStatus','1')='1'AND coalesce(data->>'content',data->>'title','')ILIKE $1 ORDER BY 2,1 LIMIT 26`
	}
	rows, e := tx.QueryContext(ctx, query, args...)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var o commercial.Option
		if e = rows.Scan(&o.ID, &o.Label, &o.Active, &o.OwnerID); e != nil {
			break
		}
		out = append(out, o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}
