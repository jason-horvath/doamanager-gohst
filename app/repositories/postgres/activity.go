package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

type Activity struct{ db *sql.DB }

func NewActivity(db *sql.DB) *Activity { return &Activity{db} }

const activityColumns = `coalesce(e.id,0),e.legacy_event_id,coalesce(e.event_type,''),coalesce(t.label,'Historical notification'),coalesce(e.category,''),coalesce(e.severity,''),e.occurred_at,coalesce(e.occurred_raw,''),coalesce(e.actor_type,''),coalesce(e.actor_label,''),e.actor_legacy_user_id,e.actor_account_id,e.actor_contact_id,e.actor_company_id,coalesce(e.subject_type,''),e.subject_id,e.campaign_id,e.vendor_id,e.agency_id,e.board_id,e.document_id,coalesce(e.title,'Unavailable historical event'),coalesce(e.summary,''),coalesce(e.batch_count,1),(e.metadata IS NOT NULL OR coalesce(e.metadata_raw,'')=''),e.metadata,coalesce(e.thumbnail_source,''),`
const activityEnrichment = `jsonb_build_object(
 'campaign',CASE WHEN p.id IS NOT NULL THEN jsonb_build_object('name',p.name,'client',client.name,'client_id',p.client_id::text,'agency',agency.name,'agency_id',p.agency_id::text,'owner',owner.name,'csr',csr.name,'start',p.start_raw,'end',p.end_raw) END,
 'board',CASE WHEN b.id IS NOT NULL THEN jsonb_build_object('id',b.id,'unit',b.unit_number,'name',b.name,'vendor',vendor.name,'market',b.market,'format',b.media_type,'address',b.address,'city',b.city,'state',b.state,'latitude',b.latitude::text,'longitude',b.longitude::text,'height',b.height::text,'width',b.width::text) END,
 'document',CASE WHEN doc.id IS NOT NULL THEN jsonb_build_object('title',doc.title,'name',doc.original_name,'path',doc.path,'size',doc.size::text,'mime',doc.mime,'created',doc.created_raw) END,
 'order',CASE WHEN io.id IS NOT NULL THEN jsonb_build_object('number',io.contract_number,'version',io.version,'total',io.total_cost,'vendor',io.vendor_name,'date',io.contract_date) END,
 'pop',CASE WHEN pop.id IS NOT NULL THEN jsonb_build_object('row_status',pop.row_status::text,'reviewer_id',pop.processed_by::text,'reviewer',reviewer.name,'processed',pop.processed_raw) END,
 'task',CASE WHEN task.id IS NOT NULL THEN jsonb_build_object('description',task.description,'due',task.due_raw,'completed',task.completed_raw) END
)`
const activityJoins = ` LEFT JOIN activity.event_types t ON t.code=e.event_type
 LEFT JOIN readmodel.effective_campaigns p ON p.snapshot_id=e.source_snapshot_id AND p.id=e.campaign_id
 LEFT JOIN directory_companies client ON client.id=p.client_id
 LEFT JOIN directory_companies agency ON agency.id=p.agency_id
 LEFT JOIN readmodel.campaign_people owner ON owner.snapshot_id=p.snapshot_id AND owner.id=p.owner_id
 LEFT JOIN readmodel.campaign_people csr ON csr.snapshot_id=p.snapshot_id AND csr.id=p.csr_id
 LEFT JOIN readmodel.inventory b ON b.snapshot_id=e.source_snapshot_id AND b.id=coalesce(nullif(e.board_id,0),CASE WHEN e.subject_type='billboard' THEN e.subject_id END)
 LEFT JOIN directory_companies vendor ON vendor.id=b.company_id
 LEFT JOIN readmodel.activity_documents doc ON doc.snapshot_id=e.source_snapshot_id AND doc.id=coalesce(nullif(e.document_id,0),CASE WHEN e.subject_type='document' THEN e.subject_id END)
 LEFT JOIN readmodel.activity_orders io ON io.snapshot_id=e.source_snapshot_id AND e.subject_type='insertion_order' AND io.id=e.subject_id
 LEFT JOIN readmodel.activity_pop pop ON pop.snapshot_id=e.source_snapshot_id AND e.subject_type='proposal_pop' AND pop.id=e.subject_id
 LEFT JOIN readmodel.campaign_people reviewer ON reviewer.snapshot_id=pop.snapshot_id AND reviewer.id=pop.processed_by
 LEFT JOIN readmodel.activity_tasks task ON task.snapshot_id=e.source_snapshot_id AND e.subject_type='proposal_activity' AND task.id=e.subject_id `

