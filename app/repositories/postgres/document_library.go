package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
	"time"
)

type DocumentLibrary struct{ db *sql.DB }

func NewDocumentLibrary(db *sql.DB) *DocumentLibrary { return &DocumentLibrary{db} }
func libraryAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile) error {
	var valid bool
	e := tx.QueryRowContext(ctx, `SELECT u.active AND r.name='admin' AND u.auth_version=$2 FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=$1 FOR SHARE OF u`, a.ID, a.AuthVersion).Scan(&valid)
	if e == nil && !valid {
		return services.ErrForbidden
	}
	return e
}

const libraryColumns = `d.id,d.legacy_id,d.revision,d.data,d.is_deleted,false,false,false,false,
 EXISTS(SELECT 1 FROM documents.links l WHERE l.document_id=d.id AND NOT l.is_deleted GROUP BY l.document_id HAVING count(*)>1),coalesce(c.name,''),coalesce(t.data->>'content','Unknown type'),coalesce(nullif(trim(concat_ws(' ',u.firstname,u.lastname)),''),p.name,CASE WHEN coalesce(d.data->>'userId','0')<>'0' THEN 'Legacy user #'||(d.data->>'userId') ELSE 'Unknown author' END),coalesce(ct.first_name||' '||ct.last_name,''),f.id,f.storage_key,f.name,f.mime,f.size,f.digest,f.created_at`
const libraryFrom = `documents.records d JOIN documents.files f ON f.id=d.current_file
 LEFT JOIN crm.companies c ON c.id=nullif(d.data->>'companyId','')::bigint
 LEFT JOIN documents.import imp ON true LEFT JOIN documents.source t ON t.snapshot_id=imp.snapshot_id AND t.source_table='lu_documenttype' AND t.source_id=nullif(d.data->>'documentTypeId','')::bigint
 LEFT JOIN users u ON u.id=d.created_by LEFT JOIN legacy.current_snapshot snap ON true LEFT JOIN readmodel.campaign_people p ON p.snapshot_id=snap.snapshot_id AND p.id=nullif(d.data->>'userId','')::bigint
 LEFT JOIN crm.contacts ct ON ct.id=nullif(d.data->>'contactId','')::bigint`

