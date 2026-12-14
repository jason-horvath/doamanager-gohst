package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

type VendorNotes struct{ db *sql.DB }

func NewVendorNotes(db *sql.DB) *VendorNotes { return &VendorNotes{db} }

const vendorNoteColumns = `n.id,n.legacy_id,n.campaign_id,n.vendor_id,coalesce(c.name,'Vendor #'||n.vendor_id::text),c.id IS NULL,coalesce(c.is_deleted,false),n.body,n.format,n.visibility,n.origin,
 CASE WHEN n.created_by IS NOT NULL THEN coalesce(nullif(concat_ws(' ',u.firstname,u.lastname),''),'Account #'||n.created_by::text) WHEN n.source_user_id>0 THEN coalesce(person.name,'Legacy user #'||n.source_user_id::text) ELSE 'Individual author not recorded' END,
 n.source_user_id,coalesce(n.source_date,''),n.created_at,n.submission_id,n.revision,n.archived,EXISTS(SELECT 1 FROM vendor_notes.events e WHERE e.note_id=n.id AND e.action='correct'),coalesce(q.id,0)`
const vendorNoteFrom = `vendor_notes.records n LEFT JOIN crm.companies c ON c.id=n.vendor_id LEFT JOIN users u ON u.id=n.created_by LEFT JOIN legacy.current_snapshot current ON true LEFT JOIN readmodel.campaign_people person ON person.snapshot_id=current.snapshot_id AND person.id=n.source_user_id LEFT JOIN rfp.requests q ON q.campaign_id=n.campaign_id AND q.company_id=n.vendor_id`
const vendorNoteVisible = `n.campaign_id=$1 AND ($2::bigint=0 OR n.vendor_id=$2 AND n.visibility='vendor')`

