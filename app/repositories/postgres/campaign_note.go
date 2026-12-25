package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"time"
)

type Notes struct{ db *sql.DB }

func NewNotes(db *sql.DB) *Notes { return &Notes{db} }

const noteColumns = `n.id,n.legacy_id,$1::bigint,n.body,
 coalesce(nullif(concat_ws(' ',author.firstname,author.lastname),''),nullif(person.name,''),CASE WHEN n.source_author_id IS NOT NULL THEN 'Legacy user #'||n.source_author_id::text ELSE 'Unknown author' END),
 n.source_author_id,n.source_company_id,coalesce(n.source_datetime,''),n.created_at,n.updated_at,
 coalesce(concat_ws(' ',editor.firstname,editor.lastname),''),n.deleted_at,
 (n.is_deleted OR links.link_deleted),n.is_deleted,links.link_deleted,
 (EXISTS(SELECT 1 FROM campaign.note_links x WHERE x.note_id=n.id AND x.campaign_id<>$1)
 OR EXISTS(SELECT 1 FROM campaign.note_source x JOIN campaign.note_import i ON i.snapshot_id=x.snapshot_id
 WHERE x.source_table='notelookup' AND (x.data->>'noteId')::bigint=n.legacy_id
 AND ((x.data->>'noteForTable')::integer IS DISTINCT FROM 2 OR (x.data->>'noteForId')::bigint IS DISTINCT FROM $1))),n.revision`
const noteFrom = `campaign.notes n
 JOIN LATERAL(SELECT bool_and(l.is_deleted) AS link_deleted FROM campaign.note_links l WHERE l.note_id=n.id AND l.campaign_id=$1 HAVING count(*)>0) links ON true
 JOIN legacy.current_snapshot current ON true
 JOIN readmodel.effective_campaigns p ON p.snapshot_id=current.snapshot_id AND p.id=$1
 LEFT JOIN users author ON author.id=n.created_by
 LEFT JOIN users editor ON editor.id=n.updated_by
 LEFT JOIN readmodel.campaign_people person ON person.snapshot_id=current.snapshot_id AND person.id=n.source_author_id`

