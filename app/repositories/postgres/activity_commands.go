package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"sort"
	"time"

	"github.com/lib/pq"
)

func ensureActivityPrincipal(ctx context.Context, tx *sql.Tx, user int64) (int64, error) {
	var name string
	if err := tx.QueryRowContext(ctx, `SELECT concat_ws(' ',firstname,lastname) FROM users WHERE id=$1 FOR UPDATE`, user).Scan(&name); err != nil {
		return 0, err
	}
	var principal int64
	err := tx.QueryRowContext(ctx, "SELECT principal_id FROM activity.account_links WHERE user_id=$1", user).Scan(&principal)
	if err == nil {
		return principal, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err = tx.QueryRowContext(ctx, "INSERT INTO activity.principals(display_name) VALUES($1) RETURNING id", name).Scan(&principal); err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO activity.account_links(user_id,principal_id,linked_by) VALUES($1,$2,$1)", user, principal); err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO activity.preference_sets(principal_id) VALUES($1)", principal)
	return principal, err
}
func readActivitySettings(ctx context.Context, tx *sql.Tx, user int64) (models.NotificationSettings, error) {
	p := models.NotificationSettings{Revision: 1, DefaultScope: "related", Overrides: map[string]string{}, Catalog: []models.ActivityOption{}}
	var principal int64
	err := tx.QueryRowContext(ctx, `SELECT p.id,p.legacy_user_id IS NOT NULL,s.revision,s.default_scope FROM activity.account_links l JOIN activity.principals p ON p.id=l.principal_id JOIN activity.preference_sets s ON s.principal_id=p.id WHERE l.user_id=$1`, user).Scan(&principal, &p.LegacyLinked, &p.Revision, &p.DefaultScope)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT event_type,scope FROM activity.preferences WHERE principal_id=$1", principal)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			return p, err
		}
		p.Overrides[key] = value
	}
	return p, rows.Err()
}
func (r *Activity) Settings(ctx context.Context, user int64) (models.NotificationSettings, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, user, "activity_commands.go.Settings")
	if err != nil {
		return models.NotificationSettings{}, err
	}
	defer tx.Rollback()
	p, err := readActivitySettings(ctx, tx, user)
	if err != nil {
		return p, err
	}
	if err = tx.Commit(); err != nil {
		return p, err
	}
	catalog, err := r.Catalog(ctx)
	p.Catalog = catalog.Events
	return p, err
}
func (r *Activity) SaveSettings(ctx context.Context, user int64, c models.NotificationChanges) (models.NotificationSettings, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result models.NotificationSettings
	tx, err := beginTrackedTx(ctx, r.db, nil, user, "activity_commands.go.SaveSettings")
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	principal, err := ensureActivityPrincipal(ctx, tx, user)
	if err != nil {
		return result, err
	}
	var revision int64
	if err = tx.QueryRowContext(ctx, "SELECT revision FROM activity.preference_sets WHERE principal_id=$1 FOR UPDATE", principal).Scan(&revision); err != nil {
		return result, err
	}
	if revision != c.Revision {
		return result, services.ErrConflict
	}
	before, err := readActivitySettings(ctx, tx, user)
	if err != nil {
		return result, err
	}
	for key, value := range c.Overrides {
		var allowed bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM activity.event_types WHERE code=$1 AND configurable)", key).Scan(&allowed); err != nil {
			return result, err
		}
		if !allowed {
			return result, services.ErrInvalidFilter
		}
		if value == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM activity.preferences WHERE principal_id=$1 AND event_type=$2", principal, key)
		} else {
			_, err = tx.ExecContext(ctx, "INSERT INTO activity.preferences(principal_id,event_type,scope) VALUES($1,$2,$3) ON CONFLICT(principal_id,event_type) DO UPDATE SET scope=EXCLUDED.scope", principal, key, *value)
		}
		if err != nil {
			return result, err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE activity.preference_sets SET default_scope=$1 WHERE principal_id=$2", c.DefaultScope, principal); err != nil {
		return result, err
	}
	after, err := readActivitySettings(ctx, tx, user)
	if err != nil {
		return result, err
	}
	oldJSON, _ := json.Marshal(before)
	newJSON, _ := json.Marshal(after)
	if string(oldJSON) != string(newJSON) {
		if _, err = tx.ExecContext(ctx, "UPDATE activity.preference_sets SET revision=revision+1,updated_at=clock_timestamp(),updated_by=$1 WHERE principal_id=$2", user, principal); err != nil {
			return result, err
		}
		after.Revision++
		newJSON, _ = json.Marshal(after)
		if _, err = tx.ExecContext(ctx, "INSERT INTO activity.settings_audit(principal_id,actor_id,revision,before_state,after_state) VALUES($1,$2,$3,$4,$5)", principal, user, after.Revision, string(oldJSON), string(newJSON)); err != nil {
			return result, err
		}
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	catalog, err := r.Catalog(ctx)
	after.Catalog = catalog.Events
	return after, err
}
func (r *Activity) MarkRead(ctx context.Context, user int64, ids []int64, through int64) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, user, "activity_commands.go.MarkRead")
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var principal int64
	err = tx.QueryRowContext(ctx, "SELECT principal_id FROM activity.account_links WHERE user_id=$1", user).Scan(&principal)
	if errors.Is(err, sql.ErrNoRows) {
		if len(ids) > 0 {
			return 0, services.ErrNotFound
		}
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if len(ids) > 0 {
		var owned int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM activity.notifications WHERE principal_id=$1 AND id=ANY($2)", principal, pq.Array(ids)).Scan(&owned); err != nil {
			return 0, err
		}
		if owned != len(ids) {
			return 0, services.ErrNotFound
		}
		_, err = tx.ExecContext(ctx, "UPDATE activity.notifications SET is_read=true,read_at=clock_timestamp() WHERE principal_id=$1 AND id=ANY($2) AND NOT is_read", principal, pq.Array(ids))
	} else if through > 0 {
		_, err = tx.ExecContext(ctx, "UPDATE activity.notifications SET is_read=true,read_at=clock_timestamp() WHERE principal_id=$1 AND id<=$2 AND NOT is_read", principal, through)
	}
	if err != nil {
		return 0, err
	}
	var unread int64
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM activity.notifications WHERE principal_id=$1 AND NOT is_read", principal).Scan(&unread); err != nil {
		return 0, err
	}
	return unread, tx.Commit()
}

