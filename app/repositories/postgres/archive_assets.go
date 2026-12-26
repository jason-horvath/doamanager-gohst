package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"gohst/app/maildelivery"
	"gohst/app/mailoperations"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"strconv"
)

type ArchiveAssets struct{ db *sql.DB }

func NewArchiveAssets(db *sql.DB) *ArchiveAssets { return &ArchiveAssets{db} }

const assetJobColumns = `id,snapshot_id,state,actor_id,auth_version,config_signature,coalesce(lease_token,''),revision,last_id,processed,copied,missing,errors,skipped,total,reason,created_at`

func scanAssetJob(row scanner) (mailoperations.AssetJob, error) {
	var j mailoperations.AssetJob
	e := row.Scan(&j.ID, &j.Snapshot, &j.State, &j.ActorID, &j.AuthVersion, &j.Signature, &j.Lease, &j.Revision, &j.LastID, &j.Processed, &j.Copied, &j.Missing, &j.Errors, &j.Skipped, &j.Total, &j.Reason, &j.At)
	return j, e
}
func (r *ArchiveAssets) Page(ctx context.Context, a models.StaffProfile) (mailoperations.AssetPage, error) {
	p := mailoperations.AssetPage{Jobs: []mailoperations.AssetJob{}}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "mail.assets.read")
	if e != nil {
		return p, e
	}
	defer tx.Rollback()
	if e = mailAdminAccess(ctx, tx, a); e != nil {
		return p, e
	}
	e = tx.QueryRowContext(ctx, `SELECT s.id,(s.counts->>'document')::bigint FROM mail_archive.snapshots s JOIN mail_archive.current c ON c.snapshot_id=s.id`).Scan(&p.Snapshot, &p.Documents)
	if e != nil && e != sql.ErrNoRows {
		return p, e
	}
	if p.Snapshot > 0 {
		if e = tx.QueryRowContext(ctx, `SELECT (SELECT count(DISTINCT document_id)FROM mail_archive.asset_versions WHERE snapshot_id=$1),(SELECT count(*)FROM mail_archive.asset_states WHERE snapshot_id=$1 AND state='missing'),(SELECT count(*)FROM mail_archive.asset_states WHERE snapshot_id=$1 AND state IN('error','unsafe','size_mismatch'))`, p.Snapshot).Scan(&p.Verified, &p.Missing, &p.Errors); e != nil {
			return p, e
		}
	}
	rows, e := tx.QueryContext(ctx, `SELECT `+assetJobColumns+` FROM mail_archive.transfer_jobs ORDER BY id DESC LIMIT 10`)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		j, err := scanAssetJob(rows)
		if err != nil {
			e = err
			break
		}
		p.Jobs = append(p.Jobs, j)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	return p, tx.Commit()
}
func (r *ArchiveAssets) Command(ctx context.Context, a models.StaffProfile, c mailoperations.AssetCommand, signature string) (mailoperations.Result, error) {
	out := mailoperations.Result{Passed: true, Message: "Archive file transfer action saved. Originals and historical emails remain unchanged."}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "mail.assets."+c.Action)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230541)`); e != nil {
		return out, e
	}
	if e = mailAdminAccess(ctx, tx, a); e != nil {
		return out, e
	}
	digest := maildelivery.Hash([]any{c, signature})
	var oldDigest string
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT digest,result FROM mail_archive.asset_receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, c.RequestKey).Scan(&oldDigest, &raw)
	if e == nil {
		if digest != oldDigest {
			return out, services.ErrConflict
		}
		json.Unmarshal(raw, &out)
		out.Duplicate = true
		return out, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return out, e
	}
	var snapshot, total int64
	if e = tx.QueryRowContext(ctx, `SELECT s.id,(s.counts->>'document')::bigint FROM mail_archive.current c JOIN mail_archive.snapshots s ON s.id=c.snapshot_id`).Scan(&snapshot, &total); e != nil {
		return out, deliveryProblem("Activate a complete historical archive before transferring files.")
	}
	if c.Action == "start" {
		var active int
		if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM mail_archive.transfer_jobs WHERE state IN('queued','running')`).Scan(&active); e != nil {
			return out, e
		}
		if active > 0 {
			return out, deliveryProblem("An archive transfer is already active. Pause/cancel it or wait for completion.")
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO mail_archive.transfer_jobs(snapshot_id,state,actor_id,auth_version,config_signature,reason,total)VALUES($1,'queued',$2,$3,$4,$5,$6)`, snapshot, a.ID, a.AuthVersion, signature, c.Reason, total); e != nil {
			return out, e
		}
	} else {
		j, err := scanAssetJob(tx.QueryRowContext(ctx, `SELECT `+assetJobColumns+` FROM mail_archive.transfer_jobs WHERE id=$1 FOR UPDATE`, c.ID))
		if err != nil {
			return out, services.ErrNotFound
		}
		if c.Action == "resume" && j.Revision != c.Revision {
			return out, services.ErrConflict
		}
		if c.Action == "resume" {
			if j.State != "paused" || j.Snapshot != snapshot {
				return out, deliveryProblem("Resume only a paused transfer for the current archive.")
			}
			_, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='queued',actor_id=$2,auth_version=$3,config_signature=$4,revision=revision+1,lease_token=NULL,lease_until=NULL WHERE id=$1`, j.ID, a.ID, a.AuthVersion, signature)
		} else {
			if j.State == "complete" || j.State == "cancelled" {
				return out, services.ErrConflict
			}
			_, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='cancelled',revision=revision+1,lease_token=NULL,lease_until=NULL WHERE id=$1`, j.ID)
		}
		if e != nil {
			return out, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO mail_archive.asset_events(snapshot_id,document_id,job_id,actor_id,actor_label,state,detail)VALUES($1,0,$2,$3,$4,$5,$6)`, snapshot, j.ID, a.ID, a.FirstName+" "+a.LastName, c.Action, c.Reason); e != nil {
			return out, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_archive.asset_receipts(actor_id,request_key,digest,result)VALUES($1,$2,$3,$4)`, a.ID, c.RequestKey, digest, confirmationJSON(out)); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func (r *ArchiveAssets) Claim(ctx context.Context) (mailoperations.AssetJob, error) {
	ctx = recordaudit.WithSystem(ctx, "Archive file transfer worker", 0)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "mail.assets.claim")
	if e != nil {
		return mailoperations.AssetJob{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230541)`); e != nil {
		return mailoperations.AssetJob{}, e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='queued',lease_token=NULL,lease_until=NULL,revision=revision+1 WHERE state='running'AND lease_until<clock_timestamp()`); e != nil {
		return mailoperations.AssetJob{}, e
	}
	j, e := scanAssetJob(tx.QueryRowContext(ctx, `SELECT `+assetJobColumns+` FROM mail_archive.transfer_jobs WHERE state='queued'ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`))
	if e == sql.ErrNoRows {
		return j, tx.Commit()
	}
	if e != nil {
		return j, e
	}
	a := models.StaffProfile{ID: j.ActorID, AuthVersion: j.AuthVersion, Role: "admin"}
	if e = mailAdminAccess(ctx, tx, a); e != nil {
		_, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='paused',revision=revision+1 WHERE id=$1`, j.ID)
		if e != nil {
			return j, e
		}
		return mailoperations.AssetJob{}, tx.Commit()
	}
	j.Lease, e = deliveryNonce()
	if e != nil {
		return j, e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='running',lease_token=$2,lease_until=clock_timestamp()+interval '120 seconds',revision=revision+1 WHERE id=$1`, j.ID, j.Lease); e != nil {
		return j, e
	}
	j.State = "running"
	return j, tx.Commit()
}
func readArchiveTarget(ctx context.Context, tx *sql.Tx, snapshot, id int64) (mailoperations.AssetTarget, error) {
	t := mailoperations.AssetTarget{Snapshot: snapshot, ID: id}
	var file []byte
	e := tx.QueryRowContext(ctx, `SELECT d.data,coalesce(v.id,0),CASE WHEN f.id IS NOT NULL THEN jsonb_build_object('storage_key',f.storage_key,'name',f.name,'mime',f.mime,'size',f.size,'digest',f.digest)END FROM mail_archive.records d LEFT JOIN LATERAL(SELECT id,file_id FROM mail_archive.asset_versions WHERE snapshot_id=d.snapshot_id AND document_id=d.id ORDER BY id DESC LIMIT 1)v ON true LEFT JOIN documents.files f ON f.id=v.file_id WHERE d.snapshot_id=$1 AND d.kind='document'AND d.id=$2`, snapshot, id).Scan(&t.Data, &t.Version, &file)
	if e != nil {
		return t, e
	}
	var data map[string]json.RawMessage
	if e = json.Unmarshal(t.Data, &data); e != nil {
		return t, e
	}
	get := func(k string) string {
		var v string
		if json.Unmarshal(data[k], &v) == nil {
			return v
		}
		return string(data[k])
	}
	t.Path = get("document")
	t.Name = get("originalFileName")
	if t.Name == "" || t.Name == "null" {
		t.Name = "historical-document"
	}
	t.Expected, _ = strconv.ParseInt(get("size"), 10, 64)
	if len(file) > 0 && string(file) != "null" {
		var f models.FlightAsset
		var stored struct {
			StorageKey string `json:"storage_key"`
		}
		if e = json.Unmarshal(file, &stored); e != nil {
			return t, e
		}
		f.StorageKey = stored.StorageKey
		if e = json.Unmarshal(file, &f); e != nil {
			return t, e
		}
		t.File = &f
	}
	return t, nil
}
func (r *ArchiveAssets) Target(ctx context.Context, a models.StaffProfile, campaign, mail, doc int64, versions ...int64) (mailoperations.AssetTarget, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "mail.assets.target")
	if e != nil {
		return mailoperations.AssetTarget{}, e
	}
	defer tx.Rollback()
	if _, e = deliveryAccess(ctx, tx, a, campaign, false); e != nil {
		return mailoperations.AssetTarget{}, e
	}
	var snapshot int64
	e = tx.QueryRowContext(ctx, `SELECT m.snapshot_id FROM mail_archive.messages m JOIN mail_archive.current c ON c.snapshot_id=m.snapshot_id JOIN mail_archive.records l ON l.snapshot_id=m.snapshot_id AND l.kind='documentlookup'AND l.data->>'documentForTable'='4'AND(l.data->>'documentForId')::bigint=m.id AND(l.data->>'documentId')::bigint=$3 WHERE m.campaign_id=$1 AND m.id=$2 LIMIT 1`, campaign, mail, doc).Scan(&snapshot)
	if e != nil {
		return mailoperations.AssetTarget{}, services.ErrNotFound
	}
	target, e := readArchiveTarget(ctx, tx, snapshot, doc)
	if e != nil || len(versions) == 0 || versions[0] == 0 {
		return target, e
	}
	file := models.FlightAsset{}
	e = tx.QueryRowContext(ctx, `SELECT f.storage_key,f.name,f.mime,f.size,f.digest FROM mail_archive.asset_versions v JOIN documents.files f ON f.id=v.file_id WHERE v.snapshot_id=$1 AND v.document_id=$2 AND v.id=$3`, snapshot, doc, versions[0]).Scan(&file.StorageKey, &file.Name, &file.MIME, &file.Size, &file.Digest)
	if e == sql.ErrNoRows {
		return target, services.ErrNotFound
	}
	target.File = &file
	target.Version = versions[0]
	return target, e
}
func assetJobLive(ctx context.Context, tx *sql.Tx, j mailoperations.AssetJob) error {
	var live bool
	e := tx.QueryRowContext(ctx, `SELECT state='running'AND lease_token=$2 AND lease_until>clock_timestamp()AND snapshot_id=(SELECT snapshot_id FROM mail_archive.current)FROM mail_archive.transfer_jobs WHERE id=$1 FOR UPDATE`, j.ID, j.Lease).Scan(&live)
	if e != nil {
		return e
	}
	if !live {
		return services.ErrConflict
	}
	return mailAdminAccess(ctx, tx, models.StaffProfile{ID: j.ActorID, AuthVersion: j.AuthVersion, Role: "admin"})
}
func (r *ArchiveAssets) Next(ctx context.Context, j mailoperations.AssetJob) (mailoperations.AssetTarget, error) {
	ctx = recordaudit.WithSystem(ctx, "Archive file transfer worker", j.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "mail.assets.next")
	if e != nil {
		return mailoperations.AssetTarget{}, e
	}
	defer tx.Rollback()
	if e = assetJobLive(ctx, tx, j); e != nil {
		tx.Rollback()
		r.Pause(ctx, j, "Current archive or approving administrator changed; review before resuming.")
		return mailoperations.AssetTarget{}, nil
	}
	var id int64
	e = tx.QueryRowContext(ctx, `SELECT id FROM mail_archive.records WHERE snapshot_id=$1 AND kind='document'AND id>$2 ORDER BY id LIMIT 1`, j.Snapshot, j.LastID).Scan(&id)
	if e == sql.ErrNoRows {
		_, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='complete',lease_token=NULL,lease_until=NULL,revision=revision+1 WHERE id=$1`, j.ID)
		if e != nil {
			return mailoperations.AssetTarget{}, e
		}
		return mailoperations.AssetTarget{}, tx.Commit()
	}
	if e != nil {
		return mailoperations.AssetTarget{}, e
	}
	t, e := readArchiveTarget(ctx, tx, j.Snapshot, id)
	if e != nil {
		return t, e
	}
	return t, tx.Commit()
}
func (r *ArchiveAssets) Pause(ctx context.Context, j mailoperations.AssetJob, reason string) error {
	ctx = recordaudit.WithSystem(ctx, "Archive file transfer worker", j.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "mail.assets.pause")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='paused',lease_token=NULL,lease_until=NULL,revision=revision+1 WHERE id=$1 AND lease_token=$2 AND state='running'`, j.ID, j.Lease)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		if _, e = tx.ExecContext(ctx, `INSERT INTO mail_archive.asset_events(snapshot_id,document_id,job_id,requested_by,actor_label,state,detail)VALUES($1,0,$2,$3,'Archive transfer worker','paused',$4)`, j.Snapshot, j.ID, j.ActorID, reason); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func archiveAssetLock(ctx context.Context, tx *sql.Tx, t mailoperations.AssetTarget) error {
	_, e := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(617230440),pg_advisory_xact_lock_shared(617230430),pg_advisory_xact_lock(hashtextextended($1,617230543))`, fmt.Sprintf("%d:%d", t.Snapshot, t.ID))
	return e
}

