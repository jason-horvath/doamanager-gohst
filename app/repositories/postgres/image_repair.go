package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/imagerepair"
	"gohst/app/media"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"strings"
)

type ImageRepair struct{ db *sql.DB }

func NewImageRepair(db *sql.DB) *ImageRepair { return &ImageRepair{db} }

const imageItemSQL = `SELECT b.source_id,coalesce(n.revision,0),b.data,coalesce(n.source_data,b.data),b.snapshot_id,coalesce(t.data->>'isDigital','0')='1',coalesce(v.name,''),coalesce((SELECT f.storage_key FROM documents.records d JOIN documents.files f ON f.id=d.current_file WHERE d.id=nullif(b.data->>'imageId','')::bigint AND NOT d.is_deleted),(SELECT r.data->>'document' FROM legacy.records r WHERE r.snapshot_id=b.snapshot_id AND r.source_table='document' AND r.source_id=nullif(b.data->>'imageId','')::bigint),'') FROM inventory.effective b JOIN legacy.current_snapshot cs ON cs.snapshot_id=b.snapshot_id LEFT JOIN inventory.records n ON n.id=b.source_id LEFT JOIN legacy.records t ON t.snapshot_id=b.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=nullif(b.data->>'typeId','')::bigint LEFT JOIN crm.companies v ON v.id=nullif(b.data->>'companyId','')::bigint WHERE EXISTS(SELECT 1 FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=b.snapshot_id AND m.campaign_id=$1 AND m.unit_id=b.source_id AND ($2::bigint>0 OR m.status=1 AND m.row_status=1)) AND ($2::bigint=0 OR b.source_id=$2) AND ($2::bigint>0 OR b.data->>'rowStatus'='1') ORDER BY b.data->>'unitNumber',b.source_id LIMIT 20001`

