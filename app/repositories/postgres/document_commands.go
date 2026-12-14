package postgres

import (
	"context"
	"database/sql"
	"encoding/json"

	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

func documentState(d models.CampaignDocument) string {
	return contractJSON(map[string]any{"fields": d.Values, "file": d.File, "document_deleted": d.Deleted, "link_deleted": d.LinkDeleted, "supporting_only": d.Supporting, "has_campaign_link": d.HasCampaignLink, "campaign_link_deleted": d.CampaignLinkDeleted, "revision": d.Revision})
}
func (r *Documents) Change(ctx context.Context, a models.StaffProfile, campaign, company, id int64, action string, c models.DocumentChange) (models.CampaignDocument, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var result models.CampaignDocument
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "document_commands.go.Change")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	result, e = changeDocumentTx(ctx, tx, a, campaign, company, id, action, c)
	if e != nil {
		return result, e
	}
	return result, tx.Commit()
}
func changeDocumentTx(ctx context.Context, tx *sql.Tx, a models.StaffProfile, campaign, company, id int64, action string, c models.DocumentChange) (models.CampaignDocument, error) {
	var result models.CampaignDocument
	var e error
	if _, e = tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s'`); e != nil {
		return result, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(617230440),pg_advisory_xact_lock_shared(617230430)`); e != nil {
		return result, e
	}
	p, _, e := documentAccess(ctx, tx, a, campaign, company, true)
	if e != nil {
		return result, e
	}
	payload := contractJSON(map[string]any{"id": id, "company": company, "action": action, "change": c, "file": c.File})
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,617230441))`, c.RequestKey); e != nil {
		return result, e
	}
	var same bool
	var previous int64
	e = tx.QueryRowContext(ctx, `SELECT actor_id=$2 AND campaign_id=$3 AND payload=$4::jsonb,document_id FROM documents.commands WHERE request_key=$1`, c.RequestKey, a.ID, campaign, payload).Scan(&same, &previous)
	if e == nil {
		if !same {
			return result, services.ErrConflict
		}
		result, e = readDocument(ctx, tx, campaign, company, previous)
		if e != nil {
			return result, e
		}
		return result, nil
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	var old models.CampaignDocument
	before := "{}"
	if id > 0 {
		var locked int64
		if e = tx.QueryRowContext(ctx, `SELECT id FROM documents.records WHERE id=$1 FOR UPDATE`, id).Scan(&locked); e != nil {
			return result, e
		}
		old, e = readDocument(ctx, tx, campaign, company, id)
		if e != nil {
			return result, e
		}
		if old.Revision != c.Revision {
			return result, services.ErrConflict
		}
		if old.Deleted {
			return result, services.ErrDeleted
		}
		before = documentState(old)
	}
	changed := true
	switch action {
	case "create", "update":
		if id > 0 && old.LinkDeleted {
			return result, services.ErrDeleted
		}
		values := map[string]any{}
		if id > 0 {
			_ = json.Unmarshal(old.Data, &values)
		}
		if company == 0 {
			if c.TypeID > 0 && !(id > 0 && old.Value("documentTypeId") == strconv.FormatInt(c.TypeID, 10)) {
				var valid bool
				if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM documents.source WHERE snapshot_id=(SELECT snapshot_id FROM documents.import) AND source_table='lu_documenttype' AND source_id=$1 AND (data->>'rowStatus'='1' OR $2))`, c.TypeID, id > 0 && old.Value("documentTypeId") == strconv.FormatInt(c.TypeID, 10)).Scan(&valid); e != nil {
					return result, e
				}
				if !valid {
					return result, documentError("type_id", "Choose an active document type.")
				}
			}
			if c.CompanyID > 0 && !(id > 0 && old.Value("companyId") == strconv.FormatInt(c.CompanyID, 10)) {
				var valid bool
				if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.companies c WHERE c.id=$1 AND (NOT c.is_deleted OR $4) AND (c.id=$2 OR c.id=$3 OR $4 OR c.id IN(SELECT (b.data->>'companyId')::bigint FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_table='billboard' AND b.source_id=m.unit_id WHERE m.campaign_id=$5)))`, c.CompanyID, p.AgencyID, p.ClientID, id > 0 && old.Value("companyId") == strconv.FormatInt(c.CompanyID, 10), campaign).Scan(&valid); e != nil {
					return result, e
				}
				if !valid {
					return result, documentError("company_id", "Choose this campaign's agency, advertiser or a selected vendor.")
				}
			}
		}
		values["title"] = c.Title
		values["documentTypeId"] = c.TypeID
		values["companyId"] = c.CompanyID
		values["includeInProposal"] = 0
		if c.Include {
			values["includeInProposal"] = 1
		}
		values["documentLocation"] = c.Position
		if action == "create" {
			if c.File == nil {
				return result, documentError("document", "Select a file.")
			}
			values["rowStatus"] = 1
			values["datetime"] = documentBusinessTime(time.Now())
			values["gType"] = 0
			values["userId"] = 0
			if company > 0 {
				contact, e := authorizeRFP(ctx, tx, a, company, true)
				if e != nil {
					return result, e
				}
				values["contactId"] = contact
			} else {
				values["nativeAuthorId"] = a.ID
			}
			if e = tx.QueryRowContext(ctx, `INSERT INTO documents.records(data,created_by,created_at) VALUES($1,$2,clock_timestamp()) RETURNING id`, contractJSON(values), a.ID).Scan(&id); e != nil {
				return result, e
			}
			typ := 2
			if company > 0 {
				typ = 6
			}
			if _, e = tx.ExecContext(ctx, `INSERT INTO documents.links(document_id,owner_type,owner_id,vendor_id) VALUES($1,$2,$3,$4)`, id, typ, campaign, company); e != nil {
				return result, e
			}
		} else {
			// Compare JSON scalars by their string values so unchanged source numbers
			// do not become edits merely because a form sent a numeric field.
			changed = c.File != nil
			for k, v := range map[string]string{"title": c.Title, "documentTypeId": strconv.FormatInt(c.TypeID, 10), "companyId": strconv.FormatInt(c.CompanyID, 10), "includeInProposal": strconv.Itoa(map[bool]int{true: 1, false: 0}[c.Include]), "documentLocation": strconv.FormatInt(c.Position, 10)} {
				if old.Value(k) != v && !(old.Value(k) == "" && v == "0") {
					changed = true
				}
			}
			if changed && old.Shared && !c.SharedConsent {
				return result, documentError("shared_consent", "This document has other owners. Confirm that its shared metadata/file may change.")
			}
		}
		if changed {
			revision := old.Revision + 1
			if action == "create" {
				revision = 1
			}
			var fileID any
			if c.File != nil {
				v := c.File
				values["gType"] = 0
				values["document"] = v.StorageKey
				values["originalFileName"] = v.Name
				values["size"] = v.Size
				values["type"] = v.MIME
				var f int64
				if e = tx.QueryRowContext(ctx, `INSERT INTO documents.files(document_id,revision,storage_key,name,mime,size,digest,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,clock_timestamp()) RETURNING id`, id, revision, v.StorageKey, v.Name, v.MIME, v.Size, v.Digest, a.ID).Scan(&f); e != nil {
					return result, e
				}
				fileID = f
			}
			if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET data=$2,current_file=coalesce($3::bigint,current_file),revision=$4,updated_by=$5,updated_at=clock_timestamp() WHERE id=$1`, id, contractJSON(values), fileID, revision, a.ID); e != nil {
				return result, e
			}
		}
	case "remove", "restore":
		// Only campaign-owned links are mutable here. Supporting upload links are
		// retained as provenance and cannot be deleted through a general document.
		var links, current int64
		if e = tx.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE NOT is_deleted) FROM documents.links WHERE document_id=$1 AND owner_type=2 AND owner_id=$2`, id, campaign).Scan(&links, &current); e != nil {
			return result, e
		}
		if links == 0 {
			return result, services.ErrForbidden
		}
		changed = action == "remove" && current > 0 || action == "restore" && current == 0
		if changed {
			if _, e = tx.ExecContext(ctx, `UPDATE documents.links SET is_deleted=$3,removed_by_application=$3 WHERE document_id=$1 AND owner_type=2 AND owner_id=$2 AND (CASE WHEN $3 THEN NOT is_deleted ELSE removed_by_application OR NOT EXISTS(SELECT 1 FROM documents.links x WHERE x.document_id=$1 AND x.owner_type=2 AND x.owner_id=$2 AND x.removed_by_application) END)`, id, campaign, action == "remove"); e != nil {
				return result, e
			}
			if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET revision=revision+1,updated_by=$2,updated_at=clock_timestamp() WHERE id=$1`, id, a.ID); e != nil {
				return result, e
			}
		}
	case "link-campaign":
		if old.Deleted {
			return result, services.ErrDeleted
		}
		var exists bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM documents.links WHERE document_id=$1 AND owner_type=2 AND owner_id=$2)`, id, campaign).Scan(&exists); e != nil {
			return result, e
		}
		changed = !exists
		if changed {
			if _, e = tx.ExecContext(ctx, `INSERT INTO documents.links(document_id,owner_type,owner_id) VALUES($1,2,$2)`, id, campaign); e != nil {
				return result, e
			}
			if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET revision=revision+1,updated_by=$2,updated_at=clock_timestamp() WHERE id=$1`, id, a.ID); e != nil {
				return result, e
			}
		}
	case "attach-contract":
		if old.LinkDeleted || old.Deleted || c.File == nil {
			return result, services.ErrConflict
		}
		if c.PartyID > 0 {
			var valid bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.companies WHERE id=$1 AND (type_id=3 OR id=$2 AND type_id=2 OR id=$3 AND type_id=1) AND NOT is_deleted AND business_status=1)`, c.PartyID, p.AgencyID, p.ClientID).Scan(&valid); e != nil {
				return result, e
			}
			if !valid {
				return result, documentError("party_id", "Choose an active campaign agency, advertiser or vendor, or all agreements.")
			}
		}
		v := c.File
		var asset int64
		if e = tx.QueryRowContext(ctx, `INSERT INTO contracts.assets(campaign_id,storage_key,name,mime,size,digest,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, campaign, v.StorageKey, v.Name, v.MIME, v.Size, v.Digest, a.ID).Scan(&asset); e != nil {
			return result, e
		}
		data := map[string]any{"docName": old.Name(), "assetId": asset, "sourceDocumentId": old.ID, "sourceDocumentRevision": old.Revision, "sourceFileId": old.File.ID, "sourceDigest": v.Digest, "proposalId": campaign, "vendorId": c.PartyID}
		agreement, e := contractRecord(tx.QueryRowContext(ctx, `INSERT INTO contracts.records(kind,campaign_id,party_id,data,phase,updated_by,updated_at) VALUES('attachment',$1,$2,$3,'draft',$4,clock_timestamp()) RETURNING `+contractColumns, campaign, c.PartyID, contractJSON(data), a.ID))
		if e != nil {
			return result, e
		}
		if _, e = contractEvent(ctx, tx, a, agreement, "create", map[string]any{"source_document_id": id, "source_document_revision": old.Revision}); e != nil {
			return result, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET revision=revision+1,updated_by=$2,updated_at=clock_timestamp() WHERE id=$1`, id, a.ID); e != nil {
			return result, e
		}
	default:
		return result, services.ErrInvalidFilter
	}
	result, e = readDocument(ctx, tx, campaign, company, id)
	if e != nil {
		return result, e
	}
	if changed {
		if _, e = tx.ExecContext(ctx, `INSERT INTO documents.events(document_id,campaign_id,revision,actor_id,action,before_state,after_state) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, campaign, result.Revision, a.ID, action, before, documentState(result)); e != nil {
			return result, e
		}
		category := "sales"
		if company > 0 {
			category = "vendor"
		}
		event := map[string]string{"create": "campaign_document_created", "update": "campaign_document_updated", "remove": "campaign_document_removed", "restore": "campaign_document_restored", "attach-contract": "campaign_document_updated", "link-campaign": "campaign_document_updated"}[action]
		if company > 0 {
			event = "vendor_document_uploaded"
		}
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: "campaign:document:" + strconv.FormatInt(id, 10) + ":" + strconv.FormatInt(result.Revision, 10), EventType: event, Category: category, SubjectType: "document", SubjectID: id, CampaignID: campaign, ActorID: a.ID, Title: "Campaign document " + action, Summary: result.Name(), Metadata: map[string]any{"proposalTitle": p.DisplayName(), "documentId": id, "documentTitle": result.Name()}, RelatedLegacyUsers: []int64{p.OwnerID, p.CSRID}}); e != nil {
			return result, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO documents.commands(request_key,actor_id,campaign_id,payload,document_id) VALUES($1,$2,$3,$4,$5)`, c.RequestKey, a.ID, campaign, payload, id); e != nil {
		return result, e
	}
	return result, nil
}
func documentError(field, message string) error {
	return &services.ValidationError{Fields: map[string]string{field: message}}
}