// PublishActivity is the PostgreSQL adapter for the transaction-owned publishing
// port. Events and recipients cannot commit separately from the business change.
func PublishActivity(ctx context.Context, tx *sql.Tx, d models.ActivityDraft) (int64, error) {
	metadata, err := json.Marshal(d.Metadata)
	if err != nil {
		return 0, err
	}
	var event int64
	err = tx.QueryRowContext(ctx, `INSERT INTO activity.events(operation_key,source_snapshot_id,event_type,category,severity,occurred_at,occurred_raw,actor_type,actor_account_id,actor_label,subject_type,subject_id,campaign_id,title,summary,metadata,batch_count)
 SELECT $1,(SELECT snapshot_id FROM legacy.current_snapshot),$2,$3,'info',clock_timestamp(),to_char(clock_timestamp() AT TIME ZONE 'America/New_York','YYYY-MM-DD HH24:MI:SS'),'user',$4,concat_ws(' ',u.firstname,u.lastname),$5,$6,NULLIF($7,0),$8,$9,$10,1 FROM users u WHERE u.id=$4
 ON CONFLICT(operation_key) DO NOTHING RETURNING id`, d.OperationKey, d.EventType, d.Category, d.ActorID, d.SubjectType, d.SubjectID, d.CampaignID, d.Title, d.Summary, string(metadata)).Scan(&event)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, "SELECT id FROM activity.events WHERE operation_key=$1", d.OperationKey).Scan(&event)
		return event, err
	}
	if err != nil {
		return 0, err
	}
	for relation, ref := range map[string]struct {
		kind string
		id   int64
	}{"subject": {d.SubjectType, d.SubjectID}, "campaign": {"proposal", d.CampaignID}} {
		if ref.id <= 0 {
			continue
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO activity.entities(kind,source_id) VALUES($1,$2) ON CONFLICT DO NOTHING", ref.kind, ref.id); err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO activity.event_entities(event_id,relation,entity_id) SELECT $1,$2,id FROM activity.entities WHERE kind=$3 AND source_id=$4", event, relation, ref.kind, ref.id); err != nil {
			return 0, err
		}
	}
	if len(d.DirectAccounts) > 0 {
		sort.Slice(d.DirectAccounts, func(i, j int) bool { return d.DirectAccounts[i] < d.DirectAccounts[j] })
		for _, id := range d.DirectAccounts {
			if _, err = ensureActivityPrincipal(ctx, tx, id); err != nil {
				return 0, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO activity.notifications(principal_id,event_id)
 SELECT p.id,$1 FROM activity.principals p JOIN activity.account_links l ON l.principal_id=p.id JOIN users u ON u.id=l.user_id JOIN roles r ON r.id=u.role_id
 LEFT JOIN activity.preference_sets s ON s.principal_id=p.id LEFT JOIN activity.preferences ep ON ep.principal_id=p.id AND ep.event_type=$2
 WHERE u.active AND r.name='admin' AND u.id<>$3 AND (
 (coalesce(cardinality($5::bigint[]),0)>0 AND u.id=ANY($5)) OR
 (coalesce(cardinality($5::bigint[]),0)=0 AND (coalesce(ep.scope,s.default_scope,'related')='all' OR (coalesce(ep.scope,s.default_scope,'related')='related' AND p.legacy_user_id=ANY($4::bigint[])))))
 ON CONFLICT DO NOTHING`, event, d.EventType, d.ActorID, pq.Array(d.RelatedLegacyUsers), pq.Array(d.DirectAccounts))
	return event, err
}
func (r *Activity) Share(ctx context.Context, actor, event int64, users []int64) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, nil, actor, "activity_commands.go.Share")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var valid int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=ANY($1) AND u.active AND r.name='admin'`, pq.Array(users)).Scan(&valid); err != nil {
		return err
	}
	unique := map[int64]bool{}
	for _, id := range users {
		unique[id] = true
	}
	if valid != len(unique) {
		return services.ErrForbidden
	}
	var draft models.ActivityDraft
	var originalTitle string
	if err = tx.QueryRowContext(ctx, "SELECT subject_type,coalesce(subject_id,0),coalesce(campaign_id,0),title FROM activity.events WHERE id=$1", event).Scan(&draft.SubjectType, &draft.SubjectID, &draft.CampaignID, &originalTitle); err != nil {
		return services.ErrNotFound
	}
	// A repeat share to the same recipient is idempotent, including retries after
	// the request completed. Recipient sets are stable sorted operation identities.
	recipients := []int64{}
	for id := range unique {
		recipients = append(recipients, id)
	}
	sort.Slice(recipients, func(i, j int) bool { return recipients[i] < recipients[j] })
	draft.ActorID = actor
	draft.EventType = "activity_shared"
	draft.Category = "sales"
	draft.Title = "Shared activity"
	draft.Summary = originalTitle
	draft.Metadata = map[string]any{"originalTitle": originalTitle, "originalEventId": event}
	draft.DirectAccounts = recipients
	draft.OperationKey = fmt.Sprintf("share:%d:%d:%v", actor, event, recipients)
	if _, err = PublishActivity(ctx, tx, draft); err != nil {
		return err
	}
	return tx.Commit()
}

// LinkLegacyProfile explicitly adopts a reviewed staff notification identity;
// it never grants account roles, credentials or vendor membership.
func (r *Activity) LinkLegacyProfile(ctx context.Context, user, legacy int64) error {
	tx, err := beginTrackedTx(ctx, r.db, nil, user, "activity_commands.go.LinkLegacyProfile")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var email string
	if err = tx.QueryRowContext(ctx, `SELECT lower(trim(u.email)) FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=$1 AND u.active AND r.name='admin' FOR UPDATE OF u`, user).Scan(&email); err != nil {
		return err
	}
	var principal int64
	if err = tx.QueryRowContext(ctx, "SELECT id FROM activity.principals WHERE legacy_user_id=$1 AND lower(trim(legacy_email))=$2", legacy, email).Scan(&principal); err != nil {
		return services.ErrNotFound
	}
	var existing int64
	err = tx.QueryRowContext(ctx, "SELECT principal_id FROM activity.account_links WHERE user_id=$1", user).Scan(&existing)
	if err == nil {
		if existing != principal {
			return services.ErrConflict
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO activity.account_links(user_id,principal_id,linked_by) VALUES($1,$2,$1)", user, principal); err != nil {
		return err
	}
	return tx.Commit()
}
