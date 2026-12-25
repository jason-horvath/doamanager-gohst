package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

func (r *Campaigns) UpdateBrief(ctx context.Context, id, expected, actor int64, fields map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "campaign_brief.go.UpdateBrief")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='5s'"); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230421,$1::integer)`, id); err != nil {
		return err
	}
	var staff bool
	if err = tx.QueryRowContext(ctx, `SELECT u.active AND role.name='admin' FROM users u JOIN roles role ON role.id=u.role_id WHERE u.id=$1 FOR SHARE OF u`, actor).Scan(&staff); err != nil {
		return err
	}
	if !staff {
		return services.ErrForbidden
	}
	var revision int64
	var before []byte
	err = tx.QueryRowContext(ctx, `SELECT b.revision,b.content FROM campaign.briefs b JOIN readmodel.effective_campaigns p ON p.id=b.campaign_id JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE b.campaign_id=$1 AND p.row_status=1 FOR UPDATE OF b`, id).Scan(&revision, &before)
	if err != nil {
		return err
	}
	if revision != expected {
		return services.ErrConflict
	}
	var content map[string]any
	if err = json.Unmarshal(before, &content); err != nil {
		return err
	}
	changed := false
	for key, value := range fields {
		if content[key] != value {
			content[key] = value
			changed = true
		}
	}
	if !changed {
		return tx.Commit()
	}
	after, err := json.Marshal(content)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE campaign.briefs SET content=$1,revision=revision+1,updated_by=$2,updated_at=clock_timestamp() WHERE campaign_id=$3`, string(after), actor, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO campaign.brief_audit(campaign_id,revision,actor_id,before_state,after_state) VALUES($1,$2,$3,$4,$5)`, id, revision+1, actor, string(before), string(after)); err != nil {
		return err
	}

	var owner, csr int64
	var title string
	if err = tx.QueryRowContext(ctx, `SELECT coalesce(p.owner_id,0),coalesce(p.csr_id,0),p.name FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=$1`, id).Scan(&owner, &csr, &title); err != nil {
		return err
	}
	if _, err = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("campaign:brief:%d:%d", id, revision+1), EventType: "campaign_brief_updated", Category: "sales", SubjectType: "proposal", SubjectID: id, CampaignID: id, ActorID: actor, Title: "Campaign brief updated", Summary: title, Metadata: map[string]any{"proposalTitle": title}, RelatedLegacyUsers: []int64{owner, csr}}); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *Campaigns) BriefHistory(ctx context.Context, id int64, page int) (models.AuditHistory, error) {
	h := models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_brief.go.BriefHistory")
	if err != nil {
		return h, err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM campaign.briefs WHERE campaign_id=$1)", id).Scan(&exists); err != nil {
		return h, err
	}
	if !exists {
		return h, services.ErrNotFound
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM campaign.brief_audit WHERE campaign_id=$1", id).Scan(&h.Total); err != nil {
		return h, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.revision,a.actor_id,concat_ws(' ',u.firstname,u.lastname),a.created_at,a.before_state,a.after_state FROM campaign.brief_audit a JOIN users u ON u.id=a.actor_id WHERE a.campaign_id=$1 ORDER BY a.id DESC LIMIT 50 OFFSET $2`, id, (page-1)*50)
	if err != nil {
		return h, err
	}
	for rows.Next() {
		var e models.AuditEvent
		e.Action = "brief_updated"
		if err = rows.Scan(&e.ID, &e.Revision, &e.ActorID, &e.ActorName, &e.CreatedAt, &e.Before, &e.After); err != nil {
			rows.Close()
			return h, err
		}
		h.Items = append(h.Items, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return h, err
	}
	return h, tx.Commit()
}
