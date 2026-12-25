package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

func (r *RFPs) Workspace(ctx context.Context, a models.StaffProfile, company, id int64, q string, page int) (models.RFPWorkspace, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out := models.RFPWorkspace{Submissions: []models.RFPSubmission{}, Units: []models.RFPUnit{}, Page: page, Query: q}
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "rfp_response.go.Workspace")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if a.Role == "vendor" {
		if _, err = authorizeRFP(ctx, tx, a, company, false); err != nil {
			return out, err
		}
	}
	out.Request, err = readRFP(ctx, tx, id, company, false)
	if err != nil {
		return out, err
	}
	s, b, blocked, err := campaignRFPState(ctx, tx, out.Request.CampaignID)
	if err != nil {
		return out, err
	}
	out.Brief = b
	if a.Role == "vendor" {
		var hidden, deleted bool
		err = tx.QueryRowContext(ctx, `SELECT coalesce(hide_from_vendors,0)=1,coalesce(row_status,0)<>1 FROM readmodel.effective_campaigns WHERE snapshot_id=$1 AND id=$2`, s, out.Request.CampaignID).Scan(&hidden, &deleted)
		if err != nil {
			return out, err
		}
		if hidden || deleted {
			return out, services.ErrForbidden
		}
		out.Request.HeldDeliveries = 0
	}
	out.BlockReason = rfpWritable(out.Request, b, blocked)
	out.CanEdit = a.Role == "vendor" && out.BlockReason == ""
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM legacy.records WHERE snapshot_id=$1 AND source_table='rfp_draft' AND (data->>'proposalId')::bigint=$2 AND (data->>'companyId')::bigint=$3 AND (data->>'rowStatus')::integer=1)`, s, out.Request.CampaignID, company).Scan(&out.LegacyDraft); err != nil {
		return out, err
	}
	// Show every previously answered unit, even if it later falls outside targeting;
	// only currently eligible units can be changed. Latest source row is explicit.
	const pool = `WITH pool AS(SELECT unit_id FROM rfp.eligible_units($1,$2,$3,false) UNION SELECT a.unit_id FROM readmodel.rfp_availability a JOIN readmodel.inventory b ON b.snapshot_id=a.snapshot_id AND b.id=a.unit_id AND b.company_id=$3 WHERE a.snapshot_id=$1 AND a.campaign_id=$2 AND a.row_status=1 UNION SELECT d.unit_id FROM rfp.draft_lines d WHERE d.request_id=$4) `
	const scope = ` FROM pool JOIN readmodel.inventory b ON b.snapshot_id=$1 AND b.id=pool.unit_id AND b.company_id=$3 JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=b.snapshot_id AND i.unit_id=b.id WHERE concat_ws(' ',b.id::text,b.unit_number,b.market,b.address,b.media_type) ILIKE $5`
	if err = tx.QueryRowContext(ctx, pool+`SELECT count(*)`+scope, s, out.Request.CampaignID, company, id, literalSearch(q)).Scan(&out.Total); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, pool+`SELECT b.id,b.unit_number,b.market,b.media_type,b.address,i.is_digital,EXISTS(SELECT 1 FROM rfp.eligible_units($1,$2,$3,false) e WHERE e.unit_id=b.id),coalesce((SELECT row_to_json(a)::jsonb||jsonb_build_object('first_install',original.data->'firstInstallIncluded','forced_production',original.data->'forcedProduction','market_rate',original.data->'marketRate','discount',original.data->'discountPercent') FROM readmodel.rfp_availability a JOIN legacy.records original ON original.snapshot_id=a.snapshot_id AND original.source_table='availability' AND original.source_id=a.id WHERE a.snapshot_id=$1 AND a.campaign_id=$2 AND a.unit_id=b.id AND a.row_status=1 ORDER BY a.id DESC LIMIT 1),'{}'::jsonb),coalesce((SELECT d.data FROM rfp.draft_lines d WHERE d.request_id=$4 AND d.unit_id=b.id),'{}'::jsonb),i.saved_rates`+scope+` ORDER BY b.market,b.unit_number,b.id LIMIT 50 OFFSET $6`, s, out.Request.CampaignID, company, id, literalSearch(q), (page-1)*50)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var u models.RFPUnit
		var source, draft, saved []byte
		if err = rows.Scan(&u.ID, &u.Number, &u.Market, &u.Format, &u.Address, &u.Digital, &u.Eligible, &source, &draft, &saved); err != nil {
			rows.Close()
			return out, err
		}
		u.Line = models.RFPLine{UnitID: u.ID, RateType: 4, Start: b.Start, End: b.End}
		var m map[string]json.RawMessage
		_ = json.Unmarshal(source, &m)
		if len(m) > 0 {
			u.Line = sourceRFPLine(u.ID, m, b)
			u.Historical = u.Line.Available == 1 || u.Line.Available == 2
			if !u.Historical && string(draft) != "{}" {
				if err = json.Unmarshal(draft, &u.Line); err != nil {
					rows.Close()
					return out, err
				}
			}
		} else if string(draft) != "{}" {
			if err = json.Unmarshal(draft, &u.Line); err != nil {
				rows.Close()
				return out, err
			}
		} else {
			u.Line = savedRFPLine(u.Line, saved)
		}
		out.Units = append(out.Units, u)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT s.id,s.request_revision,trim(concat_ws(' ',u.firstname,u.lastname)),s.outcome,s.created_at,s.note,s.decline_reason,s.lines FROM rfp.submissions s JOIN users u ON u.id=s.actor_id WHERE s.request_id=$1 ORDER BY s.id DESC LIMIT 20`, id)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var submission models.RFPSubmission
		var raw []byte
		if err = rows.Scan(&submission.ID, &submission.Revision, &submission.Actor, &submission.Outcome, &submission.CreatedAt, &submission.Note, &submission.DeclineReason, &raw); err != nil {
			rows.Close()
			return out, err
		}
		if err = json.Unmarshal(raw, &submission.Lines); err != nil {
			rows.Close()
			return out, err
		}
		out.Submissions = append(out.Submissions, submission)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func sourceValue(m map[string]json.RawMessage, key string) string {
	var s string
	if json.Unmarshal(m[key], &s) == nil {
		return s
	}
	if string(m[key]) != "null" {
		return string(m[key])
	}
	return ""
}
func sourceRFPLine(id int64, m map[string]json.RawMessage, b models.RFPBrief) models.RFPLine {
	var l models.RFPLine
	l.UnitID = id
	_ = json.Unmarshal(m["available"], &l.Available)
	_ = json.Unmarshal(m["rate_type"], &l.RateType)
	_ = json.Unmarshal(m["spots"], &l.Spots)
	l.Rate = sourceValue(m, "entered_rate")
	l.FourWeekRate = sourceValue(m, "four_week_rate")
	l.Production = sourceValue(m, "production")
	l.Installation = sourceValue(m, "installation")
	l.Notes = sourceValue(m, "notes")
	l.Start = sourceValue(m, "start_raw")
	l.End = sourceValue(m, "end_raw")
	l.FirstInstall = sourceValue(m, "first_install") == "1"
	l.ForcedProduction = sourceValue(m, "forced_production") == "1"
	l.MarketRate = sourceValue(m, "market_rate")
	l.Discount = sourceValue(m, "discount")
	return l
}
func savedRFPLine(l models.RFPLine, raw []byte) models.RFPLine {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	l.Rate = sourceValue(m, "rate")
	if l.Rate == "" || l.Rate == "0" || l.Rate == "0.00" {
		l.Rate = sourceValue(m, "bulletin")
	}
	l.Production = sourceValue(m, "production")
	l.Installation = sourceValue(m, "installation")
	l.Spots, _ = strconv.Atoi(sourceValue(m, "spots"))
	l.FirstInstall = sourceValue(m, "first_install") == "1"
	l.ForcedProduction = sourceValue(m, "forced_production") == "1"
	return l
}
func (r *RFPs) Save(ctx context.Context, a models.StaffProfile, company, id int64, c models.RFPEdit) (models.RFPRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var out models.RFPRequest
	tx, err := beginTrackedTx(ctx, r.db, nil, a, "rfp_response.go.Save")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if _, err = authorizeRFP(ctx, tx, a, company, true); err != nil {
		return out, err
	}
	out, err = readRFP(ctx, tx, id, company, true)
	if err != nil {
		return out, err
	}
	if out.Revision != c.Revision {
		return out, services.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, out.CampaignID+711170300000); err != nil {
		return out, err
	}
	s, b, blocked, err := campaignRFPState(ctx, tx, out.CampaignID)
	if err != nil {
		return out, err
	}
	if blocked = rfpWritable(out, b, blocked); blocked != "" {
		return out, rfpError(blocked)
	}
	changed := false
	for _, line := range c.Lines {
		var eligible, historical bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rfp.eligible_units($1,$2,$3,false) WHERE unit_id=$4),coalesce((SELECT available IN(1,2) FROM readmodel.rfp_availability WHERE snapshot_id=$1 AND campaign_id=$2 AND unit_id=$4 AND row_status=1 ORDER BY id DESC LIMIT 1),false)`, s, out.CampaignID, company, line.UnitID).Scan(&eligible, &historical); err != nil {
			return out, err
		}
		var saved bool
		if !eligible {
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rfp.draft_lines WHERE request_id=$1 AND unit_id=$2)`, id, line.UnitID).Scan(&saved); err != nil {
				return out, err
			}
		}
		if !eligible && saved && line.Available == 0 {
			if _, err = tx.ExecContext(ctx, `DELETE FROM rfp.draft_lines WHERE request_id=$1 AND unit_id=$2`, id, line.UnitID); err != nil {
				return out, err
			}
			changed = true
			continue
		}
		if !eligible || historical {
			return out, rfpError("A unit is outside this vendor's eligible inventory or already has a historical response. Reload the current response.")
		}
		if line.Start == "" {
			line.Start = b.Start
			line.End = b.End
		}
		if err = services.NormalizeRFPLine(&line, false); err != nil {
			return out, err
		}
		raw, e := json.Marshal(line)
		if e != nil {
			return out, e
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO rfp.draft_lines(request_id,unit_id,data,source_snapshot_id) VALUES($1,$2,$3,$4) ON CONFLICT(request_id,unit_id) DO UPDATE SET data=EXCLUDED.data,source_snapshot_id=EXCLUDED.source_snapshot_id,updated_at=now() WHERE rfp.draft_lines.data IS DISTINCT FROM EXCLUDED.data OR rfp.draft_lines.source_snapshot_id IS DISTINCT FROM EXCLUDED.source_snapshot_id`, id, line.UnitID, string(raw), s)
		if err != nil {
			return out, err
		}
		n, e := result.RowsAffected()
		if e != nil {
			return out, e
		}
		changed = changed || n > 0
	}
	if !changed && out.Note == strings.TrimSpace(c.Note) {
		out.HeldDeliveries = 0
		return out, tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE rfp.requests SET state='working',native=true,note=$1,revision=revision+1,updated_at=now() WHERE id=$2`, strings.TrimSpace(c.Note), id); err != nil {
		return out, err
	}
	out, err = readRFP(ctx, tx, id, company, false)
	if err != nil {
		return out, err
	}
	ids := []int64{}
	for _, line := range c.Lines {
		ids = append(ids, line.UnitID)
	}
	if err = rfpAudit(ctx, tx, a, out, "draft_saved", map[string]any{"units": ids, "revision": out.Revision}); err != nil {
		return out, err
	}
	out.HeldDeliveries = 0
	return out, tx.Commit()
}
func (r *RFPs) Submit(ctx context.Context, a models.StaffProfile, company, id int64, c models.RFPSubmit) (models.RFPRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out models.RFPRequest
	tx, err := beginTrackedTx(ctx, r.db, nil, a, "rfp_response.go.Submit")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	contact, err := authorizeRFP(ctx, tx, a, company, true)
	if err != nil {
		return out, err
	}
	out, err = readRFP(ctx, tx, id, company, true)
	if err != nil {
		return out, err
	}
	if out.Revision != c.Revision {
		return out, services.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, out.CampaignID+711170300000); err != nil {
		return out, err
	}
	s, b, blocked, err := campaignRFPState(ctx, tx, out.CampaignID)
	if err != nil {
		return out, err
	}
	if blocked = rfpWritable(out, b, blocked); blocked != "" {
		return out, rfpError(blocked)
	}
	lines := []models.RFPLine{}
	rows, err := tx.QueryContext(ctx, `SELECT d.data,coalesce((SELECT is_digital FROM readmodel.rfp_inventory_rules WHERE snapshot_id=$1 AND unit_id=d.unit_id),false),EXISTS(SELECT 1 FROM rfp.eligible_units($1,$2,$3,false) WHERE unit_id=d.unit_id) FROM rfp.draft_lines d WHERE request_id=$4 AND NOT coalesce((SELECT a.available IN(1,2) FROM readmodel.rfp_availability a WHERE a.snapshot_id=$1 AND a.campaign_id=$2 AND a.unit_id=d.unit_id AND a.row_status=1 ORDER BY a.id DESC LIMIT 1),false) ORDER BY d.unit_id`, s, out.CampaignID, company, id)
	if err != nil {
		return out, err
	}
	available := 0
	for rows.Next() {
		var raw []byte
		var eligible, digital bool
		var line models.RFPLine
		if err = rows.Scan(&raw, &digital, &eligible); err != nil {
			rows.Close()
			return out, err
		}
		if err = json.Unmarshal(raw, &line); err != nil {
			rows.Close()
			return out, err
		}
		if line.Available == 0 {
			continue
		}
		if !c.Decline {
			if !eligible {
				rows.Close()
				return out, rfpError("A saved unit is no longer eligible. Clear its answer before submitting.")
			}
			if err = services.NormalizeRFPLine(&line, true); err != nil {
				rows.Close()
				return out, err
			}
		}
		if line.Available == 1 {
			if !c.Decline && !digital && ((!line.FirstInstall && line.Installation == "") || (line.ForcedProduction && line.Production == "")) {
				rows.Close()
				return out, rfpError("Static units need an installation cost when installation is not included, and a production cost when vendor production is required. Enter zero explicitly when there is no charge.")
			}
			available++
		}
		lines = append(lines, line)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	var historical, historicalAvailable int
	if err = tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE a.available=1) FROM (SELECT DISTINCT ON(a.unit_id) a.unit_id,a.available FROM readmodel.rfp_availability a JOIN readmodel.inventory b ON b.snapshot_id=a.snapshot_id AND b.id=a.unit_id AND b.company_id=$3 WHERE a.snapshot_id=$1 AND a.campaign_id=$2 AND a.row_status=1 ORDER BY a.unit_id,a.id DESC) a WHERE a.available IN(1,2)`, s, out.CampaignID, company).Scan(&historical, &historicalAvailable); err != nil {
		return out, err
	}
	if c.Decline && available+historicalAvailable > 0 {
		return out, rfpError("Clear available draft units before declining. An existing available historical response requires staff review.")
	}
	if !c.Decline && len(lines)+historical == 0 {
		return out, rfpError("Save at least one availability answer or decline this RFP with a reason.")
	}
	state, kind, title := "submitted", "vendor_response_submitted", "Vendor response submitted"
	if c.Decline {
		state, kind, title = "declined", "vendor_response_declined", "Vendor declined RFP"
	}
	raw, err := json.Marshal(lines)
	if err != nil {
		return out, err
	}
	var submissionID int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO rfp.submissions(request_id,request_revision,actor_id,contact_id,outcome,note,decline_reason,lines,source_snapshot_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, id, c.Revision+1, a.ID, contact, state, out.Note, c.Reason, string(raw), s).Scan(&submissionID); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT vendor_notes.capture_submission($1)`, submissionID); err != nil {
		return out, err
	}
	for _, l := range lines {
		if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.submission_lines(submission_id,source_snapshot_id,unit_id,available,rate_type,entered_rate,four_week_rate,production,installation,spots,start_date,end_date,notes) VALUES($1,$2,$3,$4,$5,coalesce(nullif($6,''),'0')::numeric,coalesce(nullif($7,''),'0')::numeric,coalesce(nullif($8,''),'0')::numeric,coalesce(nullif($9,''),'0')::numeric,$10,nullif($11,'')::date,nullif($12,'')::date,$13)`, submissionID, s, l.UnitID, l.Available, l.RateType, l.Rate, l.FourWeekRate, l.Production, l.Installation, l.Spots, l.Start, l.End, l.Notes); err != nil {
			return out, err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO rfp.submission_legacy_lines(submission_id,source_snapshot_id,availability_id) SELECT $1,a.snapshot_id,a.id FROM (SELECT DISTINCT ON(a.unit_id) a.* FROM readmodel.rfp_availability a JOIN readmodel.inventory b ON b.snapshot_id=a.snapshot_id AND b.id=a.unit_id AND b.company_id=$4 WHERE a.snapshot_id=$2 AND a.campaign_id=$3 AND a.row_status=1 ORDER BY a.unit_id,a.id DESC) a WHERE a.available IN(1,2)`, submissionID, s, out.CampaignID, company); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE rfp.requests SET state=$1,decline_reason=$2,submitted_at=now(),updated_at=now(),native=true,revision=revision+1 WHERE id=$3`, state, c.Reason, id); err != nil {
		return out, err
	}
	out, err = readRFP(ctx, tx, id, company, false)
	if err != nil {
		return out, err
	}
	if err = rfpAudit(ctx, tx, a, out, state, map[string]any{"revision": out.Revision, "lines": len(lines), "historical_units": historical, "decline_reason": c.Reason}); err != nil {
		return out, err
	}
	if err = rfpActivity(ctx, tx, a, out, kind, title); err != nil {
		return out, err
	}
	out.HeldDeliveries = 0
	return out, tx.Commit()
}
func (r *RFPs) Transition(ctx context.Context, a models.StaffProfile, company, id int64, c models.RFPTransition) (models.RFPRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out models.RFPRequest
	tx, err := beginTrackedTx(ctx, r.db, nil, a, "rfp_response.go.Transition")
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = verifyRFPStaff(ctx, tx, a); err != nil {
		return out, err
	}
	out, err = readRFP(ctx, tx, id, company, true)
	if err != nil {
		return out, err
	}
	if out.Revision != c.Revision {
		return out, services.ErrConflict
	}
	state, kind, title := "working", "rfp_request_reopened", "RFP response reopened"
	if c.Action == "cancel" {
		state, kind, title = "cancelled", "rfp_request_cancelled", "RFP request cancelled"
	} else if out.State != "submitted" && out.State != "declined" && out.State != "cancelled" {
		return out, rfpError("Only a submitted, declined or cancelled request can be reopened.")
	}
	if _, err = tx.ExecContext(ctx, `UPDATE rfp.requests SET state=$1,native=true,revision=revision+1,updated_at=now() WHERE id=$2`, state, id); err != nil {
		return out, err
	}
	out, err = readRFP(ctx, tx, id, company, false)
	if err != nil {
		return out, err
	}
	if err = rfpAudit(ctx, tx, a, out, c.Action, map[string]any{"reason": c.Reason, "revision": out.Revision}); err != nil {
		return out, err
	}
	if err = rfpActivity(ctx, tx, a, out, kind, title); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

var _ services.RFPRepository = (*RFPs)(nil)