func documentBusinessTime(t time.Time) string {
	loc, e := time.LoadLocation("America/New_York")
	if e != nil {
		return ""
	}
	return t.In(loc).Format("2006-01-02 15:04:05")
}

func (r *Documents) CreateBatch(ctx context.Context, a models.StaffProfile, campaign, company int64, key string, changes []models.DocumentChange) ([]models.CampaignDocument, error) {
	out := []models.CampaignDocument{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "document_commands.go.CreateBatch")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, _, e = documentAccess(ctx, tx, a, campaign, company, true); e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,617230441))`, key); e != nil {
		return out, e
	}
	payload := contractJSON(map[string]any{"action": "batch", "company": company, "changes": changes})
	var same bool
	e = tx.QueryRowContext(ctx, `SELECT actor_id=$2 AND campaign_id=$3 AND payload=$4::jsonb FROM documents.commands WHERE request_key=$1`, key, a.ID, campaign, payload).Scan(&same)
	exists := e == nil
	if exists && !same {
		return out, services.ErrConflict
	}
	if e != nil && e != sql.ErrNoRows {
		return out, e
	}
	for _, c := range changes {
		d, e := changeDocumentTx(ctx, tx, a, campaign, company, 0, "create", c)
		if e != nil {
			return nil, e
		}
		out = append(out, d)
	}
	if !exists {
		if _, e = tx.ExecContext(ctx, `INSERT INTO documents.commands(request_key,actor_id,campaign_id,payload,document_id) VALUES($1,$2,$3,$4,$5)`, key, a.ID, campaign, payload, out[0].ID); e != nil {
			return out, e
		}
	}
	return out, tx.Commit()
}
