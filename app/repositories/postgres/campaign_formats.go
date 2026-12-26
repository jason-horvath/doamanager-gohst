package postgres

import (
	"context"
	"database/sql"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/services"
	"slices"
	"time"
)

// formatState reads only a campaign header, its small preference catalog and
// bounded history. It does not load media rows, maps or the full workspace.
func formatState(ctx context.Context, tx *sql.Tx, a models.StaffProfile, id int64, write bool) (models.CampaignFormats, int64, error) {
	d := models.CampaignFormats{IDs: []int64{}, Options: []models.CampaignFormat{}, History: []models.CampaignFormatEvent{}}
	p, e := mediaAccess(ctx, tx, a, id, write)
	if e != nil {
		return d, 0, e
	}
	d.Campaign = p
	var snap int64
	var complete, rule bool
	e = tx.QueryRowContext(ctx, `SELECT c.snapshot_id,coalesce((s.metadata->>'version')::int>=5,false),EXISTS(SELECT 1 FROM readmodel.effective_rfp_campaign_rules r WHERE r.snapshot_id=c.snapshot_id AND r.campaign_id=$1) FROM legacy.current_snapshot c JOIN legacy.snapshots s ON s.id=c.snapshot_id`, id).Scan(&snap, &complete, &rule)
	if e != nil {
		return d, 0, e
	}
	d.Editable = complete && rule && p.RowStatus == 1
	var ids pq.Int64Array
	e = tx.QueryRowContext(ctx, `SELECT revision,format_ids FROM campaign.format_preferences WHERE campaign_id=$1`, id).Scan(&d.Revision, &ids)
	if e == sql.ErrNoRows {
		e = tx.QueryRowContext(ctx, `SELECT coalesce(array_agg(DISTINCT type_id ORDER BY type_id)FILTER(WHERE type_id>0),'{}'::bigint[]) FROM readmodel.rfp_ad_types WHERE snapshot_id=$1 AND campaign_id=$2`, snap, id).Scan(&ids)
	}
	if e != nil {
		return d, snap, e
	}
	d.IDs = append(d.IDs, ids...)
	rows, e := tx.QueryContext(ctx, `SELECT source_id,coalesce(nullif(data->>'content',''),'Format #'||source_id::text),coalesce(data->>'rowStatus'='1',false),coalesce(data->>'isDigital','0')='1' FROM legacy.records WHERE snapshot_id=$1 AND source_table='lu_advertisingtype' AND (data->>'rowStatus'='1' OR source_id=ANY($2)) UNION ALL SELECT u,'Unavailable format #'||u,false,false FROM unnest($2::bigint[]) u WHERE NOT EXISTS(SELECT 1 FROM legacy.records t WHERE t.snapshot_id=$1 AND t.source_table='lu_advertisingtype' AND t.source_id=u) ORDER BY 2,1`, snap, pq.Array(d.IDs))
	if e != nil {
		return d, snap, e
	}
	for rows.Next() {
		var o models.CampaignFormat
		if e = rows.Scan(&o.ID, &o.Label, &o.Active, &o.Digital); e != nil {
			break
		}
		o.Selected = slices.Contains(d.IDs, o.ID)
		d.Options = append(d.Options, o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, snap, e
	}
	// Catalog state and raw source associations are covered, including inactive or
	// unresolved IDs which legacy eligibility intentionally does not use.
	var sourceIDs pq.Int64Array
	var rules string
	e = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT row_to_json(r)::text FROM readmodel.effective_rfp_campaign_rules r WHERE r.snapshot_id=$1 AND r.campaign_id=$2),''),coalesce((SELECT array_agg(DISTINCT type_id ORDER BY type_id)FILTER(WHERE type_id>0) FROM readmodel.rfp_ad_types WHERE snapshot_id=$1 AND campaign_id=$2),'{}'::bigint[])`, snap, id).Scan(&rules, &sourceIDs)
	if e != nil {
		return d, snap, e
	}
	d.Proof = mediaHash([]any{snap, id, d.Revision, d.IDs, d.Options, rules, sourceIDs, d.Editable})
	e = tx.QueryRowContext(ctx, `SELECT count(*) FROM campaign.format_events WHERE campaign_id=$1`, id).Scan(&d.HistoryTotal)
	if e != nil {
		return d, snap, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT f.revision,f.actor_id,concat_ws(' ',u.firstname,u.lastname),f.created_at,f.reason,f.before_ids,f.after_ids FROM campaign.format_events f JOIN users u ON u.id=f.actor_id WHERE campaign_id=$1 ORDER BY f.id DESC LIMIT 20`, id)
	if e != nil {
		return d, snap, e
	}
	for rows.Next() {
		var h models.CampaignFormatEvent
		var before, after pq.Int64Array
		e = rows.Scan(&h.Revision, &h.ActorID, &h.Actor, &h.At, &h.Reason, &before, &after)
		if e != nil {
			break
		}
		h.Before = append([]int64{}, before...)
		h.After = append([]int64{}, after...)
		d.History = append(d.History, h)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	return d, snap, e
}
func activeFormatIDs(d models.CampaignFormats, ids []int64) []int64 {
	v := []int64{}
	for _, o := range d.Options {
		if o.Active && slices.Contains(ids, o.ID) {
			v = append(v, o.ID)
		}
	}
	slices.Sort(v)
	return v
}
func formatImpact(ctx context.Context, tx *sql.Tx, snap, id int64, before, after []int64) (models.CampaignFormatImpact, error) {
	var d models.CampaignFormatImpact
	e := tx.QueryRowContext(ctx, `WITH next AS MATERIALIZED(SELECT unit_id FROM rfp.eligible_units_for_formats($1,$2,NULL,true,$4)),old AS MATERIALIZED(SELECT unit_id FROM next WHERE $3::bigint[]=$4::bigint[] UNION ALL SELECT unit_id FROM rfp.eligible_units_for_formats($1,$2,NULL,true,$3) WHERE $3::bigint[]<>$4::bigint[]),lost AS MATERIALIZED(SELECT unit_id FROM old EXCEPT SELECT unit_id FROM next),delta AS MATERIALIZED(SELECT unit_id FROM lost UNION (SELECT unit_id FROM next EXCEPT SELECT unit_id FROM old))
 SELECT (SELECT count(*) FROM next),(SELECT count(DISTINCT b.company_id) FROM next n JOIN readmodel.inventory b ON b.snapshot_id=$1 AND b.id=n.unit_id),
 (SELECT count(*) FROM (SELECT unit_id FROM next EXCEPT SELECT unit_id FROM old)added),(SELECT count(*) FROM lost),
 (SELECT count(*) FROM rfp.requests q WHERE q.campaign_id=$2 AND q.native AND q.state<>'cancelled' AND EXISTS(SELECT 1 FROM delta l JOIN readmodel.inventory b ON b.snapshot_id=$1 AND b.id=l.unit_id WHERE b.company_id=q.company_id)),
 (SELECT count(*) FROM rfp.draft_lines l JOIN rfp.requests q ON q.id=l.request_id WHERE q.campaign_id=$2 AND q.state<>'cancelled' AND NOT EXISTS(SELECT 1 FROM next n WHERE n.unit_id=l.unit_id)),
 (SELECT count(DISTINCT m.unit_id) FROM readmodel.effective_campaign_media m LEFT JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=m.snapshot_id AND i.unit_id=m.unit_id WHERE m.snapshot_id=$1 AND m.campaign_id=$2 AND m.row_status=1 AND m.status=1 AND cardinality($4::bigint[])>0 AND (i.type_id IS NULL OR NOT i.type_id=ANY($4))),
 md5(coalesce((SELECT string_agg(unit_id::text,',' ORDER BY unit_id) FROM next),'')||'/'||coalesce((SELECT string_agg(unit_id::text,',' ORDER BY unit_id) FROM old),''))`, snap, id, pq.Array(before), pq.Array(after)).Scan(&d.Boards, &d.Vendors, &d.Added, &d.Removed, &d.AffectedRequests, &d.DraftAnswers, &d.OutsideSelected, &d.Fingerprint)
	return d, e
}
func (r *Campaigns) Formats(ctx context.Context, a models.StaffProfile, id int64) (models.CampaignFormats, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_formats.read")
	if e != nil {
		return models.CampaignFormats{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return models.CampaignFormats{}, e
	}
	d, s, e := formatState(ctx, tx, a, id, false)
	if e != nil {
		return d, e
	}
	ids := activeFormatIDs(d, d.IDs)
	d.Impact, e = formatImpact(ctx, tx, s, id, ids, ids)
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
func (r *Campaigns) ChangeFormats(ctx context.Context, a models.StaffProfile, id int64, c models.CampaignFormatCommand) (models.CampaignFormats, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_formats."+c.Action)
	if e != nil {
		return models.CampaignFormats{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s';SET LOCAL jit=off`); e != nil {
		return models.CampaignFormats{}, e
	}
	d, s, e := formatState(ctx, tx, a, id, true)
	if e != nil {
		return d, e
	}
	if !d.Editable {
		return d, mediaProblem("The complete RFP source catalog is required before editing preferences.")
	}
	if d.Revision != c.Revision || d.Proof != c.Proof {
		return d, services.ErrConflict
	}
	for _, id := range c.IDs {
		found := false
		for _, o := range d.Options {
			if o.ID == id && (o.Active || o.Selected) {
				found = true
				break
			}
		}
		if !found {
			return d, mediaProblem("Select active formats; unavailable source choices can only be retained or removed.")
		}
	}
	d.Impact, e = formatImpact(ctx, tx, s, id, activeFormatIDs(d, d.IDs), activeFormatIDs(d, c.IDs))
	if e != nil {
		return d, e
	}
	token := mediaHash([]any{d.Proof, c.IDs, c.Reason, d.Impact, d.Impact.Fingerprint})
	if c.Action == "preview" {
		d.PreviewToken = token
		for i := range d.Options {
			d.Options[i].Selected = slices.Contains(c.IDs, d.Options[i].ID)
		}
		return d, tx.Commit()
	}
	if c.PreviewToken == "" || c.PreviewToken != token {
		return d, mediaProblem("Preferences or eligible inventory changed. Preview again before saving.")
	}
	if slices.Equal(d.IDs, c.IDs) {
		d.Saved = true
		return d, tx.Commit()
	}
	before := d.IDs
	_, e = tx.ExecContext(ctx, `INSERT INTO campaign.format_preferences(campaign_id,format_ids,reason,created_by)VALUES($1,$2,$3,$4) ON CONFLICT(campaign_id)DO UPDATE SET format_ids=excluded.format_ids,reason=excluded.reason,revision=campaign.format_preferences.revision+1,updated_at=clock_timestamp(),updated_by=$4`, id, pq.Array(c.IDs), c.Reason, a.ID)
	if e != nil {
		return d, e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO campaign.format_events(campaign_id,revision,actor_id,reason,before_ids,after_ids)VALUES($1,$2,$3,$4,$5,$6)`, id, d.Revision+1, a.ID, c.Reason, pq.Array(before), pq.Array(c.IDs))
	if e != nil {
		return d, e
	}
	if e = tx.Commit(); e != nil {
		return d, e
	}
	d, e = r.Formats(ctx, a, id)
	d.Saved = true
	d.Changed = true
	return d, e
}