func scanImageItem(row scanner) (models.ImageRepairItem, error) {
	var i models.ImageRepairItem
	var key string
	e := row.Scan(&i.ID, &i.Revision, &i.Data, &i.SourceData, &i.SourceSnapshot, &i.Digital, &i.Vendor, &key)
	if e != nil {
		return i, e
	}
	i.Values = mediaValues(i.Data)
	i.MissingImage = media.Zero(i.Value("imageId")).Sign() == 0
	i.Issues = imagerepair.Issues(i)
	i.Sources = []models.ImageSource{}
	if key != "" {
		i.Sources = append(i.Sources, models.ImageSource{Type: "current", Label: "Current inventory image", Key: key})
	}
	if strings.TrimSpace(i.Value("vendorImage")) != "" {
		i.Sources = append(i.Sources, models.ImageSource{Type: "vendor", Label: "Vendor uploaded image", Key: i.Value("vendorImage")})
	}
	return i, nil
}
func readImageItem(ctx context.Context, tx *sql.Tx, c, u int64) (models.ImageRepairItem, error) {
	return scanImageItem(tx.QueryRowContext(ctx, imageItemSQL, c, u))
}
func (r *ImageRepair) Page(ctx context.Context, a models.StaffProfile, c int64, q models.ImageRepairQuery, hp int) (models.ImageRepairPage, error) {
	d := models.ImageRepairPage{Query: q, Items: []models.ImageRepairItem{}, Versions: []models.ImageVersion{}, History: []models.ImageRepairEvent{}, Options: map[string][]models.FlightOption{}, HistoryPage: hp}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "image_repair.go.Page")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	d.Campaign, e = mediaAccess(ctx, tx, a, c, false)
	if e != nil {
		return d, e
	}
	rows, e := tx.QueryContext(ctx, imageItemSQL, c, 0)
	if e != nil {
		return d, e
	}
	all := []models.ImageRepairItem{}
	for rows.Next() {
		i, err := scanImageItem(rows)
		if err != nil {
			rows.Close()
			return d, err
		}
		all = append(all, i)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return d, e
	}
	if len(all) > 20000 {
		return d, mediaProblem("This campaign exceeds the 20,000-board repair report limit. Review inventory in smaller campaigns.")
	}
	for _, i := range all {
		if i.MissingImage {
			d.Missing++
		}
		if len(i.Issues) > 0 {
			d.Incomplete++
		}
		if q.Scope == "images" && !i.MissingImage || q.Scope == "data" && len(i.Issues) == 0 {
			continue
		}
		if q.Query != "" && !strings.Contains(strings.ToLower(i.Value("unitNumber")+" "+i.Value("locationName")+" "+i.Vendor+" "+strconv.FormatInt(i.ID, 10)), strings.ToLower(q.Query)) {
			continue
		}
		if q.Scope == "files" || q.Export {
			d.AllItems = append(d.AllItems, i)
		}
		d.QueueIDs = append(d.QueueIDs, i.ID)
		d.Total++
		if d.Total > int64((q.Page-1)*25) && len(d.Items) < 25 {
			d.Items = append(d.Items, i)
		}
	}
	if len(d.QueueIDs) > 0 {
		d.PreviousID = d.QueueIDs[len(d.QueueIDs)-1]
		d.NextID = d.QueueIDs[0]
		for index, id := range d.QueueIDs {
			if id == q.UnitID {
				d.PreviousID = d.QueueIDs[(index+len(d.QueueIDs)-1)%len(d.QueueIDs)]
				d.NextID = d.QueueIDs[(index+1)%len(d.QueueIDs)]
				break
			}
		}
	}
	if q.UnitID > 0 {
		i, err := readImageItem(ctx, tx, c, q.UnitID)
		if err != nil {
			return d, err
		}
		d.Current = &i
		vr, err := tx.QueryContext(ctx, `SELECT id,document_id,kind,created_at,asset,source_type,source_key,recipe,review,detections FROM inventory.versions WHERE unit_id=$1 ORDER BY id DESC LIMIT 50 OFFSET $2`, i.ID, (hp-1)*50)
		if err != nil {
			return d, err
		}
		for vr.Next() {
			var v models.ImageVersion
			var raw []byte
			if e = vr.Scan(&v.ID, &v.DocumentID, &v.Kind, &v.CreatedAt, &raw, &v.SourceType, &v.SourceKey, &v.Recipe, &v.Review, &v.Detections); e != nil {
				break
			}
			if e = json.Unmarshal(raw, &v.Asset); e != nil {
				break
			}
			d.Versions = append(d.Versions, v)
		}
		if e == nil {
			e = vr.Err()
		}
		vr.Close()
		if e != nil {
			return d, e
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM inventory.events WHERE unit_id=$1`, i.ID).Scan(&d.HistoryTotal); e != nil {
			return d, e
		}
		hr, err := tx.QueryContext(ctx, `SELECT ev.id,ev.action,concat_ws(' ',u.firstname,u.lastname),ev.created_at,ev.before_state,ev.after_state,ev.metadata FROM inventory.events ev JOIN users u ON u.id=ev.actor_id WHERE unit_id=$1 ORDER BY ev.id DESC LIMIT 50 OFFSET $2`, i.ID, (hp-1)*50)
		if err != nil {
			return d, err
		}
		for hr.Next() {
			var v models.ImageRepairEvent
			if e = hr.Scan(&v.ID, &v.Action, &v.Actor, &v.CreatedAt, &v.Before, &v.After, &v.Metadata); e != nil {
				break
			}
			d.History = append(d.History, v)
		}
		if e == nil {
			e = hr.Err()
		}
		hr.Close()
		if e != nil {
			return d, e
		}
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM image_history.import)`).Scan(&d.SourceHistoryReady); e != nil {
			return d, e
		}
		const historyScope = ` FROM image_history.source h JOIN image_history.import hi ON hi.snapshot_id=h.snapshot_id WHERE (h.data->>'billboardId')::bigint=$1 OR h.source_table='billboard_image_review_flag' AND (h.data->>'reviewId')::bigint IN(SELECT source_id FROM image_history.source review WHERE review.snapshot_id=h.snapshot_id AND review.source_table='billboard_image_review' AND (review.data->>'billboardId')::bigint=$1)`
		if e = tx.QueryRowContext(ctx, `SELECT count(*)`+historyScope, i.ID).Scan(&d.SourceHistoryTotal); e != nil {
			return d, e
		}
		sr, err := tx.QueryContext(ctx, `SELECT h.source_id,h.source_table,h.data`+historyScope+` ORDER BY h.source_table,h.source_id DESC LIMIT 50 OFFSET $2`, i.ID, (hp-1)*50)
		if err != nil {
			return d, err
		}
		for sr.Next() {
			var event models.SourceImageEvidence
			if e = sr.Scan(&event.ID, &event.Table, &event.Data); e != nil {
				break
			}
			d.SourceHistory = append(d.SourceHistory, event)
		}
		if e == nil {
			e = sr.Err()
		}
		sr.Close()
		if e != nil {
			return d, e
		}
		previewRows, err := tx.QueryContext(ctx, `SELECT `+previewColumns+` FROM inventory.previews WHERE unit_id=$1 AND campaign_id=$2 AND actor_id=$3 ORDER BY id DESC LIMIT 50`, i.ID, c, a.ID)
		if err != nil {
			return d, err
		}
		for previewRows.Next() {
			p, err := scanPreview(previewRows)
			if err != nil {
				previewRows.Close()
				return d, err
			}
			d.Previews = append(d.Previews, p)
		}
		e = previewRows.Err()
		previewRows.Close()
		if e != nil {
			return d, e
		}
		var review []byte
		reviewErr := tx.QueryRowContext(ctx, `SELECT payload FROM inventory.reviews WHERE unit_id=$1 AND source_key=$2 ORDER BY id DESC LIMIT 1`, i.ID, imageCurrentKey(i)).Scan(&review)
		if reviewErr == nil {
			if e = json.Unmarshal(review, &d.CurrentReview); e != nil {
				return d, e
			}
		} else if reviewErr != sql.ErrNoRows {
			return d, reviewErr
		}
		for field, table := range imagerepair.LookupFields {
			opts, err := tx.QueryContext(ctx, `SELECT source_id::text,coalesce(data->>'content',data->>'dma',data->>'state','Lookup #'||source_id::text) FROM (SELECT source_id,data FROM legacy.records WHERE snapshot_id=$1 AND source_table=$2 UNION ALL SELECT h.source_id,h.data FROM image_history.source h JOIN image_history.import hi ON hi.snapshot_id=h.snapshot_id WHERE h.source_table=$2 AND NOT EXISTS(SELECT 1 FROM legacy.records r WHERE r.snapshot_id=$1 AND r.source_table=$2 AND r.source_id=h.source_id)) lookups ORDER BY 2,1`, i.SourceSnapshot, table)
			if err != nil {
				return d, err
			}
			for opts.Next() {
				var o models.FlightOption
				if e = opts.Scan(&o.Value, &o.Label); e != nil {
					break
				}
				d.Options[field] = append(d.Options[field], o)
			}
			if e == nil {
				e = opts.Err()
			}
			opts.Close()
			if e != nil {
				return d, e
			}
		}
	}
	return d, tx.Commit()
}
func (r *ImageRepair) Source(ctx context.Context, a models.StaffProfile, c, u int64, kind string, version int64) (string, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "image_repair.go.Source")
	if e != nil {
		return "", e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return "", e
	}
	i, e := readImageItem(ctx, tx, c, u)
	if e != nil {
		return "", e
	}
	key := ""
	if kind == "history" || kind == "history-source" {
		field := "resultPath"
		if kind == "history-source" {
			field = "sourcePath"
		}
		e = tx.QueryRowContext(ctx, `SELECT h.data->>$3 FROM image_history.source h JOIN image_history.import hi ON hi.snapshot_id=h.snapshot_id WHERE h.source_table='billboard_image_edit' AND h.source_id=$1 AND (h.data->>'billboardId')::bigint=$2`, version, u, field).Scan(&key)
		if e != nil {
			return "", e
		}
	} else if kind == "version" {
		e = tx.QueryRowContext(ctx, `SELECT storage_key FROM inventory.versions WHERE unit_id=$1 AND id=$2`, u, version).Scan(&key)
		if e != nil {
			return "", e
		}
	} else {
		for _, s := range i.Sources {
			if s.Type == kind {
				key = s.Key
			}
		}
	}
	if key == "" {
		return "", services.ErrNotFound
	}
	return key, tx.Commit()
}
func imageJSON(v any) string { r, _ := json.Marshal(v); return string(r) }
func (r *ImageRepair) Save(ctx context.Context, a models.StaffProfile, c, u int64, cmd models.ImageRepairCommand) (models.ImageRepairResult, error) {
	result := models.ImageRepairResult{ID: u}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "image_repair.go.Save")
	if e != nil {
		return result, e
	}
	defer tx.Rollback()
	p, e := mediaAccess(ctx, tx, a, c, true)
	if e != nil {
		return result, e
	}
	if p.RowStatus != 1 {
		return result, services.ErrDeleted
	}
	// Global inventory lock also serializes corrections originating in other campaigns.
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230460)`); e != nil {
		return result, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot FOR SHARE`); e != nil {
		return result, e
	}
	fingerprintCmd := cmd
	fingerprintCmd.Original = nil
	fingerprintCmd.SourceKey = ""
	inputDigest := ""
	if cmd.InputOriginal != nil {
		inputDigest = cmd.InputOriginal.Digest
	}
	fingerprint := mediaHash(struct {
		Command             models.ImageRepairCommand
		Digest, InputDigest string
	}{fingerprintCmd, cmd.Asset.Digest, inputDigest})
	var stored string
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT fingerprint,result FROM inventory.receipts WHERE actor_id=$1 AND campaign_id=$2 AND request_key=$3`, a.ID, c, cmd.RequestKey).Scan(&stored, &raw)
	if e == nil {
		if stored != fingerprint {
			return result, services.ErrConflict
		}
		if e = json.Unmarshal(raw, &result); e != nil {
			return result, e
		}
		result.Replayed = true
		return result, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return result, e
	}
	if cmd.SourceStale {
		return result, services.ErrConflict
	}
	before, e := readImageItem(ctx, tx, c, u)
	if e != nil {
		return result, e
	}
	if before.Revision != cmd.Revision {
		return result, services.ErrConflict
	}
	if before.Value("rowStatus") != "1" {
		return result, services.ErrDeleted
	}
	if cmd.SourceFingerprint != "" && mediaHashString(cmd.SourceKey) != cmd.SourceFingerprint {
		return result, services.ErrConflict
	}
	after := map[string]string{}
	for k, v := range before.Values {
		after[k] = v
	}
	for k, v := range cmd.Fields {
		if table, ok := imagerepair.LookupFields[k]; ok && v != "0" {
			var valid bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM legacy.records WHERE snapshot_id=$1 AND source_table=$2 AND source_id=$3 AND coalesce(data->>'rowStatus','1')='1' UNION ALL SELECT 1 FROM image_history.source h JOIN image_history.import hi ON hi.snapshot_id=h.snapshot_id WHERE source_table=$2 AND source_id=$3 AND coalesce(data->>'rowStatus','1')='1' AND NOT EXISTS(SELECT 1 FROM legacy.records r WHERE r.snapshot_id=$1 AND r.source_table=$2 AND r.source_id=h.source_id))`, before.SourceSnapshot, table, v).Scan(&valid); e != nil {
				return result, e
			}
			if !valid {
				return result, mediaProblem("Choose a current lookup value for " + k)
			}
		}
		after[k] = v
	}
	if cmd.Action == "restore" {
		var doc int64
		e = tx.QueryRowContext(ctx, `SELECT document_id FROM inventory.versions WHERE id=$1 AND unit_id=$2 AND document_id IS NOT NULL`, cmd.VersionID, u).Scan(&doc)
		if e != nil {
			return result, e
		}
		after["imageId"] = strconv.FormatInt(doc, 10)
	}
	if cmd.Action == "save" {
		if cmd.Asset.Digest == "" {
			return result, mediaProblem("Image bytes were not validated.")
		}
		if cmd.Original != nil {
			var exists bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inventory.versions WHERE unit_id=$1 AND storage_key=$2)`, u, cmd.Original.StorageKey).Scan(&exists); e != nil {
				return result, e
			}
			if !exists {
				originalDoc, err := imageDocument(ctx, tx, u, a.ID, *cmd.Original)
				if err != nil {
					return result, err
				}
				if _, e = tx.ExecContext(ctx, `INSERT INTO inventory.versions(unit_id,campaign_id,document_id,storage_key,asset,actor_id,kind,source_type,source_key,recipe,review,detections,suggestions) VALUES($1,$2,$7,$3,$4,$5,'original','current',$6,'{}','{}','[]','[]')`, u, c, cmd.Original.StorageKey, imageJSON(cmd.Original), a.ID, imageCurrentKey(before), originalDoc); e != nil {
					return result, e
				}
			}
		}
		if cmd.InputOriginal != nil && cmd.InputOriginal.Digest != cmd.Asset.Digest {
			var exists bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inventory.versions WHERE unit_id=$1 AND storage_key=$2)`, u, cmd.InputOriginal.StorageKey).Scan(&exists); e != nil {
				return result, e
			}
			if !exists {
				doc, err := imageDocument(ctx, tx, u, a.ID, *cmd.InputOriginal)
				if err != nil {
					return result, err
				}
				if _, e = tx.ExecContext(ctx, `INSERT INTO inventory.versions(unit_id,campaign_id,document_id,storage_key,asset,actor_id,kind,source_type,source_key,recipe,review,detections,suggestions) VALUES($1,$2,$3,$4,$5,$6,'source',$7,$8,'{}','{}','[]','[]')`, u, c, doc, cmd.InputOriginal.StorageKey, imageJSON(cmd.InputOriginal), a.ID, cmd.Source, cmd.SourceKey); e != nil {
					return result, e
				}
			}
		}
		var doc, file int64
		e = tx.QueryRowContext(ctx, `INSERT INTO documents.records(data,created_by,created_at,updated_by,updated_at) VALUES($1,$2,clock_timestamp(),$2,clock_timestamp()) RETURNING id`, imageJSON(map[string]any{"title": "Edited One-sheet Image", "billboardId": u, "rowStatus": 1}), a.ID).Scan(&doc)
		if e != nil {
			return result, e
		}
		e = tx.QueryRowContext(ctx, `INSERT INTO documents.files(document_id,revision,storage_key,name,mime,size,digest,created_by,created_at) VALUES($1,1,$2,$3,$4,$5,$6,$7,clock_timestamp()) RETURNING id`, doc, cmd.Asset.StorageKey, cmd.Asset.Name, cmd.Asset.MIME, cmd.Asset.Size, cmd.Asset.Digest, a.ID).Scan(&file)
		if e != nil {
			return result, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET current_file=$2 WHERE id=$1`, doc, file); e != nil {
			return result, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO documents.links(document_id,owner_type,owner_id) VALUES($1,3,$2)`, doc, u); e != nil {
			return result, e
		}
		after["imageId"] = strconv.FormatInt(doc, 10)
		for k, v := range map[string]string{"pendingImageId": "0", "imageNeeded": "2", "imageApproval1": "0", "imageApproval2": "0", "vendorImage": ""} {
			after[k] = v
		}
		e = tx.QueryRowContext(ctx, `INSERT INTO inventory.versions(unit_id,campaign_id,document_id,storage_key,asset,actor_id,kind,source_type,source_key,recipe,review,detections,suggestions) VALUES($1,$2,$3,$4,$5,$6,'edited',$7,$8,$9,$10,$11,$12) RETURNING id`, u, c, doc, cmd.Asset.StorageKey, imageJSON(cmd.Asset), a.ID, cmd.Source, cmd.SourceKey, jsonDefault(cmd.Recipe, "{}"), imageJSON(cmd.Review), jsonDefault(cmd.Detections, "[]"), jsonDefault(cmd.Suggestions, "[]")).Scan(&result.VersionID)
		if e != nil {
			return result, e
		}
	}
	if cmd.Action == "restore" {
		for k, v := range map[string]string{"pendingImageId": "0", "imageNeeded": "2", "imageApproval1": "0", "imageApproval2": "0", "vendorImage": ""} {
			after[k] = v
		}
	}
	if cmd.Action == "save" || cmd.Action == "review" {
		reviewKey, reviewSource := cmd.SourceKey, cmd.Source
		if cmd.Action == "save" {
			reviewKey = cmd.Asset.StorageKey
			reviewSource = "edited"
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO inventory.reviews(unit_id,campaign_id,actor_id,source_type,source_key,payload) VALUES($1,$2,$3,$4,$5,$6)`, u, c, a.ID, reviewSource, reviewKey, imageJSON(cmd.Review)); e != nil {
			return result, e
		}
	}
	patch, changed, e := mediaPatch(before.Data, after)
	if e != nil {
		return result, e
	}
	if !changed && cmd.Action == "specs" {
		result.Revision = before.Revision
	} else {
		result.Revision = before.Revision + 1
		if before.Revision == 0 {
			_, e = tx.ExecContext(ctx, `INSERT INTO inventory.records(id,source_snapshot_id,source_data,data,updated_by) VALUES($1,$2,$3,$4,$5)`, u, before.SourceSnapshot, string(before.SourceData), string(patch), a.ID)
		} else {
			_, e = tx.ExecContext(ctx, `UPDATE inventory.records SET data=$2,revision=revision+1,updated_by=$3,updated_at=clock_timestamp() WHERE id=$1 AND revision=$4`, u, string(patch), a.ID, before.Revision)
		}
		if e != nil {
			return result, e
		}
		metadata := map[string]any{"reason": cmd.Reason, "source": cmd.Source, "recipe": json.RawMessage(jsonDefault(cmd.Recipe, "{}")), "review": cmd.Review, "version_id": result.VersionID}
		if _, e = tx.ExecContext(ctx, `INSERT INTO inventory.events(unit_id,campaign_id,revision,action,actor_id,before_state,after_state,metadata) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, u, c, result.Revision, cmd.Action, a.ID, string(before.Data), string(patch), imageJSON(metadata)); e != nil {
			return result, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO inventory.output_intents(unit_id,revision) VALUES($1,$2)`, u, result.Revision); e != nil {
			return result, e
		}
		if _, e = tx.ExecContext(ctx, `SELECT inventory.refresh($1)`, before.SourceSnapshot); e != nil {
			return result, e
		}
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("inventory-repair:%d:%d:%s", c, a.ID, cmd.RequestKey), EventType: "inventory_repaired", Category: "sales", SubjectType: "billboard", SubjectID: u, CampaignID: c, ActorID: a.ID, Title: "Inventory corrected", Summary: before.Value("unitNumber") + " · " + cmd.Action, Metadata: map[string]any{"unitId": u, "revision": result.Revision}}); e != nil {
			return result, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO inventory.receipts(actor_id,campaign_id,request_key,fingerprint,result) VALUES($1,$2,$3,$4,$5)`, a.ID, c, cmd.RequestKey, fingerprint, imageJSON(result)); e != nil {
		return result, e
	}
	return result, tx.Commit()
}
func jsonDefault(raw json.RawMessage, fallback string) string {
	if len(raw) == 0 {
		return fallback
	}
	return string(raw)
}
func imageCurrentKey(i models.ImageRepairItem) string {
	for _, s := range i.Sources {
		if s.Type == "current" {
			return s.Key
		}
	}
	return ""
}

func mediaHashString(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }

func imageDocument(ctx context.Context, tx *sql.Tx, u, actor int64, asset models.FlightAsset) (int64, error) {
	var doc, file int64
	e := tx.QueryRowContext(ctx, `INSERT INTO documents.records(data,created_by,created_at,updated_by,updated_at) VALUES($1,$2,clock_timestamp(),$2,clock_timestamp()) RETURNING id`, imageJSON(map[string]any{"title": "Retained inventory image", "billboardId": u, "rowStatus": 1}), actor).Scan(&doc)
	if e != nil {
		return 0, e
	}
	e = tx.QueryRowContext(ctx, `INSERT INTO documents.files(document_id,revision,storage_key,name,mime,size,digest,created_by,created_at) VALUES($1,1,$2,$3,$4,$5,$6,$7,clock_timestamp()) RETURNING id`, doc, asset.StorageKey, asset.Name, asset.MIME, asset.Size, asset.Digest, actor).Scan(&file)
	if e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET current_file=$2 WHERE id=$1`, doc, file); e != nil {
		return 0, e
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO documents.links(document_id,owner_type,owner_id) VALUES($1,3,$2)`, doc, u)
	return doc, e
}
