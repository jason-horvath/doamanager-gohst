package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/commercial"
	"gohst/app/contracts"
	"gohst/app/models"
	"time"
)

func int64Array(v []int64) pq.Int64Array {
	if v == nil {
		return pq.Int64Array{}
	}
	return pq.Int64Array(v)
}
func duplicateImpact(ctx context.Context, tx *sql.Tx, g commercialGraph, c commercial.Command, impact *commercial.Impact) error {
	var complete, locationsReady, gridReady, exclusionsReady bool
	if e := tx.QueryRowContext(ctx, `SELECT coalesce((s.metadata->>'version')::int>=5,false),EXISTS(SELECT 1 FROM rfp_coverage.import),EXISTS(SELECT 1 FROM grid_source.import),EXISTS(SELECT 1 FROM planner.source_import)FROM legacy.snapshots s JOIN legacy.current_snapshot c ON c.snapshot_id=s.id`).Scan(&complete, &locationsReady, &gridReady, &exclusionsReady); e != nil {
		return e
	}
	if !complete || c.Copy.Locations && (!locationsReady || !exclusionsReady) || (c.Copy.Audiences || c.Copy.Layout) && !gridReady {
		return commercialError("Import the complete selected source streams before copying. Missing captures must not be interpreted as empty planning data.")
	}
	kept := copyableMedia(g, c)
	ids := map[int64]bool{}
	currentParents := make(map[int64]bool, len(g.Media))
	for _, m := range g.Media {
		if contractValues(m.Data)["rowStatus"] == "1" {
			currentParents[m.ID] = true
		}
	}
	impact.Counts.Media = 0
	impact.Counts.Removed = 0
	for _, m := range kept {
		ids[m.ID] = true
		if contractValues(m.Data)["status"] == "1" {
			impact.Counts.Media++
		} else {
			impact.Counts.Removed++
		}
	}
	if len(kept) > 0 {
		units := []int64{}
		for _, m := range kept {
			units = append(units, m.UnitID)
		}
		var missing int64
		if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM unnest($1::bigint[])u LEFT JOIN readmodel.inventory b ON b.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)AND b.id=u WHERE b.id IS NULL OR b.row_status<>1 OR b.status<>1`, int64Array(units)).Scan(&missing); e != nil {
			return e
		}
		if missing > 0 {
			impact.Warnings = append(impact.Warnings, fmt.Sprintf("%d copied planning rows refer to missing/inactive inventory; retain their references and review inventory before commitment.", missing))
		}
	}
	details := int64(0)
	if c.Copy.Media {
		for _, d := range g.Details {
			if ids[d.MediaID] {
				details++
			} else if !currentParents[d.MediaID] {
				impact.InvalidDetails++
			}
		}
	}
	impact.Counts.Details = details
	if impact.InvalidDetails > 0 && !c.Copy.SkipOrphanDetails {
		return &commercial.Invalid{Fields: map[string]string{"skip_orphan_details": "Some source rate-detail rows have missing or deleted parent selections. Explicitly omit orphaned details or correct the source before copying."}}
	}
	if impact.InvalidDetails > 0 {
		impact.Warnings = append(impact.Warnings, "Orphaned rate-detail rows are omitted; their original evidence remains in the source proposal/version.")
	}
	if !c.Copy.Formats {
		impact.Counts.Formats = 0
	}
	if !c.Copy.Markets {
		impact.Counts.Markets = 0
	}
	if !c.Copy.Locations {
		impact.Counts.Locations = 0
	}
	if !c.Copy.Exclusions {
		impact.Counts.Exclusions = 0
	}
	if !c.Copy.Audiences {
		impact.Counts.Audiences = 0
	}
	if !c.Copy.Layout {
		impact.Counts.Layout = 0
	}
	if !c.Copy.Contacts {
		impact.Counts.Contacts = 0
	}
	if c.Copy.Contacts {
		ids := []int64{}
		for _, ct := range g.Contacts {
			ids = append(ids, ct.ID)
		}
		var count int64
		if e := tx.QueryRowContext(ctx, `SELECT count(*)FROM crm.contacts ct JOIN crm.companies co ON co.id=ct.company_id WHERE ct.id=ANY($1)AND ct.business_status=1 AND NOT ct.is_deleted AND co.business_status=1 AND NOT co.is_deleted`, pq.Array(ids)).Scan(&count); e != nil {
			return e
		}
		if count < int64(len(g.Contacts)) {
			impact.Warnings = append(impact.Warnings, "Inactive, deleted or unresolved contact roles are omitted from the new proposal.")
		}
		impact.Counts.Contacts = count
	}
	if c.Copy.Media && len(g.Media) > 20000 || len(g.Details) > 50000 {
		return commercialError("This source exceeds the interactive copy limit (20,000 selections / 50,000 details); nothing was truncated or copied.")
	}
	return nil
}
func duplicateCommercial(ctx context.Context, tx *sql.Tx, a models.StaffProfile, w commercial.Workspace, after map[string]string, g commercialGraph, c commercial.Command) (commercial.Result, error) {
	result := commercial.Result{}
	if e := createCommercialReferences(ctx, tx, a, after, c); e != nil {
		return result, e
	}
	var id int64
	if e := tx.QueryRowContext(ctx, `SELECT nextval('campaign.native_id')`).Scan(&id); e != nil {
		return result, e
	}
	after["id"] = formatInt(id)
	after["dateCreated"] = time.Now().UTC().Format("2006-01-02 15:04:05")
	after["dateToOpen"] = contracts.BusinessDate(time.Now())
	after["dateToContract"] = ""
	data := map[string]string{}
	for _, key := range commercial.ReadableKeys() {
		data[key] = after[key]
	}
	data["id"] = formatInt(id)
	data["printerOrderId"] = "0"
	// Configuration needed by existing output adapters is a preference, not an
	// issuance identifier. Native captures still begin with no provider objects.
	data["quickbooksInvoiceUnitIdPreference"] = w.Fields["quickbooksInvoiceUnitIdPreference"]
	if data["quickbooksInvoiceUnitIdPreference"] == "" {
		data["quickbooksInvoiceUnitIdPreference"] = "DOA_UNIT_ID"
	}
	header, _ := json.Marshal(data)
	brief := map[string]any{}
	if len(g.Brief) > 0 {
		if e := json.Unmarshal(g.Brief, &brief); e != nil {
			return result, e
		}
	}
	brief["lostReason"] = ""
	for _, f := range commercial.Fields {
		if f.Brief {
			brief[f.Key] = after[f.Key]
		}
	}
	briefJSON, _ := json.Marshal(brief)
	var snap int64
	if e := tx.QueryRowContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&snap); e != nil {
		return result, e
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content,updated_by,updated_at)VALUES($1,$2,'{}',$3,$4,clock_timestamp())`, id, snap, string(briefJSON), a.ID); e != nil {
		return result, e
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO campaign.records(campaign_id,data,duplicated_from,reason)VALUES($1,$2,$3,$4)`, id, string(header), w.Campaign.ID, c.Reason); e != nil {
		return result, e
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO campaign.counters(campaign_id,number)VALUES($1,1)`, id); e != nil {
		return result, e
	}
	formats := []int64{}
	if c.Copy.Formats {
		formats = g.Formats
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO campaign.format_preferences(campaign_id,format_ids,reason)VALUES($1,$2,$3)`, id, int64Array(formats), c.Reason); e != nil {
		return result, e
	}
	markets := []int64{}
	if c.Copy.Markets {
		markets = orderedMarkets(g)
	}
	if c.Markets != nil {
		markets = *c.Markets
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO campaign.market_preferences(campaign_id,market_ids)VALUES($1,$2)`, id, int64Array(markets)); e != nil {
		return result, e
	}
	audiences := []json.RawMessage{}
	if c.Copy.Audiences {
		audiences = g.Audiences
	}
	var audienceData []byte
	if c.Audiences != nil {
		audienceData, _ = json.Marshal(rawAudience(*c.Audiences))
	} else {
		audienceData, _ = json.Marshal(audiences)
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO campaign.audience_preferences(campaign_id,audiences)VALUES($1,$2)`, id, string(audienceData)); e != nil {
		return result, e
	}
	if c.Copy.Locations {
		locations := scopedLocations(g, commercial.ID(after["clientId"]))
		rows := []map[string]any{}
		for _, l := range locations {
			rows = append(rows, map[string]any{"list_id": l.ID, "role": l.Role})
		}
		if len(rows) > 0 {
			payload, _ := json.Marshal(rows)
			if _, e := tx.ExecContext(ctx, `INSERT INTO locations.campaign_links(campaign_id,list_id,role,reason)SELECT $1,list_id,role,$3 FROM jsonb_to_recordset($2)AS x(list_id bigint,role text)`, id, string(payload), c.Reason); e != nil {
				return result, e
			}
		}
	}
	if c.Copy.Contacts && len(g.Contacts) > 0 {
		payload, _ := json.Marshal(g.Contacts)
		if _, e := tx.ExecContext(ctx, `INSERT INTO rfp.campaign_contacts(campaign_id,contact_id,availability,production,contracts,pop,updated_by,updated_at)SELECT $1,x.id,x.availability,x.production,x.contracts,x.pop,$3,clock_timestamp() FROM jsonb_to_recordset($2)AS x(id bigint,availability boolean,production boolean,contracts boolean,pop boolean)JOIN crm.contacts ct ON ct.id=x.id AND ct.business_status=1 AND NOT ct.is_deleted JOIN crm.companies co ON co.id=ct.company_id AND co.business_status=1 AND NOT co.is_deleted`, id, string(payload), a.ID); e != nil {
			return result, e
		}
	}
	if c.Copy.Exclusions {
		units := []int64{}
		seen := make(map[int64]bool, len(g.Exclusions))
		for _, u := range g.Exclusions {
			if u > 0 && !seen[u] {
				seen[u] = true
				units = append(units, u)
			}
		}
		if _, e := tx.ExecContext(ctx, `INSERT INTO campaign_media.exclusions(campaign_id,unit_id,data,updated_by)SELECT $1,u,jsonb_build_object('proposalId',$1::bigint,'billboardId',u,'rowStatus',1),$3 FROM unnest($2::bigint[])u`, id, int64Array(units), a.ID); e != nil {
			return result, e
		}
	}
	entries := []map[string]any{}
	for i, m := range copyableMedia(g, c) {
		data, e := cloneMediaData(m.Data, id, w.Campaign.ID, m.ID, i+1, c.Copy.Prices)
		if e != nil {
			return result, e
		}
		entries = append(entries, map[string]any{"old_id": m.ID, "unit_id": m.UnitID, "data": data})
	}
	mapped := map[int64]int64{}
	if len(entries) > 0 {
		payload, _ := json.Marshal(entries)
		rows, e := tx.QueryContext(ctx, `WITH input AS(SELECT nextval('campaign_media.native_id')id,x.* FROM jsonb_to_recordset($1)AS x(old_id bigint,unit_id bigint,data jsonb)),inserted AS(INSERT INTO campaign_media.entries(id,campaign_id,unit_id,data,updated_by)SELECT id,$2,unit_id,data||jsonb_build_object('id',id),$3 FROM input RETURNING id,data)SELECT id,(data->>'copySourceEntryId')::bigint FROM inserted`, string(payload), id, a.ID)
		if e != nil {
			return result, e
		}
		for rows.Next() {
			var newID, oldID int64
			if e = rows.Scan(&newID, &oldID); e != nil {
				break
			}
			mapped[oldID] = newID
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return result, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO campaign_media.audit(campaign_id,kind,record_id,revision,action,actor_id,reason,before_state,after_state)SELECT campaign_id,'entry',id,revision,'copied',$2,$3,'{}',to_jsonb(e)FROM campaign_media.entries e WHERE e.campaign_id=$1`, id, a.ID, c.Reason); e != nil {
			return result, e
		}
	}
	details := []map[string]any{}
	if c.Copy.Media {
		for _, d := range g.Details {
			parent, ok := mapped[d.MediaID]
			if !ok {
				continue
			}
			values := map[string]any{}
			if e := json.Unmarshal(d.Data, &values); e != nil {
				return result, e
			}
			delete(values, "id")
			values["proposalId"] = id
			values["proposalBillboardId"] = parent
			values["flightStart"] = after["startDate"]
			values["flightEnd"] = after["endDate"]
			if !c.Copy.Prices {
				for _, key := range []string{"vendorQuote", "clientRate", "agencyCommission", "agencyPay", "doaProfit", "productionCost", "installationCost", "clientProductionCost", "clientInstallCost"} {
					values[key] = "0"
				}
			}
			details = append(details, map[string]any{"source_id": d.ID, "media_id": parent, "data": values})
		}
	}
	if len(details) > 0 {
		payload, _ := json.Marshal(details)
		if _, e := tx.ExecContext(ctx, `WITH input AS(SELECT nextval('campaign_media.native_id')id,x.* FROM jsonb_to_recordset($1)AS x(source_id bigint,media_id bigint,data jsonb))INSERT INTO campaign.media_details(id,campaign_id,media_id,data,source_id)SELECT id,$2,media_id,data||jsonb_build_object('id',id),source_id FROM input`, string(payload), id); e != nil {
			return result, e
		}
	}
	if c.Copy.Layout && len(g.Layout) > 0 {
		fields, _ := json.Marshal(g.Layout)
		if _, e := tx.ExecContext(ctx, `INSERT INTO grid.layouts(campaign_id,fields,updated_by)VALUES($1,$2,$3)`, id, string(fields), a.ID); e != nil {
			return result, e
		}
	}
	if _, e := tx.ExecContext(ctx, `SELECT campaign.capture_version($1,1,$2)`, id, c.Reason); e != nil {
		return result, e
	}
	result = commercial.Result{CampaignID: id, Version: 1, Revision: 1, Changed: true, Message: "Proposal copied with independent planning records and version history."}
	return result, nil
}