func scanActivity(row scanner) (models.ActivityEvent, error) {
	var e models.ActivityEvent
	var metadata []byte
	err := row.Scan(&e.ID, &e.LegacyID, &e.EventType, &e.EventLabel, &e.Category, &e.Severity, &e.OccurredAt, &e.OccurredRaw, &e.ActorType, &e.ActorLabel, &e.ActorLegacyID, &e.ActorAccountID, &e.ActorContactID, &e.ActorCompanyID, &e.SubjectType, &e.SubjectID, &e.CampaignID, &e.VendorID, &e.AgencyID, &e.BoardID, &e.DocumentID, &e.Title, &e.Summary, &e.BatchCount, &e.MetadataValid, &metadata, &e.ThumbnailSource, &e.Enrichment, &e.NotificationID, &e.IsRead)
	e.SourceMetadata = metadata
	return e, err
}
func activityWhere(f models.ActivityFilter, user int64) (string, []any, error) {
	args := []any{}
	parts := []string{"true"}
	add := func(clause string, value any) {
		args = append(args, value)
		parts = append(parts, fmt.Sprintf(clause, len(args)))
	}
	if f.BeforeID > 0 {
		add("e.id<$%d", f.BeforeID)
	}
	switch f.Category {
	case "", "all":
	case "mine":
		add("EXISTS(SELECT 1 FROM activity.notifications n JOIN activity.account_links l ON l.principal_id=n.principal_id WHERE n.event_id=e.id AND l.user_id=$%d)", user)
	case "system":
		parts = append(parts, "(e.category='system' OR e.actor_type='system')")
	default:
		add("e.category=$%d", f.Category)
	}
	if f.EventType != "" {
		add("e.event_type=$%d", f.EventType)
	}
	if f.CampaignID > 0 {
		add("e.campaign_id=$%d", f.CampaignID)
	}
	if f.EntityKind != "" {
		if f.EntityID == nil {
			add("EXISTS(SELECT 1 FROM activity.event_entities er JOIN activity.entities en ON en.id=er.entity_id WHERE er.event_id=e.id AND en.kind=$%d)", f.EntityKind)
		} else {
			args = append(args, f.EntityKind, *f.EntityID)
			parts = append(parts, fmt.Sprintf("EXISTS(SELECT 1 FROM activity.event_entities er JOIN activity.entities en ON en.id=er.entity_id WHERE er.event_id=e.id AND en.kind=$%d AND en.source_id=$%d)", len(args)-1, len(args)))
		}
	}
	if f.ActorType != "" {
		add("e.actor_type=$%d", f.ActorType)
	}
	if f.Actor != "" {
		pair := strings.SplitN(f.Actor, ":", 2)
		if len(pair) != 2 {
			return "", nil, services.ErrInvalidFilter
		}
		id, err := strconv.ParseInt(pair[1], 10, 64)
		if err != nil {
			return "", nil, services.ErrInvalidFilter
		}
		switch pair[0] {
		case "legacy":
			add("e.actor_legacy_user_id=$%d", id)
		case "account":
			add("e.actor_account_id=$%d", id)
		case "contact":
			add("e.actor_contact_id=$%d", id)
		default:
			return "", nil, services.ErrInvalidFilter
		}
	}
	if f.Query != "" {
		add("concat_ws(' ',e.title,e.summary,e.actor_label) ILIKE $%d", literalSearch(f.Query))
	}
	if f.Date != "" {
		add("e.occurred_at>=($%d::date::timestamp AT TIME ZONE 'America/New_York')", f.Date)
		add("e.occurred_at<(($%d::date+1)::timestamp AT TIME ZONE 'America/New_York')", f.Date)
	}
	if f.Context == "rfp" {
		parts = append(parts, "e.event_type IN('proposal_won','vendor_custom_spec_sheet_uploaded','vendor_hold_response_submitted','vendor_missing_inventory_completed','vendor_response_submitted','vendor_response_declined')")
	}
	if f.Context == "contracts" {
		parts = append(parts, "e.event_type IN('insertion_order_generated','insertion_order_vendor_signed','insertion_order_internal_signed')")
	}
	return strings.Join(parts, " AND "), args, nil
}
func (r *Activity) List(ctx context.Context, f models.ActivityFilter, user int64) (models.ActivityPage, error) {
	p := models.ActivityPage{Items: []models.ActivityEvent{}, Filter: f}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	where, args, err := activityWhere(f, user)
	if err != nil {
		return p, err
	}
	args = append(args, f.Limit+1)
	rows, err := r.db.QueryContext(ctx, `WITH selected AS(SELECT e.* FROM activity.events e WHERE `+where+fmt.Sprintf(" ORDER BY e.id DESC LIMIT $%d) ", len(args))+"SELECT "+activityColumns+activityEnrichment+",0::bigint,true FROM selected e"+activityJoins+" ORDER BY e.id DESC", args...)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		e, err := scanActivity(rows)
		if err != nil {
			rows.Close()
			return p, err
		}
		p.Items = append(p.Items, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return p, err
	}
	if len(p.Items) > f.Limit {
		p.HasMore = true
		p.Items = p.Items[:f.Limit]
	}
	if len(p.Items) > 0 {
		p.NextID = p.Items[len(p.Items)-1].ID
	}
	p.Catalog, err = r.Catalog(ctx)
	return p, err
}
func (r *Activity) Event(ctx context.Context, id int64) (models.ActivityEvent, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return scanActivity(r.db.QueryRowContext(ctx, "SELECT "+activityColumns+activityEnrichment+",0::bigint,true FROM activity.events e"+activityJoins+" WHERE e.id=$1", id))
}
func (r *Activity) Catalog(ctx context.Context) (models.ActivityCatalog, error) {
	c := models.ActivityCatalog{Events: []models.ActivityOption{}, Entities: []models.ActivityOption{}, Actors: []models.ActivityOption{}}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	rows, err := r.db.QueryContext(ctx, `SELECT t.code,t.label,t.category,coalesce(n.total,0),t.configurable FROM activity.event_types t LEFT JOIN (SELECT event_type,count(*) total FROM activity.events GROUP BY event_type)n ON n.event_type=t.code ORDER BY t.category,t.label,t.code`)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var o models.ActivityOption
		if err = rows.Scan(&o.Code, &o.Label, &o.Category, &o.Count, &o.Configurable); err != nil {
			rows.Close()
			return c, err
		}
		c.Events = append(c.Events, o)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return c, err
	}
	rows, err = r.db.QueryContext(ctx, `SELECT t.code,t.label,coalesce(n.total,0) FROM activity.entity_types t LEFT JOIN (SELECT en.kind,count(DISTINCT er.event_id) total FROM activity.event_entities er JOIN activity.entities en ON en.id=er.entity_id GROUP BY en.kind)n ON n.kind=t.code ORDER BY t.label,t.code`)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var o models.ActivityOption
		if err = rows.Scan(&o.Code, &o.Label, &o.Count); err != nil {
			rows.Close()
			return c, err
		}
		c.Entities = append(c.Entities, o)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return c, err
	}
	rows, err = r.db.QueryContext(ctx, `SELECT actor, max(actor_label),count(*) FROM(SELECT CASE WHEN actor_account_id IS NOT NULL THEN 'account:'||actor_account_id WHEN actor_type='contact' AND actor_contact_id IS NOT NULL THEN 'contact:'||actor_contact_id WHEN actor_legacy_user_id IS NOT NULL THEN 'legacy:'||actor_legacy_user_id END actor,actor_label FROM activity.events)e WHERE actor IS NOT NULL GROUP BY actor ORDER BY max(actor_label),actor`)
	if err != nil {
		return c, err
	}
	for rows.Next() {
		var o models.ActivityOption
		if err = rows.Scan(&o.Code, &o.Label, &o.Count); err != nil {
			rows.Close()
			return c, err
		}
		c.Actors = append(c.Actors, o)
	}
	err = rows.Err()
	rows.Close()
	return c, err
}
func (r *Activity) Inbox(ctx context.Context, user, before int64, limit int) (models.NotificationInbox, error) {
	p := models.NotificationInbox{Items: []models.ActivityEvent{}}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, err := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, user, "activity.go.Inbox")
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE NOT is_read),coalesce(max(n.id),0) FROM activity.notifications n JOIN activity.account_links l ON l.principal_id=n.principal_id WHERE l.user_id=$1`, user).Scan(&p.Unread, &p.ThroughID); err != nil {
		return p, err
	}
	rows, err := tx.QueryContext(ctx, `WITH selected AS(SELECT n.* FROM activity.notifications n JOIN activity.account_links l ON l.principal_id=n.principal_id WHERE l.user_id=$1 AND ($2::bigint=0 OR n.id<$2) ORDER BY n.id DESC LIMIT $3)
 SELECT `+activityColumns+activityEnrichment+`,n.id,n.is_read FROM selected n LEFT JOIN activity.events e ON e.id=n.event_id`+activityJoins+` ORDER BY n.id DESC`, user, before, limit+1)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		e, err := scanActivity(rows)
		if err != nil {
			rows.Close()
			return p, err
		}
		p.Items = append(p.Items, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return p, err
	}
	if len(p.Items) > limit {
		p.HasMore = true
		p.Items = p.Items[:limit]
	}
	if len(p.Items) > 0 {
		p.NextID = p.Items[len(p.Items)-1].NotificationID
	}
	return p, tx.Commit()
}
func (r *Activity) Users(ctx context.Context) ([]models.ActivityUser, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	items := []models.ActivityUser{}
	rows, err := r.db.QueryContext(ctx, `SELECT u.id,concat_ws(' ',u.firstname,u.lastname) FROM users u JOIN roles r ON r.id=u.role_id WHERE u.active AND r.name='admin' ORDER BY u.firstname,u.lastname,u.id LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u models.ActivityUser
		if err = rows.Scan(&u.ID, &u.Name); err != nil {
			return nil, err
		}
		items = append(items, u)
	}
	return items, rows.Err()
}

// Counts does not load event context or touch files; the bell polls this small projection.
func (r *Activity) Counts(ctx context.Context, user int64) (models.NotificationInbox, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var p models.NotificationInbox
	err := r.db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE NOT is_read),coalesce(max(n.id),0) FROM activity.notifications n JOIN activity.account_links l ON l.principal_id=n.principal_id WHERE l.user_id=$1`, user).Scan(&p.Unread, &p.ThroughID)
	return p, err
}
