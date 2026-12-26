package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/commercial"
	"gohst/app/models"
	"strings"
)

func createCommercialReferences(ctx context.Context, tx *sql.Tx, a models.StaffProfile, after map[string]string, c commercial.Command) error {
	if c.NewProduct != nil {
		var id int64
		if e := tx.QueryRowContext(ctx, `INSERT INTO crm.products(company_id,name,code)VALUES($1,$2,$3)RETURNING id`, commercial.ID(after["clientId"]), c.NewProduct.Name, c.NewProduct.Code).Scan(&id); e != nil {
			return e
		}
		after["productId"] = formatInt(id)
	}
	if c.NewBuyer != nil {
		p := c.NewBuyer
		var id int64
		if e := tx.QueryRowContext(ctx, `INSERT INTO crm.contacts(company_id,source_company_id,first_name,last_name,title,email,office_phone,mobile_phone,home_phone,fax_phone,business_status,is_deleted)VALUES($1,$1,$2,$3,'',$4,$5,'','','',1,false)RETURNING id`, p.CompanyID, p.First, p.Last, p.Email, p.Phone).Scan(&id); e != nil {
			return e
		}
		after["contactId"] = formatInt(id)
		if _, e := tx.ExecContext(ctx, `INSERT INTO crm.audit_events(entity_type,entity_id,revision,action,actor_id,before_state,after_state)SELECT 'contact',id,revision,'created',$2,'{}',to_jsonb(c) FROM crm.contacts c WHERE id=$1`, id, a.ID); e != nil {
			return e
		}
	}
	return nil
}
func applyCommercial(ctx context.Context, tx *sql.Tx, a models.StaffProfile, w commercial.Workspace, after map[string]string, c commercial.Command, flights []commercialFlightChange, g commercialGraph) error {
	if c.Action == "version" {
		return nil
	}
	if e := createCommercialReferences(ctx, tx, a, after, c); e != nil {
		return e
	}
	if c.Action == "stage" {
		proposalMilestones(w.Fields, after)
	}
	var raw, source []byte
	var snap int64
	e := tx.QueryRowContext(ctx, `SELECT e.data,e.snapshot_id,r.data FROM campaign.effective e JOIN legacy.current_snapshot s ON s.snapshot_id=e.snapshot_id LEFT JOIN legacy.records r ON r.snapshot_id=e.snapshot_id AND r.source_table='proposal'AND r.source_id=e.source_id WHERE e.source_id=$1`, w.Campaign.ID).Scan(&raw, &snap, &source)
	if e != nil {
		return e
	}
	patch := map[string]string{}
	for k, v := range after {
		if v != w.Fields[k] {
			patch[k] = v
		}
	}
	data, e := mergeCommercialSource(raw, patch)
	if e != nil {
		return e
	}
	deleted := w.Campaign.RowStatus != 1
	if c.Action == "archive" {
		deleted = true
	}
	if c.Action == "restore" {
		deleted = false
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO campaign.records(campaign_id,source_snapshot_id,source_data,data,reason,is_deleted)VALUES($1,$2,$3,$4,$5,$6)ON CONFLICT(campaign_id)DO UPDATE SET data=excluded.data,reason=excluded.reason,is_deleted=excluded.is_deleted,revision=campaign.records.revision+1`, w.Campaign.ID, snap, nullableJSON(source), string(data), c.Reason, deleted)
	if e != nil {
		return e
	}
	briefPatch := map[string]string{}
	for k, v := range patch {
		if f, ok := commercial.Definition(k); ok && f.Brief {
			briefPatch[k] = v
		}
	}
	if len(briefPatch) > 0 {
		jsonPatch, _ := json.Marshal(briefPatch)
		if _, e = tx.ExecContext(ctx, `WITH old AS(SELECT campaign_id,revision,content FROM campaign.briefs WHERE campaign_id=$1),updated AS(UPDATE campaign.briefs b SET content=b.content||$2::jsonb,revision=b.revision+1,updated_by=$3,updated_at=clock_timestamp() FROM old WHERE b.campaign_id=old.campaign_id AND b.content IS DISTINCT FROM b.content||$2::jsonb RETURNING b.campaign_id,b.revision,old.content before,b.content after)INSERT INTO campaign.brief_audit(campaign_id,revision,actor_id,before_state,after_state)SELECT campaign_id,revision,$3,before,after FROM updated`, w.Campaign.ID, string(jsonPatch), a.ID); e != nil {
			return e
		}
	}
	if c.Markets != nil {
		if _, e = tx.ExecContext(ctx, `INSERT INTO campaign.market_preferences(campaign_id,market_ids)VALUES($1,$2)ON CONFLICT(campaign_id)DO UPDATE SET market_ids=excluded.market_ids,revision=campaign.market_preferences.revision+1 WHERE campaign.market_preferences.market_ids IS DISTINCT FROM excluded.market_ids`, w.Campaign.ID, int64Array(*c.Markets)); e != nil {
			return e
		}
	}
	if c.Audiences != nil {
		audiences, _ := json.Marshal(rawAudience(*c.Audiences))
		if _, e = tx.ExecContext(ctx, `INSERT INTO campaign.audience_preferences(campaign_id,audiences)VALUES($1,$2)ON CONFLICT(campaign_id)DO UPDATE SET audiences=excluded.audiences,revision=campaign.audience_preferences.revision+1 WHERE campaign.audience_preferences.audiences IS DISTINCT FROM excluded.audiences`, w.Campaign.ID, string(audiences)); e != nil {
			return e
		}
	}
	if _, v := patch["dueDate"]; v || patch["clientDueDate"] != "" || hasString(patch, "clientDueDate") {
		if _, e = tx.ExecContext(ctx, `INSERT INTO rfp.campaign_settings(campaign_id,vendor_due,client_due,updated_by)VALUES($1,nullif($2,'')::timestamp,nullif($3,'')::timestamp,$4)ON CONFLICT(campaign_id)DO UPDATE SET vendor_due=excluded.vendor_due,client_due=excluded.client_due,revision=rfp.campaign_settings.revision+1,updated_by=excluded.updated_by,updated_at=clock_timestamp()`, w.Campaign.ID, after["dueDate"], after["clientDueDate"], a.ID); e != nil {
			return e
		}
	}
	if format, ok := patch["agencyBillboardIdDisplayFormat"]; ok && format != "" {
		var rev int64
		if e = tx.QueryRowContext(ctx, `INSERT INTO campaign_pdf.settings(campaign_id,format,revision,actor_id)VALUES($1,$2,1,$3)ON CONFLICT(campaign_id)DO UPDATE SET format=excluded.format,revision=campaign_pdf.settings.revision+1,actor_id=excluded.actor_id RETURNING revision`, w.Campaign.ID, format, a.ID).Scan(&rev); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_pdf.settings_history(campaign_id,actor_id,revision,before_format,after_format)VALUES($1,$2,$3,$4,$5)`, w.Campaign.ID, a.ID, rev, w.Fields["agencyBillboardIdDisplayFormat"], format); e != nil {
			return e
		}
	}
	if len(flights) > 0 {
		payload, _ := json.Marshal(flights)
		var count int64
		e = tx.QueryRowContext(ctx, `WITH src AS(SELECT * FROM jsonb_to_recordset($1)AS x(id bigint,revision bigint,before jsonb,after jsonb)),changed AS(UPDATE flights.records f SET data=src.after,revision=f.revision+1,updated_by=$2,updated_at=clock_timestamp()FROM src WHERE f.id=src.id AND f.campaign_id=$3 AND f.kind='flight'AND f.revision=src.revision RETURNING f.*,src.before),audited AS(INSERT INTO flights.audit(campaign_id,kind,record_id,revision,action,actor_id,before_state,after_state)SELECT campaign_id,kind,id,revision,'billing_type_recalculated',$2,before,data FROM changed RETURNING id)SELECT count(*)FROM audited`, string(payload), a.ID, w.Campaign.ID).Scan(&count)
		if e != nil {
			return e
		}
		if count != int64(len(flights)) {
			return commercialError("A flight changed during review. Reload and preview the billing change again.")
		}
	}
	if after["clientId"] != w.Fields["clientId"] && c.DetachClientLists {
		good := scopedLocations(g, commercial.ID(after["clientId"]))
		for _, l := range g.Locations {
			keep := false
			for _, v := range good {
				if v.ID == l.ID && v.Role == l.Role {
					keep = true
					break
				}
			}
			if !keep {
				if _, e = tx.ExecContext(ctx, `INSERT INTO locations.campaign_links(campaign_id,list_id,role,is_deleted,reason)VALUES($1,$2,$3,true,$4)ON CONFLICT(campaign_id,list_id,role)DO UPDATE SET is_deleted=true,reason=excluded.reason`, w.Campaign.ID, l.ID, l.Role, c.Reason); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
func nullableJSON(v []byte) any {
	if len(v) == 0 {
		return nil
	}
	return string(v)
}
func hasString(v map[string]string, k string) bool { _, ok := v[k]; return ok }
func cloneMediaData(raw json.RawMessage, campaign int64, sourceCampaign, sourceEntry int64, line int, prices bool) (map[string]any, error) {
	v := map[string]any{}
	if e := json.Unmarshal(raw, &v); e != nil {
		return nil, e
	}
	for _, key := range []string{"id", "insertionOrderId", "agencyInsertionOrderId", "insertionOrderBillboardId", "flightDateId", "printerOrderId", "quickbooksInvoiceId", "quickbooksBillId", "dateSent", "dateContracted", "dateToContract", "dateRequested", "onHold", "holdUntilDate", "holdId", "holdReason", "primaryHoldExpiresAt", "reconfirmedAt", "reconfirmationRequestedAt", "isReconfirmed", "proposalPopId", "orderId", "productionOrderId", "privateKey", "token"} {
		delete(v, key)
	}
	v["proposalId"] = campaign
	v["insertionOrderId"] = 0
	v["rowStatus"] = 1
	v["lineNumber"] = line
	v["copySourceCampaignId"] = sourceCampaign
	v["copySourceEntryId"] = sourceEntry
	numeric := []string{"spots", "status", "vendorQuote", "clientRate", "agencyCommission", "agencyPay", "doaProfit", "install", "production", "clientInstallCost", "clientProductionCost"}
	for _, key := range numeric {
		if s, ok := v[key].(string); ok && strings.TrimSpace(s) == "" {
			v[key] = nil
		}
	}
	if !prices {
		for _, key := range []string{"vendorQuote", "clientRate", "agencyCommission", "agencyPay", "doaProfit", "install", "production", "clientInstallCost", "clientProductionCost"} {
			v[key] = "0"
		}
	}
	return v, nil
}