func scanNote(row scanner) (models.CampaignNote, error) {
	var n models.CampaignNote
	err := row.Scan(&n.ID, &n.LegacyID, &n.CampaignID, &n.Body, &n.Author, &n.SourceAuthorID, &n.SourceCompanyID, &n.SourceDate, &n.CreatedAt, &n.UpdatedAt, &n.UpdatedBy, &n.DeletedAt, &n.IsDeleted, &n.NoteDeleted, &n.LinkDeleted, &n.Shared, &n.Revision)
	return n, err
}
func readNote(ctx context.Context, tx *sql.Tx, campaign, id int64) (models.CampaignNote, error) {
	return scanNote(tx.QueryRowContext(ctx, "SELECT "+noteColumns+" FROM "+noteFrom+" WHERE n.id=$2", campaign, id))
}
func noteCampaign(ctx context.Context, tx *sql.Tx, id int64) (models.Campaign, error) {
	var p models.Campaign
	err := tx.QueryRowContext(ctx, `SELECT p.id,p.name,coalesce(p.row_status,0) FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot c ON c.snapshot_id=p.snapshot_id WHERE p.id=$1`, id).Scan(&p.ID, &p.Name, &p.RowStatus)
	return p, err
}
func (r *Notes) List(ctx context.Context, campaign int64, f models.NoteFilter) (models.CampaignNotes, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	result := models.CampaignNotes{Items: []models.CampaignNote{}, Filter: f}
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_note.go.List")
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	result.Campaign, err = noteCampaign(ctx, tx, campaign)
	if err != nil {
		return result, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT (SELECT s.captured_at FROM campaign.note_snapshots s JOIN campaign.note_import i ON i.snapshot_id=s.id)`).Scan(&result.ImportedAt); err != nil {
		return result, err
	}
	where := "true"
	args := []any{campaign}
	if f.State == "current" {
		where = "NOT(n.is_deleted OR links.link_deleted)"
	} else if f.State == "deleted" {
		where = "(n.is_deleted OR links.link_deleted)"
	}
	if f.Query != "" {
		args = append(args, literalSearch(f.Query))
		where += ` AND concat_ws(' ',n.body,author.firstname,author.lastname,person.name,n.legacy_id::text) ILIKE $2`
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+noteFrom+" WHERE "+where, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	order := `coalesce(to_char(n.created_at AT TIME ZONE 'America/New_York','YYYY-MM-DD HH24:MI:SS'),nullif(nullif(n.source_datetime,''),'0000-00-00 00:00:00')) ASC NULLS LAST,n.id ASC`
	if f.Sort == "newest" {
		order = `coalesce(to_char(n.created_at AT TIME ZONE 'America/New_York','YYYY-MM-DD HH24:MI:SS'),nullif(nullif(n.source_datetime,''),'0000-00-00 00:00:00')) DESC NULLS LAST,n.id DESC`
	} else if f.Sort == "author" {
		order = `lower(coalesce(nullif(concat_ws(' ',author.firstname,author.lastname),''),person.name,'')),n.id`
	}
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, err := tx.QueryContext(ctx, "SELECT "+noteColumns+" FROM "+noteFrom+" WHERE "+where+" ORDER BY "+order+fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		n, e := scanNote(rows)
		if e != nil {
			rows.Close()
			return result, e
		}
		result.Items = append(result.Items, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
func (r *Notes) Get(ctx context.Context, campaign, id int64) (models.CampaignNote, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true}, nil, "campaign_note.go.Get")
	if err != nil {
		return models.CampaignNote{}, err
	}
	defer tx.Rollback()
	result, err := readNote(ctx, tx, campaign, id)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
func noteState(n models.CampaignNote) string {
	data, _ := json.Marshal(map[string]any{"body": n.Body, "is_deleted": n.IsDeleted, "note_deleted": n.NoteDeleted, "link_deleted": n.LinkDeleted, "deleted_at": n.DeletedAt})
	return string(data)
}
func (r *Notes) Change(ctx context.Context, campaign, id, actor int64, action string, c models.NoteChange) (models.CampaignNote, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result models.CampaignNote
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "campaign_note.go.Change")
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s'`); err != nil {
		return result, err
	}
	// Source imports and edits share a lock order. Imports never overwrite edits.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock_shared(617230419)"); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT snapshot_id FROM legacy.current_snapshot FOR SHARE"); err != nil {
		return result, err
	}
	p, err := noteCampaign(ctx, tx, campaign)
	if err != nil {
		return result, err
	}
	if p.RowStatus != 1 {
		return result, services.ErrDeleted
	}
	before := "{}"
	if action == "created" {
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,617230420))`, c.RequestKey); err != nil {
			return result, err
		}
		var previousCampaign, previousActor int64
		var previousBody string
		err = tx.QueryRowContext(ctx, `SELECT n.id,n.created_by,a.campaign_id,a.after_state->>'body' FROM campaign.notes n JOIN campaign.note_audit a ON a.note_id=n.id AND a.action='created' WHERE n.request_key=$1`, c.RequestKey).Scan(&id, &previousActor, &previousCampaign, &previousBody)
		if err == nil {
			if previousCampaign != campaign || previousActor != actor || previousBody != c.Body {
				return result, services.ErrConflict
			}
			result, err = readNote(ctx, tx, campaign, id)
			if err != nil {
				return result, err
			}
			return result, tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		if err = tx.QueryRowContext(ctx, `INSERT INTO campaign.notes(body,created_by,created_at,request_key) VALUES($1,$2,clock_timestamp(),$3) RETURNING id`, c.Body, actor, c.RequestKey).Scan(&id); err != nil {
			return result, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO campaign.note_links(note_id,campaign_id) VALUES($1,$2)", id, campaign); err != nil {
			return result, err
		}
	} else {
		var locked int64
		if err = tx.QueryRowContext(ctx, `SELECT n.id FROM campaign.notes n WHERE n.id=$2 AND EXISTS(SELECT 1 FROM campaign.note_links l WHERE l.note_id=n.id AND l.campaign_id=$1) FOR UPDATE`, campaign, id).Scan(&locked); err != nil {
			return result, err
		}
		old, e := readNote(ctx, tx, campaign, id)
		if e != nil {
			return result, e
		}
		if old.Revision != c.Revision {
			return result, services.ErrConflict
		}
		if old.Shared {
			return result, services.ErrConflict
		}
		if action == "updated" && old.IsDeleted {
			return result, services.ErrDeleted
		}
		if (action == "updated" && old.Body == c.Body) || (action == "deleted" && old.IsDeleted) || (action == "restored" && !old.IsDeleted) {
			return old, tx.Commit()
		}
		before = noteState(old)
		if action == "updated" {
			_, err = tx.ExecContext(ctx, `UPDATE campaign.notes SET body=$1,revision=revision+1,updated_by=$2,updated_at=clock_timestamp() WHERE id=$3`, c.Body, actor, id)
		} else {
			deleted := action == "deleted"
			_, err = tx.ExecContext(ctx, `UPDATE campaign.notes SET is_deleted=$1,deleted_at=CASE WHEN $1 THEN clock_timestamp() END,revision=revision+1,updated_by=$2,updated_at=clock_timestamp() WHERE id=$3`, deleted, actor, id)
			if err == nil && action == "restored" {
				_, err = tx.ExecContext(ctx, "UPDATE campaign.note_links SET is_deleted=false WHERE note_id=$1 AND campaign_id=$2", id, campaign)
			}
		}
		if err != nil {
			return result, err
		}
	}
	result, err = readNote(ctx, tx, campaign, id)
	if err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO campaign.note_audit(note_id,campaign_id,revision,action,actor_id,before_state,after_state) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, campaign, result.Revision, action, actor, before, noteState(result)); err != nil {
		return result, err
	}
	var owner, csr int64
	if err = tx.QueryRowContext(ctx, `SELECT coalesce(p.owner_id,0),coalesce(p.csr_id,0) FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=$1`, campaign).Scan(&owner, &csr); err != nil {
		return result, err
	}
	label := map[string]string{"created": "added", "updated": "updated", "deleted": "deleted", "restored": "restored"}[action]
	// Note content stays in its authorized record/history, out of inbox previews.
	if _, err = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("campaign:note:%d:%d", id, result.Revision), EventType: "campaign_note_" + action, Category: "sales", SubjectType: "proposal", SubjectID: campaign, CampaignID: campaign, ActorID: actor, Title: "Campaign note " + label, Summary: p.DisplayName(), Metadata: map[string]any{"proposalTitle": p.DisplayName(), "noteId": id}, RelatedLegacyUsers: []int64{owner, csr}}); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
func (r *Notes) History(ctx context.Context, campaign, id int64, page int) (models.AuditHistory, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	h := models.AuditHistory{Items: []models.AuditEvent{}, Page: page, PageSize: 50}
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_note.go.History")
	if err != nil {
		return h, err
	}
	defer tx.Rollback()
	if _, err = readNote(ctx, tx, campaign, id); err != nil {
		return h, err
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM campaign.note_audit WHERE campaign_id=$1 AND note_id=$2", campaign, id).Scan(&h.Total); err != nil {
		return h, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id,a.revision,a.action,a.actor_id,concat_ws(' ',u.firstname,u.lastname),a.created_at,a.before_state,a.after_state FROM campaign.note_audit a JOIN users u ON u.id=a.actor_id WHERE a.campaign_id=$1 AND a.note_id=$2 ORDER BY a.id DESC LIMIT 50 OFFSET $3`, campaign, id, (page-1)*50)
	if err != nil {
		return h, err
	}
	for rows.Next() {
		var e models.AuditEvent
		if err = rows.Scan(&e.ID, &e.Revision, &e.Action, &e.ActorID, &e.ActorName, &e.CreatedAt, &e.Before, &e.After); err != nil {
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
