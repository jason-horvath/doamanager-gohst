package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

type Documents struct{ db *sql.DB }

func NewDocuments(db *sql.DB) *Documents { return &Documents{db} }
func documentAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile, campaign, company int64, write bool) (models.Campaign, bool, error) {
	p, e := flightCampaign(ctx, tx, campaign, write)
	if e != nil {
		return p, false, e
	}
	if company == 0 {
		var valid bool
		e = tx.QueryRowContext(ctx, `SELECT u.active AND role.name='admin' AND u.auth_version=$2 FROM users u JOIN roles role ON role.id=u.role_id WHERE u.id=$1 FOR SHARE OF u`, a.ID, a.AuthVersion).Scan(&valid)
		if e != nil {
			return p, false, e
		}
		if !valid {
			return p, false, services.ErrForbidden
		}
		return p, p.RowStatus == 1, nil
	}
	if a.Role != "vendor" {
		return p, false, services.ErrForbidden
	}
	if _, e = authorizeRFP(ctx, tx, a, company, write); e != nil {
		return p, false, e
	}
	if p.RowStatus != 1 || p.HideFromVendors == 1 {
		return p, false, services.ErrNotFound
	}
	// A published confirmation round also grants scoped supporting-document
	// access. Historical rounds remain readable; new uploads need a live task.
	var confirmationTask, confirmationWritable bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM confirmation.requests WHERE campaign_id=$1 AND company_id=$2),EXISTS(SELECT 1 FROM confirmation.targets t JOIN confirmation.requests r ON r.id=t.request_id JOIN readmodel.inventory b ON b.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)AND b.id=t.unit_id AND b.company_id=t.company_id AND b.row_status=1 WHERE t.campaign_id=$1 AND t.company_id=$2 AND t.state IN('pending','accepted','backup')AND r.response_due>clock_timestamp()AT TIME ZONE 'America/New_York')`, campaign, company).Scan(&confirmationTask, &confirmationWritable); e != nil {
		return p, false, e
	}
	if confirmationTask && (!write || confirmationWritable) {
		return p, confirmationWritable, nil
	}
	var state string
	e = tx.QueryRowContext(ctx, `SELECT state FROM rfp.requests q WHERE q.campaign_id=$1 AND q.company_id=$2 AND q.native AND q.state<>'cancelled' AND EXISTS(SELECT 1 FROM rfp.request_recipients r WHERE r.request_id=q.id) FOR SHARE`, campaign, company).Scan(&state)
	if e != nil {
		return p, false, e
	}
	if write && state == "declined" {
		return p, false, &services.ValidationError{Fields: map[string]string{"_form": "Supporting uploads are closed for a declined response."}}
	}
	return p, state != "declined", nil
}
func (r *Documents) Access(ctx context.Context, a models.StaffProfile, campaign, company int64, write bool) (bool, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_document.go.Access")
	if e != nil {
		return false, e
	}
	defer tx.Rollback()
	_, can, e := documentAccess(ctx, tx, a, campaign, company, write)
	if e != nil {
		return false, e
	}
	return can, tx.Commit()
}

const documentColumns = `d.id,d.legacy_id,d.revision,d.data,d.is_deleted,links.deleted,links.supporting,links.has_campaign_link,links.campaign_link_deleted,
 EXISTS(SELECT 1 FROM documents.links other WHERE other.document_id=d.id AND NOT(other.owner_type IN(2,6) AND other.owner_id=$1)),
 coalesce(c.name,''),coalesce(t.data->>'content','Unknown type'),coalesce(nullif(concat_ws(' ',u.firstname,u.lastname),''),person.name,CASE WHEN coalesce(d.data->>'userId','0')<>'0' THEN 'Legacy user #'||(d.data->>'userId') ELSE 'Unknown author' END),coalesce(ct.first_name||' '||ct.last_name,''),
 f.id,f.storage_key,f.name,f.mime,f.size,f.digest,f.created_at`

// Start with the indexed owner links, then deduplicate the document. An owner
// may have multiple links, and deleting one association must not leak another.
const documentFrom = `(SELECT document_id,bool_and(is_deleted) deleted,(count(*) FILTER(WHERE owner_type=6)>0 AND count(*) FILTER(WHERE owner_type=2 AND NOT is_deleted)=0) supporting,bool_or(owner_type=2) has_campaign_link,coalesce(bool_and(is_deleted) FILTER(WHERE owner_type=2),false) campaign_link_deleted FROM documents.links WHERE owner_id=$1 AND owner_type IN(2,6) AND ($2::bigint=0 OR owner_type=6 AND vendor_id=$2 OR owner_type=2) GROUP BY document_id) links
 JOIN documents.records d ON d.id=links.document_id JOIN documents.files f ON f.id=d.current_file
 LEFT JOIN crm.companies c ON c.id=nullif(d.data->>'companyId','')::bigint
 LEFT JOIN documents.import imp ON true LEFT JOIN documents.source t ON t.snapshot_id=imp.snapshot_id AND t.source_table='lu_documenttype' AND t.source_id=nullif(d.data->>'documentTypeId','')::bigint
 LEFT JOIN users u ON u.id=d.created_by LEFT JOIN legacy.current_snapshot snap ON true LEFT JOIN readmodel.campaign_people person ON person.snapshot_id=snap.snapshot_id AND person.id=nullif(d.data->>'userId','')::bigint
 LEFT JOIN crm.contacts ct ON ct.id=nullif(d.data->>'contactId','')::bigint`
const documentVisibility = `($2::bigint=0 OR NOT d.is_deleted AND EXISTS(SELECT 1 FROM documents.links v WHERE v.document_id=d.id AND v.owner_id=$1 AND NOT v.is_deleted AND (v.owner_type=6 AND v.vendor_id=$2 OR v.owner_type=2 AND d.data->>'documentTypeId'='10')))`

func scanDocument(row scanner, campaign int64) (models.CampaignDocument, error) {
	d := models.CampaignDocument{CampaignID: campaign}
	e := row.Scan(&d.ID, &d.LegacyID, &d.Revision, &d.Data, &d.Deleted, &d.LinkDeleted, &d.Supporting, &d.HasCampaignLink, &d.CampaignLinkDeleted, &d.Shared, &d.Company, &d.TypeName, &d.Author, &d.Contact, &d.File.ID, &d.File.StorageKey, &d.File.Name, &d.File.MIME, &d.File.Size, &d.File.Digest, &d.File.CreatedAt)
	d.Values = contractValues(d.Data)
	return d, e
}
func readDocument(ctx context.Context, tx *sql.Tx, campaign, company, id int64) (models.CampaignDocument, error) {
	return scanDocument(tx.QueryRowContext(ctx, `SELECT `+documentColumns+` FROM `+documentFrom+` WHERE d.id=$3 AND `+documentVisibility, campaign, company, id), campaign)
}
func documentOptions(ctx context.Context, tx *sql.Tx, p models.Campaign, d *models.CampaignDocuments) error {
	rows, e := tx.QueryContext(ctx, `SELECT source_id::text,data->>'content' FROM documents.source WHERE source_table='lu_documenttype' AND snapshot_id=(SELECT snapshot_id FROM documents.import) AND data->>'rowStatus'='1' ORDER BY data->>'content'`)
	if e != nil {
		return e
	}
	for rows.Next() {
		var o models.FlightOption
		if e = rows.Scan(&o.Value, &o.Label); e != nil {
			break
		}
		d.Types = append(d.Types, o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return e
	}
	rows, e = tx.QueryContext(ctx, `SELECT id::text,name FROM crm.companies WHERE NOT is_deleted AND (id=$2 OR id=$3 OR id IN(SELECT (b.data->>'companyId')::bigint FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_table='billboard' AND b.source_id=m.unit_id WHERE m.campaign_id=$1) OR id IN(SELECT nullif(r.data->>'companyId','')::bigint FROM documents.links l JOIN documents.records r ON r.id=l.document_id WHERE l.owner_id=$1 AND l.owner_type IN(2,6))) ORDER BY name,id`, p.ID, p.AgencyID, p.ClientID)
	if e != nil {
		return e
	}
	for rows.Next() {
		var o models.FlightOption
		if e = rows.Scan(&o.Value, &o.Label); e != nil {
			break
		}
		d.Companies = append(d.Companies, o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	return e
}
func (r *Documents) List(ctx context.Context, a models.StaffProfile, campaign, company int64, f models.DocumentFilter) (models.CampaignDocuments, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	d := models.CampaignDocuments{Items: []models.CampaignDocument{}, Filter: f, CompanyID: company, Portal: company > 0}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_document.go.List")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.Campaign, d.CanUpload, e = documentAccess(ctx, tx, a, campaign, company, false)
	if e != nil {
		return d, e
	}
	if company > 0 {
		d.Campaign = models.Campaign{ID: campaign, Name: d.Campaign.Name}
	}
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT s.captured_at FROM documents.snapshots s JOIN documents.import i ON i.snapshot_id=s.id)`).Scan(&d.ImportedAt); e != nil {
		return d, e
	}
	where := documentVisibility + ` AND ($3='all' OR $3='current' AND NOT(d.is_deleted OR links.deleted) OR $3='deleted' AND (d.is_deleted OR links.deleted OR links.campaign_link_deleted)) AND ($4='' OR concat_ws(' ',d.data->>'title',f.name,c.name,t.data->>'content',person.name,d.id::text) ILIKE $5) AND ($6::bigint=0 OR d.data->>'documentTypeId'=$6::text) AND ($7::bigint=0 OR d.data->>'companyId'=$7::text) AND ($8='' OR (coalesce(d.data->>'includeInProposal','0')='1')=($8='yes')) AND ($9='all' OR links.supporting=($9='vendor'))`
	args := []any{campaign, company, f.State, f.Query, literalSearch(f.Query), f.TypeID, f.CompanyID, f.Included, f.Scope}
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM `+documentFrom+` WHERE `+where, args...).Scan(&d.Total); e != nil {
		return d, e
	}
	order := map[string]string{"newest": `coalesce(to_char(d.created_at AT TIME ZONE 'America/New_York','YYYY-MM-DD HH24:MI:SS'),d.data->>'datetime') DESC,d.id DESC`, "oldest": `coalesce(to_char(d.created_at AT TIME ZONE 'America/New_York','YYYY-MM-DD HH24:MI:SS'),d.data->>'datetime'),d.id`, "title": `lower(d.data->>'title'),d.id`, "filename": `lower(f.name),d.id`, "company": `lower(c.name),d.id`, "type": `t.data->>'content',d.id`, "included": `coalesce(d.data->>'includeInProposal','0') DESC,d.id`, "size": `f.size DESC,d.id`, "author": `person.name,d.id`, "position": `coalesce(nullif(d.data->>'documentLocation','')::bigint,0),d.id`}[f.Sort]
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	rows, e := tx.QueryContext(ctx, `SELECT `+documentColumns+` FROM `+documentFrom+` WHERE `+where+` ORDER BY `+order+` LIMIT $10 OFFSET $11`, args...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		v, er := scanDocument(rows, campaign)
		if er != nil {
			e = er
			break
		}
		d.Items = append(d.Items, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if company == 0 {
		if e = documentOptions(ctx, tx, d.Campaign, &d); e != nil {
			return d, e
		}
	}
	return d, tx.Commit()
}
func (r *Documents) Detail(ctx context.Context, a models.StaffProfile, campaign, company, id int64, page int) (models.CampaignDocuments, error) {
	d := models.CampaignDocuments{CompanyID: company, Portal: company > 0}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_document.go.Detail")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.Campaign, d.CanUpload, e = documentAccess(ctx, tx, a, campaign, company, false)
	if e != nil {
		return d, e
	}
	d.Detail, e = readDocument(ctx, tx, campaign, company, id)
	if e != nil {
		return d, e
	}
	if company > 0 {
		d.Campaign = models.Campaign{ID: campaign, Name: d.Campaign.Name}
		return d, tx.Commit()
	}
	if e = documentOptions(ctx, tx, d.Campaign, &d); e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT id,owner_type,owner_id,vendor_id,is_deleted FROM documents.links WHERE document_id=$1 ORDER BY owner_type,owner_id,id LIMIT 50 OFFSET $2`, id, (page-1)*50)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var l models.DocumentLink
		if e = rows.Scan(&l.ID, &l.Type, &l.OwnerID, &l.VendorID, &l.Deleted); e != nil {
			break
		}
		l.Label = fmt.Sprintf("%s #%d", map[int]string{1: "Company", 2: "Campaign", 3: "Inventory", 4: "Email queue", 5: "Mass email queue", 6: "Vendor supporting files for campaign"}[l.Type], l.OwnerID)
		d.Links = append(d.Links, l)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT id,storage_key,name,mime,size,digest,created_at FROM documents.files WHERE document_id=$1 ORDER BY revision DESC LIMIT 50 OFFSET $2`, id, (page-1)*50)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var f models.FlightAsset
		if e = rows.Scan(&f.ID, &f.StorageKey, &f.Name, &f.MIME, &f.Size, &f.Digest, &f.CreatedAt); e != nil {
			break
		}
		d.Versions = append(d.Versions, f)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	d.History = models.AuditHistory{Page: page, PageSize: 50, Items: []models.AuditEvent{}}
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM documents.events WHERE document_id=$1),(SELECT count(*) FROM documents.files WHERE document_id=$1),(SELECT count(*) FROM documents.links WHERE document_id=$1)`, id).Scan(&d.History.Total, &d.FileTotal, &d.LinkTotal); e != nil {
		return d, e
	}
	rows, e = tx.QueryContext(ctx, `SELECT e.id,e.revision,e.action,e.actor_id,concat_ws(' ',u.firstname,u.lastname),e.created_at,e.before_state,e.after_state FROM documents.events e JOIN users u ON u.id=e.actor_id WHERE document_id=$1 ORDER BY e.id DESC LIMIT 50 OFFSET $2`, id, (page-1)*50)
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
func (r *Documents) File(ctx context.Context, a models.StaffProfile, campaign, company, id, version int64) (models.FlightAsset, error) {
	var f models.FlightAsset
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_document.go.File")
	if e != nil {
		return f, e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, campaign, company, false); e != nil {
		return f, e
	}
	d, e := readDocument(ctx, tx, campaign, company, id)
	if e != nil {
		return f, e
	}
	if version == 0 {
		version = d.File.ID
	}
	if company > 0 && version != d.File.ID {
		return f, services.ErrForbidden
	}
	e = tx.QueryRowContext(ctx, `SELECT id,storage_key,name,mime,size,digest,created_at FROM documents.files WHERE document_id=$1 AND id=$2`, id, version).Scan(&f.ID, &f.StorageKey, &f.Name, &f.MIME, &f.Size, &f.Digest, &f.CreatedAt)
	if e != nil {
		return f, e
	}
	return f, tx.Commit()
}
func (r *Documents) Included(ctx context.Context, a models.StaffProfile, campaign int64) ([]models.CampaignDocument, error) {
	out := []models.CampaignDocument{}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "campaign_document.go.Included")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, campaign, 0, false); e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+documentColumns+` FROM `+documentFrom+` WHERE NOT d.is_deleted AND d.data->>'includeInProposal'='1' AND EXISTS(SELECT 1 FROM documents.links l WHERE l.document_id=d.id AND l.owner_type=2 AND l.owner_id=$1 AND NOT l.is_deleted) ORDER BY coalesce(nullif(d.data->>'documentLocation','')::bigint,0),d.id`, campaign, 0)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		v, er := scanDocument(rows, campaign)
		if er != nil {
			e = er
			break
		}
		out = append(out, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func documentIDString(id int64) string { return strconv.FormatInt(id, 10) }
