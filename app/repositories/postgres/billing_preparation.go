package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/billingprep"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

type BillingPreparation struct{ db *sql.DB }

func NewBillingPreparation(db *sql.DB) *BillingPreparation { return &BillingPreparation{db} }

const preparationAgencyColumns = `c.id,c.name,coalesce(r.data->>'quickbooksMemoTemplate',''),coalesce(r.data->'quickbooksMemoTemplateColumnsJSON','[]'),coalesce(r.data->>'billingPreference','STANDARD'),c.is_deleted`
const preparationAgencyJoin = ` LEFT JOIN legacy.records r ON r.snapshot_id=c.source_snapshot_id AND r.source_table='company' AND r.source_id=c.legacy_id `

func scanPreparationAgency(row scanner) (billingprep.Agency, error) {
	v := billingprep.Agency{}
	var raw []byte
	e := row.Scan(&v.ID, &v.Name, &v.Template, &raw, &v.BillingPreference, &v.Blocked)
	v.Columns = raw
	return v, e
}
func preparationInputTx(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64) (billingprep.Input, error) {
	out := billingprep.Input{Parents: []billingprep.Agency{}, Catalog: []billingprep.CodeType{}, Codes: []billingprep.SourceCode{}, Cells: []billingprep.NativeCell{}, LegacyAssignments: map[int64]string{}}
	var e error
	out.Billing, e = campaignBillingInputTx(ctx, tx, a, c, 0)
	if e != nil {
		return out, e
	}
	e = tx.QueryRowContext(ctx, `SELECT snapshot_id FROM financial.import`).Scan(&out.SnapshotID)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	var columns []byte
	e = tx.QueryRowContext(ctx, `SELECT mode,template,columns,parent_id,unit_preference,revision FROM financial.preparation_profiles WHERE campaign_id=$1`, c).Scan(&out.Profile.Mode, &out.Profile.Template, &columns, &out.Profile.ParentID, &out.Profile.UnitPreference, &out.Profile.Revision)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	if e == nil {
		if e = json.Unmarshal(columns, &out.Profile.Columns); e != nil {
			return out, e
		}
	}
	out.Agency, e = scanPreparationAgency(tx.QueryRowContext(ctx, `SELECT `+preparationAgencyColumns+` FROM crm.companies c `+preparationAgencyJoin+`WHERE c.id=$1`, out.Billing.Campaign.AgencyID))
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	e = tx.QueryRowContext(ctx, `SELECT coalesce(data->>'quickbooksInvoiceUnitIdPreference','DOA_UNIT_ID') FROM campaign.effective WHERE snapshot_id=$1 AND source_table='proposal' AND source_id=$2`, out.Billing.Source.Snapshots[0], c).Scan(&out.SourcePreference)
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	parentColumns := strings.Replace(preparationAgencyColumns, "c.id,c.name", `coalesce(c.id,-coalesce(rel.parent_source_id,0)),coalesce(c.name,'Unresolved parent #'||coalesce(rel.parent_source_id,0)::text)`, 1)
	parentColumns = strings.Replace(parentColumns, "c.is_deleted", `c.id IS NULL OR coalesce(c.is_deleted,false) OR EXISTS(SELECT 1 FROM financial.relationships back WHERE back.snapshot_id=rel.snapshot_id AND back.child_id=rel.parent_id AND back.parent_id=rel.child_id AND back.row_status=1)`, 1)
	rows, e := tx.QueryContext(ctx, `SELECT DISTINCT `+parentColumns+` FROM financial.relationships rel LEFT JOIN crm.companies c ON c.id=rel.parent_id `+preparationAgencyJoin+`WHERE rel.snapshot_id=$1 AND rel.child_id=$2 AND rel.row_status=1 ORDER BY 1 LIMIT 101`, out.SnapshotID, out.Billing.Campaign.AgencyID)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v, err := scanPreparationAgency(rows)
		if err != nil {
			e = err
			break
		}
		v.Blocked = v.Blocked || v.ID == out.Agency.ID
		out.Parents = append(out.Parents, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Parents) > 100 {
		return out, fmt.Errorf("More than 100 parent relationships need review")
	}
	rows, e = tx.QueryContext(ctx, `SELECT source_id,coalesce(data->>'content',''),coalesce(data->>'rowStatus','')='1' FROM financial.source WHERE snapshot_id=$1 AND source_table='lu_agency_billing_code_type' ORDER BY source_id LIMIT 101`, out.SnapshotID)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v := billingprep.CodeType{}
		if e = rows.Scan(&v.ID, &v.Label, &v.Active); e != nil {
			break
		}
		out.Catalog = append(out.Catalog, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Catalog) > 100 {
		return out, fmt.Errorf("Billing code catalog exceeds 100 entries")
	}
	rows, e = tx.QueryContext(ctx, `SELECT id,legacy_id FROM flights.records WHERE campaign_id=$1 AND kind='assignment' AND NOT is_deleted ORDER BY id`, c)
	if e != nil {
		return out, e
	}
	ids := []string{}
	for rows.Next() {
		var id int64
		var legacy sql.NullInt64
		if e = rows.Scan(&id, &legacy); e != nil {
			break
		}
		if legacy.Valid {
			value := strconv.FormatInt(legacy.Int64, 10)
			out.LegacyAssignments[id] = value
			ids = append(ids, value)
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT source_id,coalesce(data->>'billboardPopId',''),coalesce(data->>'billingDate',''),coalesce(data->>'lineItemType',''),coalesce(data->>'agencyBillingCodeType',''),coalesce(data->>'codeValue',''),coalesce(data->>'rowStatus','')='1' FROM financial.source WHERE snapshot_id=$1 AND source_table='agency_billing_code' AND data->>'billboardPopId'=ANY($2) ORDER BY source_id LIMIT 50001`, out.SnapshotID, pq.Array(ids))
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v := billingprep.SourceCode{}
		var typ string
		if e = rows.Scan(&v.ID, &v.Assignment, &v.Date, &v.Kind, &typ, &v.Value, &v.Active); e != nil {
			break
		}
		v.Type, _ = strconv.ParseInt(typ, 10, 64)
		v.Date = strings.TrimSuffix(v.Date, " 00:00:00")
		out.Codes = append(out.Codes, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Codes) > 50000 {
		return out, fmt.Errorf("More than 50,000 source billing codes match this campaign")
	}
	rows, e = tx.QueryContext(ctx, `SELECT row_key,code_type,value,use_source,is_deleted,revision FROM financial.preparation_cells WHERE campaign_id=$1 ORDER BY row_key,code_type LIMIT 100001`, c)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v := billingprep.NativeCell{}
		if e = rows.Scan(&v.RowKey, &v.Type, &v.Value, &v.Source, &v.Deleted, &v.Revision); e != nil {
			break
		}
		out.Cells = append(out.Cells, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Cells) > 100000 {
		return out, fmt.Errorf("More than 100,000 retained cell overrides; review this campaign before editing")
	}
	return out, nil
}
func (r *BillingPreparation) Input(ctx context.Context, a models.StaffProfile, c int64) (billingprep.Input, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "billing-preparation.Input")
	if e != nil {
		return billingprep.Input{}, e
	}
	defer tx.Rollback()
	return preparationInputTx(ctx, tx, a, c)
}
func (r *BillingPreparation) Command(ctx context.Context, a models.StaffProfile, c int64, cmd billingprep.Command) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "billing-preparation."+cmd.Action)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = financialLock(ctx, tx, c); e != nil {
		return e
	}
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return e
	}
	in, e := preparationInputTx(ctx, tx, a, c)
	if e != nil {
		return e
	}
	report, e := billingprep.Build(in, cmd.Query)
	if e != nil {
		return e
	}
	if report.Fingerprint != cmd.Fingerprint {
		return services.ErrConflict
	}
	if cmd.Action == "profile" {
		p := cmd.Profile
		if p == nil || p.Revision != in.Profile.Revision {
			return services.ErrConflict
		}
		if p.ParentID > 0 && p.Mode == "inherit" && strings.TrimSpace(in.Agency.Template) == "" {
			found := false
			for _, v := range in.Parents {
				if v.ID == p.ParentID && !v.Blocked {
					found = true
				}
			}
			if !found {
				return services.ErrInvalidFilter
			}
		}
		raw, _ := json.Marshal(p.Columns)
		_, e = tx.ExecContext(ctx, `INSERT INTO financial.preparation_profiles(campaign_id,mode,template,columns,parent_id,unit_preference,created_by,updated_by,reason)VALUES($1,$2,$3,$4,$5,$6,$7,$7,$8)ON CONFLICT(campaign_id)DO UPDATE SET mode=excluded.mode,template=excluded.template,columns=excluded.columns,parent_id=excluded.parent_id,unit_preference=excluded.unit_preference,updated_by=$7,reason=$8 WHERE (preparation_profiles.mode,preparation_profiles.template,preparation_profiles.columns,preparation_profiles.parent_id,preparation_profiles.unit_preference) IS DISTINCT FROM (excluded.mode,excluded.template,excluded.columns,excluded.parent_id,excluded.unit_preference)`, c, p.Mode, p.Template, string(raw), p.ParentID, p.UnitPreference, a.ID, cmd.Reason)
		if e != nil {
			return e
		}
		return tx.Commit()
	}
	rowIndex := map[string]billingprep.Row{}
	for _, v := range report.All {
		rowIndex[v.Key] = v
	}
	activeTypes := map[int64]bool{}
	for _, v := range report.Columns {
		activeTypes[v.ID] = v.Active
	}
	edits := cmd.Edits
	if cmd.Action == "copy_below" {
		if !activeTypes[cmd.Type] {
			return services.ErrInvalidFilter
		}
		edits = []billingprep.Edit{}
		anchor := false
		for _, v := range billingprep.Matching(report.All, report.Query) {
			if v.Key == cmd.Anchor {
				anchor = true
				continue
			}
			if !anchor {
				continue
			}
			for _, cell := range v.Cells {
				if cell.Type == cmd.Type && (cmd.Overwrite || strings.TrimSpace(cell.Value) == "" || cell.Conflict) {
					edits = append(edits, billingprep.Edit{RowKey: v.Key, Type: cmd.Type, Value: cmd.Value})
				}
			}
		}
		if !anchor {
			return services.ErrNotFound
		}
	}
	type cell struct {
		RecordKind string `json:"record_kind"`
		RecordID   int64  `json:"record_id"`
		Date       string `json:"billing_date"`
		ChargeType string `json:"charge_type"`
		Row        string `json:"row_key"`
		Type       int64  `json:"code_type"`
		Value      string `json:"value"`
		Source     bool   `json:"use_source"`
		Deleted    bool   `json:"is_deleted"`
	}
	nativeIndex := make(map[string]billingprep.NativeCell, len(in.Cells))
	for _, n := range in.Cells {
		nativeIndex[n.RowKey+":"+strconv.FormatInt(n.Type, 10)] = n
	}
	values := []cell{}
	seen := map[string]bool{}
	for _, v := range edits {
		if _, ok := rowIndex[v.RowKey]; !ok || !activeTypes[v.Type] {
			return services.ErrInvalidFilter
		}
		key := v.RowKey + ":" + strconv.FormatInt(v.Type, 10)
		if seen[key] {
			return services.ErrInvalidFilter
		}
		seen[key] = true
		record := rowIndex[v.RowKey]
		item := cell{Row: v.RowKey, Type: v.Type, Value: strings.TrimSpace(v.Value), RecordKind: record.RecordKind, RecordID: record.AssignmentID, Date: record.Date, ChargeType: record.Kind}
		previous, hasPrevious := nativeIndex[key]
		if v.Action == "source" {
			item.Source = true
			if hasPrevious {
				item.Value = previous.Value
			}
		}
		if v.Action == "restore" {
			if !hasPrevious || !previous.Deleted || previous.Value == "" {
				return services.ErrInvalidFilter
			}
			item.Value = previous.Value
		}
		if item.Value == "" && !item.Source && v.Action != "restore" {
			item.Deleted = true
			if hasPrevious {
				item.Value = previous.Value
			}
		}
		values = append(values, item)
	}
	raw, _ := json.Marshal(values)
	if len(values) > 0 {
		_, e = tx.ExecContext(ctx, `INSERT INTO financial.preparation_cells(campaign_id,row_key,code_type,value,use_source,is_deleted,created_by,updated_by,reason,record_kind,record_id,billing_date,charge_type)SELECT $1,x.row_key,x.code_type,x.value,x.use_source,x.is_deleted,$2,$2,$3,x.record_kind,x.record_id,x.billing_date,x.charge_type FROM jsonb_to_recordset($4) AS x(row_key text,code_type bigint,value text,use_source boolean,is_deleted boolean,record_kind text,record_id bigint,billing_date date,charge_type text) ON CONFLICT(campaign_id,row_key,code_type)DO UPDATE SET value=excluded.value,use_source=excluded.use_source,is_deleted=excluded.is_deleted,updated_by=$2,reason=$3,record_kind=excluded.record_kind,record_id=excluded.record_id,billing_date=excluded.billing_date,charge_type=excluded.charge_type WHERE(preparation_cells.value,preparation_cells.use_source,preparation_cells.is_deleted,preparation_cells.record_kind,preparation_cells.record_id,preparation_cells.billing_date,preparation_cells.charge_type)IS DISTINCT FROM(excluded.value,excluded.use_source,excluded.is_deleted,excluded.record_kind,excluded.record_id,excluded.billing_date,excluded.charge_type)`, c, a.ID, cmd.Reason, string(raw))
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (r *BillingPreparation) Source(ctx context.Context, a models.StaffProfile, c, id int64) ([]byte, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "billing-preparation.Source")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return nil, e
	}
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT s.data FROM financial.source s JOIN financial.import i ON i.snapshot_id=s.snapshot_id WHERE s.source_table='agency_billing_code' AND s.source_id=$2 AND EXISTS(SELECT 1 FROM flights.records f WHERE f.campaign_id=$1 AND f.kind='assignment' AND f.legacy_id::text=s.data->>'billboardPopId')`, c, id).Scan(&raw)
	return raw, e
}