func libraryDocument(ctx context.Context, tx *sql.Tx, id int64) (models.CampaignDocument, error) {
	return scanDocument(tx.QueryRowContext(ctx, `SELECT `+libraryColumns+` FROM `+libraryFrom+` WHERE d.id=$1`, id), 0)
}
func libraryOwnerCode(owner string) int {
	switch owner {
	case "company":
		return 1
	case "campaign":
		return 2
	case "inventory":
		return 3
	case "mail":
		return 4
	case "mass-mail":
		return 5
	case "vendor":
		return 6
	}
	return 0
}
func libraryOwner(ctx context.Context, tx *sql.Tx, owner string, id int64, write bool) (string, string, error) {
	var label, path string
	var deleted bool
	var e error
	switch owner {
	case "company":
		e = tx.QueryRowContext(ctx, `SELECT name,is_deleted FROM crm.companies WHERE id=$1 FOR SHARE`, id).Scan(&label, &deleted)
		path = fmt.Sprintf("/companies/%d", id)
	case "campaign":
		var status int
		e = tx.QueryRowContext(ctx, `SELECT p.name,coalesce(p.row_status,0) FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=$1 FOR SHARE OF p`, id).Scan(&label, &status)
		deleted = status != 1
		path = fmt.Sprintf("/campaigns/%d", id)
	case "inventory":
		e = tx.QueryRowContext(ctx, `SELECT coalesce(e.data->>'unitNumber','Board #'||$1::text),coalesce(e.data->>'rowStatus','0')<>'1' FROM inventory.effective e JOIN legacy.current_snapshot s ON s.snapshot_id=e.snapshot_id WHERE e.source_id=$1::bigint`, id).Scan(&label, &deleted)
		path = fmt.Sprintf("/inventory/%d", id)
	default:
		return "", "", services.ErrInvalidFilter
	}
	if e == nil && write && deleted {
		e = services.ErrDeleted
	}
	return label, path, e
}
func (r *DocumentLibrary) Access(ctx context.Context, a models.StaffProfile) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "documents.library.access")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return e
	}
	return tx.Commit()
}
func (r *DocumentLibrary) Page(ctx context.Context, a models.StaffProfile, f models.LibraryFilter, id int64) (models.DocumentLibrary, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	d := models.DocumentLibrary{Filter: f, Items: []models.CampaignDocument{}, Links: []models.LibraryLink{}, Versions: []models.FlightAsset{}, Changes: []models.LibraryChange{}}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "documents.library.page")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return d, e
	}
	if f.OwnerID > 0 && (f.Owner == "company" || f.Owner == "campaign" || f.Owner == "inventory") {
		d.OwnerLabel, d.OwnerURL, e = libraryOwner(ctx, tx, f.Owner, f.OwnerID, false)
		if e != nil {
			return d, e
		}
	}
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT s.captured_at FROM documents.snapshots s JOIN documents.import i ON i.snapshot_id=s.id)`).Scan(&d.ImportedAt); e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, `SELECT source_id::text,data->>'content' FROM documents.source WHERE source_table='lu_documenttype' AND snapshot_id=(SELECT snapshot_id FROM documents.import) AND data->>'rowStatus'='1' ORDER BY data->>'content'`)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var v models.FlightOption
		if e = rows.Scan(&v.Value, &v.Label); e != nil {
			break
		}
		d.Types = append(d.Types, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if id > 0 {
		if e = tx.QueryRowContext(ctx, `SELECT jsonb_build_object('created_at',created_at,'created_by',created_by,'updated_at',updated_at,'updated_by',updated_by,'deleted_at',deleted_at,'deleted_by',deleted_by,'is_deleted',is_deleted) FROM documents.records WHERE id=$1`, id).Scan(&d.Metadata); e != nil {
			return d, e
		}
		d.Detail, e = libraryDocument(ctx, tx, id)
		if e != nil {
			return d, e
		}
		if e = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM documents.links WHERE document_id=$1),(SELECT count(*) FROM documents.files WHERE document_id=$1),(SELECT count(*) FROM documents.library_changes WHERE document_id=$1)`, id).Scan(&d.LinkTotal, &d.FileTotal, &d.ChangeTotal); e != nil {
			return d, e
		}
		rows, e = tx.QueryContext(ctx, `SELECT l.id,l.owner_type,l.owner_id,l.vendor_id,l.is_deleted,coalesce(c.name,p.name,b.unit_number,'Owner #'||l.owner_id::text),CASE WHEN l.owner_type=1 THEN c.id IS NULL WHEN l.owner_type IN(2,6) THEN p.id IS NULL WHEN l.owner_type=3 THEN b.id IS NULL ELSE false END FROM documents.links l LEFT JOIN crm.companies c ON l.owner_type=1 AND c.id=l.owner_id LEFT JOIN legacy.current_snapshot s ON true LEFT JOIN readmodel.effective_campaigns p ON l.owner_type IN(2,6) AND p.id=l.owner_id AND p.snapshot_id=s.snapshot_id LEFT JOIN readmodel.inventory b ON l.owner_type=3 AND b.id=l.owner_id AND b.snapshot_id=s.snapshot_id WHERE document_id=$1 ORDER BY l.id DESC LIMIT 50 OFFSET $2`, id, (f.Page-1)*50)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var v models.LibraryLink
			if e = rows.Scan(&v.ID, &v.Type, &v.OwnerID, &v.VendorID, &v.Deleted, &v.Label, &v.Missing); e != nil {
				break
			}
			switch v.Type {
			case 1:
				v.URL = fmt.Sprintf("/companies/%d/documents", v.OwnerID)
			case 2, 6:
				v.URL = fmt.Sprintf("/campaigns/%d/documents", v.OwnerID)
			case 3:
				v.URL = fmt.Sprintf("/inventory/%d/documents", v.OwnerID)
			}
			if v.Missing {
				v.URL = ""
			}
			d.Links = append(d.Links, v)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
		rows, e = tx.QueryContext(ctx, `SELECT id,storage_key,name,mime,size,digest,created_at FROM documents.files WHERE document_id=$1 ORDER BY id DESC LIMIT 50 OFFSET $2`, id, (f.Page-1)*50)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var v models.FlightAsset
			if e = rows.Scan(&v.ID, &v.StorageKey, &v.Name, &v.MIME, &v.Size, &v.Digest, &v.CreatedAt); e != nil {
				break
			}
			d.Versions = append(d.Versions, v)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
		rows, e = tx.QueryContext(ctx, `SELECT x.id,x.actor_id,x.actor_label,x.action,x.reason,x.revision,x.created_at FROM documents.library_changes x JOIN users u ON u.id=x.actor_id WHERE document_id=$1 ORDER BY x.id DESC LIMIT 50 OFFSET $2`, id, (f.Page-1)*50)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var v models.LibraryChange
			if e = rows.Scan(&v.ID, &v.ActorID, &v.Actor, &v.Action, &v.Reason, &v.Revision, &v.CreatedAt); e != nil {
				break
			}
			d.Changes = append(d.Changes, v)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
	} else {
		where := []string{"true"}
		args := []any{}
		add := func(clause string, v any) {
			args = append(args, v)
			where = append(where, fmt.Sprintf(clause, len(args)))
		}
		if f.State == "current" {
			where = append(where, "NOT d.is_deleted")
		} else if f.State == "deleted" {
			where = append(where, "d.is_deleted")
		}
		if f.Query != "" {
			add("(coalesce(d.data->>'title','')||' '||coalesce(d.data->>'originalFileName','')) ILIKE $%d", literalSearch(f.Query))
		}
		if f.Included == "yes" {
			where = append(where, "d.data->>'includeInProposal'='1'")
		} else if f.Included == "no" {
			where = append(where, "coalesce(d.data->>'includeInProposal','0')<>'1'")
		}
		if f.TypeID > 0 {
			add("nullif(d.data->>'documentTypeId','')::bigint=$%d", f.TypeID)
		}
		if f.CompanyID > 0 {
			add("nullif(d.data->>'companyId','')::bigint=$%d", f.CompanyID)
		}
		if f.Owner == "unlinked" {
			where = append(where, "NOT EXISTS(SELECT 1 FROM documents.links l WHERE l.document_id=d.id AND NOT l.is_deleted)")
		} else if code := libraryOwnerCode(f.Owner); code > 0 {
			args = append(args, code, f.OwnerID)
			n := len(args)
			scope := " AND NOT l.is_deleted"
			if f.State == "all" {
				scope = ""
			} else if f.State == "deleted" {
				scope = " AND (l.is_deleted OR d.is_deleted)"
				where[0] = "true"
				where[1] = "true"
			}
			where = append(where, fmt.Sprintf("EXISTS(SELECT 1 FROM documents.links l WHERE l.document_id=d.id AND l.owner_type=$%d AND ($%d::bigint=0 OR l.owner_id=$%d)%s)", n-1, n, n, scope))
		}
		predicate := strings.Join(where, " AND ")
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM documents.records d WHERE `+predicate, args...).Scan(&d.Total); e != nil {
			return d, e
		}
		direction := map[string]string{"asc": " ASC", "desc": " DESC"}[f.Direction]
		if direction == "" {
			direction = " ASC"
			if f.Sort == "newest" || f.Sort == "size" {
				direction = " DESC"
			}
		}
		column := map[string]string{"newest": "d.data->>'datetime'", "oldest": "d.data->>'datetime'", "title": "lower(d.data->>'title')", "filename": "lower(f.name)", "size": "f.size", "type": "lower(t.data->>'content')", "company": "lower(c.name)", "author": "lower(coalesce(u.lastname,p.name,''))", "included": "coalesce(d.data->>'includeInProposal','0')", "position": "coalesce(nullif(d.data->>'documentLocation','')::bigint,0)"}[f.Sort]
		order := column + direction + " NULLS LAST,d.id" + direction
		args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
		rows, e = tx.QueryContext(ctx, `SELECT `+libraryColumns+` FROM `+libraryFrom+` WHERE `+predicate+` ORDER BY `+order+fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			v, err := scanDocument(rows, 0)
			if err != nil {
				e = err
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
	}
	return d, tx.Commit()
}
func (r *DocumentLibrary) File(ctx context.Context, a models.StaffProfile, id, version int64) (models.FlightAsset, error) {
	var f models.FlightAsset
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "documents.library.file")
	if e != nil {
		return f, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return f, e
	}
	e = tx.QueryRowContext(ctx, `SELECT f.id,f.storage_key,f.name,f.mime,f.size,f.digest,f.created_at FROM documents.files f JOIN documents.records d ON d.id=f.document_id WHERE d.id=$1 AND f.id=CASE WHEN $2::bigint=0 THEN d.current_file ELSE $2 END`, id, version).Scan(&f.ID, &f.StorageKey, &f.Name, &f.MIME, &f.Size, &f.Digest, &f.CreatedAt)
	if e != nil {
		return f, e
	}
	return f, tx.Commit()
}

func (r *DocumentLibrary) Owners(ctx context.Context, a models.StaffProfile, kind, q string) ([]models.FlightOption, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "documents.library.owner-search")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return nil, e
	}
	query := map[string]string{
		"company":   `SELECT id::text,name FROM crm.companies WHERE NOT is_deleted AND (name ILIKE $1 OR id::text=$2) ORDER BY lower(name),id LIMIT 20`,
		"campaign":  `SELECT p.id::text,p.name FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.row_status=1 AND (p.name ILIKE $1 OR p.title ILIKE $1 OR p.id::text=$2) ORDER BY lower(p.name),p.id LIMIT 20`,
		"inventory": `SELECT e.source_id::text,coalesce(e.data->>'unitNumber','')||' · '||coalesce(c.name,'') FROM inventory.effective e JOIN legacy.current_snapshot s ON s.snapshot_id=e.snapshot_id LEFT JOIN crm.companies c ON c.id=nullif(e.data->>'companyId','')::bigint WHERE e.data->>'rowStatus'='1' AND (coalesce(e.data->>'unitNumber','') ILIKE $1 OR coalesce(e.data->>'address','') ILIKE $1 OR c.name ILIKE $1 OR e.source_id::text=$2) ORDER BY e.source_id LIMIT 20`}[kind]
	if query == "" {
		return nil, services.ErrInvalidFilter
	}
	rows, e := tx.QueryContext(ctx, query, literalSearch(q), q)
	if e != nil {
		return nil, e
	}
	out := []models.FlightOption{}
	for rows.Next() {
		var o models.FlightOption
		if e = rows.Scan(&o.Value, &o.Label); e != nil {
			break
		}
		out = append(out, o)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return nil, e
	}
	return out, tx.Commit()
}
