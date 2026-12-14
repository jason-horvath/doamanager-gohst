package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

func libraryFingerprint(id int64, action string, commands []models.LibraryCommand) string {
	type file struct {
		Digest, Name, MIME string
		Size               int64
	}
	files := []file{}
	for _, c := range commands {
		if c.File != nil {
			files = append(files, file{c.File.Digest, c.File.Name, c.File.MIME, c.File.Size})
		}
	}
	raw, _ := json.Marshal([]any{id, action, commands, files})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (r *DocumentLibrary) Change(ctx context.Context, a models.StaffProfile, id int64, action string, commands []models.LibraryCommand) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "documents.library."+action)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = libraryAccess(ctx, tx, a); e != nil {
		return nil, e
	}
	key := commands[0].RequestKey
	fingerprint := libraryFingerprint(id, action, commands)
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,621230002))`, strconv.FormatInt(a.ID, 10)+":"+key); e != nil {
		return nil, e
	}
	var oldFingerprint string
	var result []byte
	e = tx.QueryRowContext(ctx, `SELECT fingerprint,result FROM documents.library_commands WHERE actor_id=$1 AND request_key=$2`, a.ID, key).Scan(&oldFingerprint, &result)
	if e == nil {
		if fingerprint != oldFingerprint {
			return nil, services.ErrConflict
		}
		var ids []int64
		if e = json.Unmarshal(result, &ids); e != nil {
			return nil, e
		}
		return ids, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return nil, e
	}
	out := []int64{}
	for _, c := range commands {
		target := id
		var old models.CampaignDocument
		if action != "create" {
			var locked int64
			if e = tx.QueryRowContext(ctx, `SELECT id FROM documents.records WHERE id=$1 FOR UPDATE`, id).Scan(&locked); e != nil {
				return nil, e
			}
			old, e = libraryDocument(ctx, tx, id)
			if e != nil {
				return nil, e
			}
			if old.Revision != c.Revision {
				return nil, services.ErrConflict
			}
			if old.Deleted && action != "restore" {
				return nil, services.ErrDeleted
			}
		}
		changed := false
		switch action {
		case "create", "update":

			if c.TypeID == 10 && old.Value("documentTypeId") != "10" && !c.SharedConsent {
				return nil, documentError("shared_consent", "Vendor Shared documents can be exposed by campaign links. Acknowledge this setting.")
			}
			if c.TypeID > 0 && old.Value("documentTypeId") != strconv.FormatInt(c.TypeID, 10) {
				var valid bool
				if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM documents.source WHERE snapshot_id=(SELECT snapshot_id FROM documents.import) AND source_table='lu_documenttype' AND source_id=$1 AND data->>'rowStatus'='1')`, c.TypeID).Scan(&valid); e != nil {
					return nil, e
				}
				if !valid {
					return nil, documentError("type_id", "Choose an active document type.")
				}
			}
			if c.CompanyID > 0 && old.Value("companyId") != strconv.FormatInt(c.CompanyID, 10) {
				if _, _, e = libraryOwner(ctx, tx, "company", c.CompanyID, true); e != nil {
					return nil, e
				}
			}
			values := map[string]any{}
			if action == "update" {
				json.Unmarshal(old.Data, &values)
			}
			patch := map[string]any{"title": c.Title, "documentTypeId": c.TypeID, "companyId": c.CompanyID, "includeInProposal": 0, "documentLocation": c.Position}
			if c.Include {
				patch["includeInProposal"] = 1
			}
			for k, v := range patch {
				if action == "update" && (fmt.Sprint(v) == old.Value(k) || old.Value(k) == "" && fmt.Sprint(v) == "0") {
					continue
				}
				values[k] = v
			}
			if action == "create" {
				values["datetime"] = documentBusinessTime(time.Now())
				values["userId"] = 0
				values["nativeAuthorId"] = a.ID
				values["rowStatus"] = 1
				values["gType"] = 0
				if e = tx.QueryRowContext(ctx, `INSERT INTO documents.records(data,created_by) VALUES($1,$2) RETURNING id`, contractJSON(values), a.ID).Scan(&target); e != nil {
					return nil, e
				}
				changed = true
			}
			newFile := old.File.ID
			if c.File != nil && (action == "create" || old.File.Digest != c.File.Digest || old.File.Name != c.File.Name) {
				var version int64
				if e = tx.QueryRowContext(ctx, `SELECT coalesce(max(revision),0)+1 FROM documents.files WHERE document_id=$1`, target).Scan(&version); e != nil {
					return nil, e
				}
				f := c.File
				if e = tx.QueryRowContext(ctx, `INSERT INTO documents.files(document_id,revision,storage_key,name,mime,size,digest,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,clock_timestamp()) RETURNING id`, target, version, f.StorageKey, f.Name, f.MIME, f.Size, f.Digest, a.ID).Scan(&newFile); e != nil {
					return nil, e
				}
				values["document"] = f.StorageKey
				values["gType"] = 0
				values["originalFileName"] = f.Name
				values["type"] = f.MIME
				values["size"] = f.Size
			}
			var same bool
			if action == "update" {
				if e = tx.QueryRowContext(ctx, `SELECT $1::jsonb=$2::jsonb AND $3::bigint=$4::bigint`, contractJSON(values), string(old.Data), newFile, old.File.ID).Scan(&same); e != nil {
					return nil, e
				}
			}
			if !same {
				if old.Shared && !c.SharedConsent {
					return nil, documentError("shared_consent", "This document has multiple associations. Acknowledge the impact before changing it.")
				}
				if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET data=$2,current_file=$3,revision=revision+CASE WHEN $4 THEN 0 ELSE 1 END,updated_by=$5,updated_at=clock_timestamp() WHERE id=$1`, target, contractJSON(values), newFile, action == "create", a.ID); e != nil {
					return nil, e
				}
				changed = true
			}
			if action == "create" && c.Owner != "" {
				if _, _, e = libraryOwner(ctx, tx, c.Owner, c.OwnerID, true); e != nil {
					return nil, e
				}
				if _, e = tx.ExecContext(ctx, `INSERT INTO documents.links(document_id,owner_type,owner_id) VALUES($1,$2,$3)`, target, libraryOwnerCode(c.Owner), c.OwnerID); e != nil {
					return nil, e
				}
			}
		case "delete", "restore":
			if action == "delete" && !c.Confirm {
				return nil, documentError("confirm", "Confirm that deletion hides the document from every association.")
			}
			if action == "delete" && old.Shared && !c.SharedConsent {
				return nil, documentError("shared_consent", "Acknowledge the impact on every linked entity.")
			}
			want := action == "delete"
			if old.Deleted != want {
				_, e = tx.ExecContext(ctx, `UPDATE documents.records SET is_deleted=$2,revision=revision+1 WHERE id=$1`, id, want)
				changed = e == nil
			}
		case "link":
			if _, _, e = libraryOwner(ctx, tx, c.Owner, c.OwnerID, true); e != nil {
				return nil, e
			}
			var active, removed bool
			if e = tx.QueryRowContext(ctx, `SELECT coalesce(bool_or(NOT is_deleted),false),coalesce(bool_or(is_deleted),false) FROM documents.links WHERE document_id=$1 AND owner_type=$2 AND owner_id=$3`, id, libraryOwnerCode(c.Owner), c.OwnerID).Scan(&active, &removed); e != nil {
				return nil, e
			}
			if !active {
				if removed {
					return nil, documentError("owner_id", "This association was removed. Restore the specific retained association instead.")
				}
				_, e = tx.ExecContext(ctx, `INSERT INTO documents.links(document_id,owner_type,owner_id) VALUES($1,$2,$3)`, id, libraryOwnerCode(c.Owner), c.OwnerID)
				changed = e == nil
			}
		case "remove-link", "restore-link":
			var owner string
			var ownerID int64
			var code int
			var deleted bool
			if e = tx.QueryRowContext(ctx, `SELECT owner_type,owner_id,is_deleted FROM documents.links WHERE document_id=$1 AND id=$2 FOR UPDATE`, id, c.LinkID).Scan(&code, &ownerID, &deleted); e != nil {
				return nil, e
			}
			if action == "restore-link" {
				switch code {
				case 1:
					owner = "company"
				case 2:
					owner = "campaign"
				case 3:
					owner = "inventory"
				default:
					return nil, documentError("owner_id", "Restore vendor or mail associations through their original workflow.")
				}
				if _, _, e = libraryOwner(ctx, tx, owner, ownerID, true); e != nil {
					return nil, e
				}
			}
			want := action == "remove-link"
			if deleted != want {
				_, e = tx.ExecContext(ctx, `UPDATE documents.links SET is_deleted=$3 WHERE id=$1 AND document_id=$2`, c.LinkID, id, want)
				changed = e == nil
			}
		default:
			return nil, services.ErrInvalidFilter
		}
		if e != nil {
			return nil, e
		}
		if changed {
			if action != "create" && action != "update" && action != "delete" && action != "restore" {
				if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET revision=revision+1,updated_by=$2,updated_at=clock_timestamp() WHERE id=$1`, target, a.ID); e != nil {
					return nil, e
				}
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO documents.library_changes(document_id,actor_id,action,reason,revision,actor_label) SELECT d.id,$2,$3,$4,d.revision,(SELECT trim(concat_ws(' ',firstname,lastname)) FROM users WHERE id=$2) FROM documents.records d WHERE d.id=$1`, target, a.ID, action, c.Reason); e != nil {
				return nil, e
			}
		}
		out = append(out, target)
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO documents.library_commands(actor_id,request_key,fingerprint,result) VALUES($1,$2,$3,$4)`, a.ID, key, fingerprint, contractJSON(out)); e != nil {
		return nil, e
	}
	return out, tx.Commit()
}