// Retain a real file version in the shared document catalog without replacing newer native files.
func archiveBindFile(ctx context.Context, tx *sql.Tx, t mailoperations.AssetTarget, f models.FlightAsset, actor int64, method, reason string) (int64, error) {
	var id, revision int64
	var current *int64
	e := tx.QueryRowContext(ctx, `SELECT id,revision,current_file FROM documents.records WHERE legacy_id=$1 FOR UPDATE`, t.ID).Scan(&id, &revision, &current)
	fresh := e == sql.ErrNoRows
	if fresh {
		e = tx.QueryRowContext(ctx, `INSERT INTO documents.records(legacy_id,data,is_deleted)VALUES($1,$2,coalesce(($2::jsonb->>'rowStatus')::integer,1)<>1)RETURNING id,revision`, t.ID, string(t.Data)).Scan(&id, &revision)
	}
	if e != nil {
		return 0, e
	}
	var fileID int64
	e = tx.QueryRowContext(ctx, `SELECT id FROM documents.files WHERE document_id=$1 AND digest=$2 AND storage_key=$3 AND size=$4 ORDER BY id DESC LIMIT 1`, id, f.Digest, f.StorageKey, f.Size).Scan(&fileID)
	if e == sql.ErrNoRows {
		if !fresh {
			if e = tx.QueryRowContext(ctx, `SELECT greatest($2,coalesce(max(revision),0))+1 FROM documents.files WHERE document_id=$1`, id, revision).Scan(&revision); e != nil {
				return 0, e
			}
		}
		if e = tx.QueryRowContext(ctx, `INSERT INTO documents.files(document_id,revision,storage_key,name,mime,size,digest,created_at,created_by)VALUES($1,$2,$3,$4,$5,$6,$7,clock_timestamp(),CASE WHEN current_setting('record_audit.actor_kind',true)='user'THEN $8::bigint END)RETURNING id`, id, revision, f.StorageKey, f.Name, f.MIME, f.Size, f.Digest, actor).Scan(&fileID); e != nil {
			return 0, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE documents.records SET revision=$2,current_file=CASE WHEN current_file IS NULL OR EXISTS(SELECT 1 FROM documents.files old WHERE old.id=current_file AND old.digest='')THEN $3 ELSE current_file END WHERE id=$1`, id, revision, fileID); e != nil {
			return 0, e
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO documents.events(document_id,campaign_id,revision,actor_id,action,before_state,after_state)VALUES($1,0,$2,$3,'archive_file_retained','{}',$4)`, id, revision, actor, confirmationJSON(map[string]any{"method": method, "reason": reason, "file_id": fileID, "digest": f.Digest, "source_snapshot": t.Snapshot, "source_document": t.ID})); e != nil {
			return 0, e
		}
	} else if e != nil {
		return 0, e
	}
	var version int64
	if e = tx.QueryRowContext(ctx, `INSERT INTO mail_archive.asset_versions(snapshot_id,document_id,file_id,actor_id,requested_by,method,reason)VALUES($1,$2,$3,CASE WHEN current_setting('record_audit.actor_kind',true)='user'THEN $4::bigint END,$4,$5,$6)RETURNING id`, t.Snapshot, t.ID, fileID, actor, method, reason).Scan(&version); e != nil {
		return 0, e
	}
	return version, nil
}
func assetState(ctx context.Context, tx *sql.Tx, t mailoperations.AssetTarget, job *mailoperations.AssetJob, actor int64, state, detail string) error {
	var jobID any
	if job != nil {
		jobID = job.ID
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO mail_archive.asset_states(snapshot_id,document_id,state,detail,job_id)VALUES($1,$2,$3,$4,$5)ON CONFLICT(snapshot_id,document_id)DO UPDATE SET state=excluded.state,detail=excluded.detail,job_id=excluded.job_id,checked_at=clock_timestamp()`, t.Snapshot, t.ID, state, detail, jobID); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO mail_archive.asset_events(snapshot_id,document_id,job_id,actor_id,requested_by,actor_label,state,detail)VALUES($1,$2,$3,CASE WHEN current_setting('record_audit.actor_kind',true)='user'THEN $4::bigint END,$4,CASE WHEN $3::bigint IS NULL THEN 'Administrator attachment recovery'ELSE 'Archive file transfer worker'END,$5,$6)`, t.Snapshot, t.ID, jobID, actor, state, detail)
	return e
}
func (r *ArchiveAssets) Record(ctx context.Context, j mailoperations.AssetJob, t mailoperations.AssetTarget, file *models.FlightAsset, state, detail string) error {
	ctx = recordaudit.WithSystem(ctx, "Archive file transfer worker", j.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "mail.assets.record")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = assetJobLive(ctx, tx, j); e != nil {
		tx.Rollback()
		r.Pause(ctx, j, "Transfer authorization or archive changed before retaining a file.")
		return nil
	}
	if e = archiveAssetLock(ctx, tx, t); e != nil {
		return e
	}
	current, e := readArchiveTarget(ctx, tx, t.Snapshot, t.ID)
	if e != nil {
		return e
	}
	if file != nil && current.Version != t.Version {
		file = nil
		state = "skipped"
		detail = "A newer retained copy was supplied during this transfer."
	}
	if file != nil {
		if _, e = archiveBindFile(ctx, tx, t, *file, j.ActorID, "verified_copy", detail); e != nil {
			return e
		}
	}
	if e = assetState(ctx, tx, t, &j, j.ActorID, state, detail); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET last_id=$2,processed=processed+1,copied=copied+CASE WHEN $3='copied'THEN 1 ELSE 0 END,missing=missing+CASE WHEN $3='missing'THEN 1 ELSE 0 END,errors=errors+CASE WHEN $3 IN('error','unsafe','size_mismatch')THEN 1 ELSE 0 END,skipped=skipped+CASE WHEN $3='skipped'THEN 1 ELSE 0 END,lease_until=clock_timestamp()+interval '120 seconds',revision=revision+1 WHERE id=$1`, j.ID, t.ID, state); e != nil {
		return e
	}
	return tx.Commit()
}
func (r *ArchiveAssets) Upload(ctx context.Context, a models.StaffProfile, t mailoperations.AssetTarget, f models.FlightAsset, key, reason string) (int64, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "mail.assets.upload")
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	if e = mailAdminAccess(ctx, tx, a); e != nil {
		return 0, e
	}
	if e = archiveAssetLock(ctx, tx, t); e != nil {
		return 0, e
	}
	digest := maildelivery.Hash([]any{t.Snapshot, t.ID, t.Version, f.Digest, f.Name, key, reason})
	var oldDigest string
	var raw []byte
	e = tx.QueryRowContext(ctx, `SELECT digest,result FROM mail_archive.asset_receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, key).Scan(&oldDigest, &raw)
	if e == nil {
		if digest != oldDigest {
			return 0, services.ErrConflict
		}
		var result struct {
			Version int64 `json:"version"`
		}
		json.Unmarshal(raw, &result)
		return result.Version, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return 0, e
	}
	current, e := readArchiveTarget(ctx, tx, t.Snapshot, t.ID)
	if e != nil {
		return 0, e
	}
	if current.Version != t.Version {
		return 0, services.ErrConflict
	}
	version, e := archiveBindFile(ctx, tx, t, f, a.ID, "approved_upload", reason)
	if e != nil {
		return 0, e
	}
	if e = assetState(ctx, tx, t, nil, a.ID, "uploaded", reason); e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_archive.asset_receipts(actor_id,request_key,digest,result)VALUES($1,$2,$3,$4)`, a.ID, key, digest, confirmationJSON(map[string]int64{"version": version})); e != nil {
		return 0, e
	}
	return version, tx.Commit()
}

var _ services.ArchiveAssetsRepository = (*ArchiveAssets)(nil)

func (r *ArchiveAssets) Release(ctx context.Context, j mailoperations.AssetJob) error {
	ctx = recordaudit.WithSystem(ctx, "Archive file transfer worker", j.ActorID)
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "mail.assets.release")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `UPDATE mail_archive.transfer_jobs SET state='queued',lease_token=NULL,lease_until=NULL,revision=revision+1 WHERE id=$1 AND state='running'AND lease_token=$2`, j.ID, j.Lease); e != nil {
		return e
	}
	return tx.Commit()
}