func scanVendorNote(row scanner) (models.VendorNote, error) {
	var n models.VendorNote
	e := row.Scan(&n.ID, &n.LegacyID, &n.CampaignID, &n.VendorID, &n.Vendor, &n.VendorMissing, &n.VendorDeleted, &n.Body, &n.Format, &n.Visibility, &n.Origin, &n.Author, &n.SourceUserID, &n.SourceDate, &n.CreatedAt, &n.SubmissionID, &n.Revision, &n.Archived, &n.Corrected, &n.RequestID)
	return n, e
}
func readVendorNote(ctx context.Context, tx *sql.Tx, campaign, company, id int64) (models.VendorNote, error) {
	return scanVendorNote(tx.QueryRowContext(ctx, `SELECT `+vendorNoteColumns+` FROM `+vendorNoteFrom+` WHERE `+vendorNoteVisible+` AND n.id=$3`, campaign, company, id))
}
func vendorNoteOptions(ctx context.Context, tx *sql.Tx, campaign int64) ([]models.FlightOption, error) {
	out := []models.FlightOption{}
	rows, e := tx.QueryContext(ctx, `SELECT v.id::text,coalesce(c.name,'Vendor #'||v.id::text) FROM(SELECT vendor_id id FROM vendor_notes.records WHERE campaign_id=$1 UNION SELECT company_id FROM rfp.requests WHERE campaign_id=$1 UNION SELECT (b.data->>'companyId')::bigint FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_table='billboard' AND b.source_id=m.unit_id WHERE m.campaign_id=$1) v LEFT JOIN crm.companies c ON c.id=v.id ORDER BY coalesce(c.name,'Vendor #'||v.id::text),v.id`, campaign)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var o models.FlightOption
		if e = rows.Scan(&o.Value, &o.Label); e != nil {
			return out, e
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
func (r *VendorNotes) List(ctx context.Context, a models.StaffProfile, campaign, company int64, f models.VendorNoteFilter) (models.VendorNotes, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d := models.VendorNotes{CompanyID: company, Portal: company > 0, Filter: f, Items: []models.VendorNote{}}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "vendor_note.go.List")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.Campaign, _, e = documentAccess(ctx, tx, a, campaign, company, false)
	if e != nil {
		return d, e
	}
	if company > 0 {
		d.Campaign = models.Campaign{ID: campaign, Name: d.Campaign.Name}
	}
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT s.captured_at FROM vendor_notes.snapshots s JOIN vendor_notes.import i ON i.snapshot_id=s.id)`).Scan(&d.ImportedAt); e != nil {
		return d, e
	}
	where := vendorNoteVisible + ` AND($2::bigint>0 OR $3='all' OR $3='current' AND NOT n.archived AND c.id IS NOT NULL AND NOT c.is_deleted OR $3='archived' AND(n.archived OR coalesce(c.is_deleted,true))) AND($4::bigint=0 OR n.vendor_id=$4) AND($5='' OR concat_ws(' ',n.body,c.name,n.id::text) ILIKE $6)`
	args := []any{campaign, company, f.State, f.VendorID, f.Query, literalSearch(f.Query)}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM `+vendorNoteFrom+` WHERE `+where, args...).Scan(&d.Total); e != nil {
		return d, e
	}
	order := map[string]string{"oldest": `coalesce(to_char(n.created_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI:SS'),n.source_date),n.id`, "newest": `coalesce(to_char(n.created_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI:SS'),n.source_date) DESC,n.id DESC`, "vendor": `lower(c.name),n.id DESC`, "text": `lower(n.body),n.id`}[f.Sort]
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, e := tx.QueryContext(ctx, `SELECT `+vendorNoteColumns+` FROM `+vendorNoteFrom+` WHERE `+where+` ORDER BY `+order+` LIMIT $7 OFFSET $8`, args...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		n, er := scanVendorNote(rows)
		if er != nil {
			e = er
			break
		}
		d.Items = append(d.Items, n)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if company == 0 {
		d.Vendors, e = vendorNoteOptions(ctx, tx, campaign)
		if e != nil {
			return d, e
		}
	}
	return d, tx.Commit()
}
func (r *VendorNotes) Detail(ctx context.Context, a models.StaffProfile, campaign, company, id int64, page int) (models.VendorNotes, error) {
	d := models.VendorNotes{CompanyID: company, Portal: company > 0}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "vendor_note.go.Detail")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.Campaign, _, e = documentAccess(ctx, tx, a, campaign, company, false)
	if e != nil {
		return d, e
	}
	d.Detail, e = readVendorNote(ctx, tx, campaign, company, id)
	if e != nil {
		return d, e
	}
	if company > 0 {
		d.Campaign = models.Campaign{ID: campaign, Name: d.Campaign.Name}
		return d, tx.Commit()
	}
	d.Vendors, e = vendorNoteOptions(ctx, tx, campaign)
	if e != nil {
		return d, e
	}
	if d.Detail.LegacyID != nil {
		if e = tx.QueryRowContext(ctx, `SELECT data FROM vendor_notes.source WHERE snapshot_id=(SELECT snapshot_id FROM vendor_notes.import) AND source_id=$1`, *d.Detail.LegacyID).Scan(&d.Detail.Source); e != nil {
			return d, e
		}
	}
	d.History = models.AuditHistory{Page: page, PageSize: 50, Items: []models.AuditEvent{}}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM vendor_notes.events WHERE note_id=$1`, id).Scan(&d.History.Total); e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT e.id,e.revision,e.action,e.actor_id,concat_ws(' ',u.firstname,u.lastname),e.created_at,e.before_state,e.after_state||jsonb_build_object('reason',e.reason) FROM vendor_notes.events e JOIN users u ON u.id=e.actor_id WHERE note_id=$1 ORDER BY e.id DESC LIMIT 50 OFFSET $2`, id, (page-1)*50)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var v models.AuditEvent
		if e = rows.Scan(&v.ID, &v.Revision, &v.Action, &v.ActorID, &v.ActorName, &v.CreatedAt, &v.Before, &v.After); e != nil {
			break
		}
		d.History.Items = append(d.History.Items, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
func vendorNoteState(n models.VendorNote) string {
	return contractJSON(map[string]any{"body": n.Body, "format": n.Format, "archived": n.Archived, "visibility": n.Visibility})
}
func (r *VendorNotes) Change(ctx context.Context, a models.StaffProfile, campaign, id int64, action string, c models.VendorNoteChange) (models.VendorNote, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var result models.VendorNote
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "vendor_note.go.Change")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s';SELECT pg_advisory_xact_lock_shared(617230450)`); e != nil {
		return result, e
	}
	p, _, e := documentAccess(ctx, tx, a, campaign, 0, true)
	if e != nil {
		return result, e
	}
	payload := contractJSON(map[string]any{"id": id, "action": action, "change": c})
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,617230451))`, c.RequestKey); e != nil {
		return result, e
	}
	var same bool
	var prev int64
	e = tx.QueryRowContext(ctx, `SELECT actor_id=$2 AND campaign_id=$3 AND payload=$4::jsonb,note_id FROM vendor_notes.commands WHERE request_key=$1`, c.RequestKey, a.ID, campaign, payload).Scan(&same, &prev)
	if e == nil {
		if !same {
			return result, services.ErrConflict
		}
		result, e = readVendorNote(ctx, tx, campaign, 0, prev)
		if e != nil {
			return result, e
		}
		return result, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	before := "{}"
	changed := true
	if action == "create" {
		var valid bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.companies c WHERE c.id=$1 AND c.type_id=3 AND NOT c.is_deleted AND(EXISTS(SELECT 1 FROM vendor_notes.records WHERE campaign_id=$2 AND vendor_id=c.id) OR EXISTS(SELECT 1 FROM rfp.requests WHERE campaign_id=$2 AND company_id=c.id) OR EXISTS(SELECT 1 FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_table='billboard' AND b.source_id=m.unit_id WHERE m.campaign_id=$2 AND (b.data->>'companyId')::bigint=c.id)))`, c.VendorID, campaign).Scan(&valid); e != nil {
			return result, e
		}
		if !valid {
			return result, documentError("vendor_id", "Choose a current vendor associated with this campaign.")
		}
		if e = tx.QueryRowContext(ctx, `INSERT INTO vendor_notes.records(campaign_id,vendor_id,body,format,visibility,origin,created_by,created_at) VALUES($1,$2,$3,'rich','staff','internal',$4,clock_timestamp()) RETURNING id`, campaign, c.VendorID, c.Body, a.ID).Scan(&id); e != nil {
			return result, e
		}
	} else {
		var locked int64
		if e = tx.QueryRowContext(ctx, `SELECT id FROM vendor_notes.records WHERE id=$1 AND campaign_id=$2 FOR UPDATE`, id, campaign).Scan(&locked); e != nil {
			return result, e
		}
		old, e := readVendorNote(ctx, tx, campaign, 0, id)
		if e != nil {
			return result, e
		}
		if old.Revision != c.Revision {
			return result, services.ErrConflict
		}
		before = vendorNoteState(old)
		switch action {
		case "correct":
			if old.Archived {
				return result, services.ErrDeleted
			}
			changed = old.Body != c.Body
			if changed {
				_, e = tx.ExecContext(ctx, `UPDATE vendor_notes.records SET body=$2,format='rich',revision=revision+1 WHERE id=$1`, id, c.Body)
			}
		case "archive", "restore":
			changed = old.Archived != (action == "archive")
			if changed {
				_, e = tx.ExecContext(ctx, `UPDATE vendor_notes.records SET archived=$2,revision=revision+1 WHERE id=$1`, id, action == "archive")
			}
		default:
			return result, services.ErrInvalidFilter
		}
		if e != nil {
			return result, e
		}
	}
	result, e = readVendorNote(ctx, tx, campaign, 0, id)
	if e != nil {
		return result, e
	}
	if changed {
		if _, e = tx.ExecContext(ctx, `INSERT INTO vendor_notes.events(note_id,revision,actor_id,action,reason,before_state,after_state) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, result.Revision, a.ID, action, c.Reason, before, vendorNoteState(result)); e != nil {
			return result, e
		}
		code := map[string]string{"create": "vendor_note_created", "correct": "vendor_note_corrected", "archive": "vendor_note_archived", "restore": "vendor_note_restored"}[action]
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("vendor-note:%d:%d", id, result.Revision), EventType: code, Category: "sales", SubjectType: "proposal", SubjectID: campaign, CampaignID: campaign, ActorID: a.ID, Title: "Vendor response note " + action, Summary: p.DisplayName(), Metadata: map[string]any{"vendorNoteId": id, "vendorId": result.VendorID, "proposalTitle": p.DisplayName()}, RelatedLegacyUsers: []int64{p.OwnerID, p.CSRID}}); e != nil {
			return result, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO vendor_notes.commands VALUES($1,$2,$3,$4,$5)`, c.RequestKey, a.ID, campaign, payload, id); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
