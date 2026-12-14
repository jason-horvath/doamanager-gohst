package postgres

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
)

const downloadColumns = `j.id,j.campaign_id,j.campaign,j.actor_id,j.auth_version,j.kind,j.state,j.name,j.progress,j.current,j.total,j.completed,j.error,j.warnings,j.asset,j.storage_key,j.payload,j.manifest,j.lease_token,j.attempts,j.created_at,j.expires_at,j.expires_at<=clock_timestamp(),j.retry_of`

func scanDownload(row scanner) (models.DownloadJob, error) {
	var j models.DownloadJob
	var w, asset []byte
	e := row.Scan(&j.ID, &j.CampaignID, &j.Campaign, &j.ActorID, &j.AuthVersion, &j.Kind, &j.State, &j.Name, &j.Progress, &j.Current, &j.Total, &j.Completed, &j.Error, &w, &asset, &j.Key, &j.Payload, &j.Manifest, &j.Lease, &j.Attempts, &j.CreatedAt, &j.ExpiresAt, &j.Expired, &j.RetryOf)
	if e == nil {
		e = json.Unmarshal(w, &j.Warnings)
	}
	if e == nil {
		e = json.Unmarshal(asset, &j.Asset)
	}
	return j, e
}
func downloadAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, write bool) error {
	if a.Role != "admin" {
		return services.ErrForbidden
	}
	if c > 0 {
		p, _, e := documentAccess(ctx, tx, a, c, 0, write)
		if e == nil && write && p.RowStatus != 1 {
			return services.ErrDeleted
		}
		return e
	}
	var valid bool
	e := tx.QueryRowContext(ctx, `SELECT u.active AND r.name='admin' AND u.auth_version=$2 FROM users u JOIN roles r ON r.id=u.role_id WHERE u.id=$1 FOR SHARE OF u`, a.ID, a.AuthVersion).Scan(&valid)
	if e == nil && !valid {
		return services.ErrForbidden
	}
	return e
}
func (r *CampaignDownloads) Jobs(ctx context.Context, a models.StaffProfile, c int64, page int) ([]models.DownloadJob, int64, error) {
	out := []models.DownloadJob{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_download.go.Jobs")
	if e != nil {
		return out, 0, e
	}
	defer tx.Rollback()
	if e = downloadAccess(ctx, tx, a, c, false); e != nil {
		return out, 0, e
	}
	var total int64
	e = tx.QueryRowContext(ctx, `SELECT count(*) FROM downloads.jobs WHERE actor_id=$1 AND ($2::bigint=0 OR campaign_id=$2)`, a.ID, c).Scan(&total)
	if e != nil {
		return out, 0, e
	}
	columns := stringsReplacePayload(downloadColumns)
	rows, e := tx.QueryContext(ctx, `SELECT `+columns+` FROM downloads.jobs j WHERE actor_id=$1 AND ($2::bigint=0 OR campaign_id=$2) ORDER BY CASE WHEN state IN('queued','running') AND expires_at>clock_timestamp() THEN 0 ELSE 1 END,id DESC LIMIT 20 OFFSET $3`, a.ID, c, (page-1)*20)
	if e != nil {
		return out, 0, e
	}
	for rows.Next() {
		j, err := scanDownload(rows)
		if err != nil {
			e = err
			break
		}
		out = append(out, j)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, 0, e
	}
	return out, total, tx.Commit()
}
func (r *CampaignDownloads) Job(ctx context.Context, a models.StaffProfile, c, id int64) (models.DownloadJob, error) {
	var j models.DownloadJob
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_download.go.Job")
	if e != nil {
		return j, e
	}
	defer tx.Rollback()
	if e = downloadAccess(ctx, tx, a, c, false); e != nil {
		return j, e
	}
	j, e = scanDownload(tx.QueryRowContext(ctx, `SELECT `+downloadColumns+` FROM downloads.jobs j WHERE id=$1 AND actor_id=$2 AND ($3::bigint=0 OR campaign_id=$3)`, id, a.ID, c))
	if e != nil {
		return j, e
	}
	if e = downloadAccess(ctx, tx, a, j.CampaignID, false); e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func (r *CampaignDownloads) Enqueue(ctx context.Context, a models.StaffProfile, p models.DownloadPayload) (models.DownloadJob, error) {
	var j models.DownloadJob
	c := p.Source.PDF.Document.Campaign.ID
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_download.go.Enqueue")
	if e != nil {
		return j, e
	}
	defer tx.Rollback()
	// Actor advisory lock serializes different campaigns and the shared three-job limit.
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(713318,$1::int)`, a.ID); e != nil {
		return j, e
	}
	if e = downloadAccess(ctx, tx, a, c, true); e != nil {
		return j, e
	}
	request := sha256.Sum256([]byte(downloadJSON(struct {
		Options models.DownloadOptions
		Retry   int64
	}{p.Options, p.RetryOf})))
	hash := hex.EncodeToString(request[:])
	var id int64
	created := false
	var old string
	e = tx.QueryRowContext(ctx, `SELECT job_id,request_hash FROM downloads.receipts WHERE actor_id=$1 AND campaign_id=$2 AND request_key=$3`, a.ID, c, p.Options.RequestKey).Scan(&id, &old)
	if e == nil {
		if old != hash {
			return j, services.ErrConflict
		}
	} else if e == sql.ErrNoRows {
		e = tx.QueryRowContext(ctx, `SELECT id FROM downloads.jobs WHERE actor_id=$1 AND campaign_id=$2 AND expires_at>clock_timestamp() AND state IN('queued','running') AND (kind='photos' AND $3='photos' OR fingerprint=$4) ORDER BY id LIMIT 1`, a.ID, c, p.Options.Kind, p.Fingerprint).Scan(&id)
		if e == sql.ErrNoRows {
			var active int
			if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM downloads.jobs WHERE actor_id=$1 AND state IN('queued','running') AND expires_at>clock_timestamp()`, a.ID).Scan(&active); e != nil {
				return j, e
			}
			if active >= 3 {
				return j, &services.ValidationError{Fields: map[string]string{"_form": "Three downloads are already active. Wait for one to finish or cancel it in Downloads."}}
			}
			e = tx.QueryRowContext(ctx, `INSERT INTO downloads.jobs(campaign_id,campaign,actor_id,auth_version,kind,name,payload,request_key,request_hash,fingerprint,retry_of,total,warnings) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING id`, c, p.Source.PDF.Document.Campaign.DisplayName(), a.ID, a.AuthVersion, p.Options.Kind, p.Name, downloadJSON(p), p.Options.RequestKey, hash, p.Fingerprint, p.RetryOf, len(p.Members), downloadJSON(p.Source.Warnings)).Scan(&id)
			if e != nil {
				return j, e
			}
			created = true
			if _, e = tx.ExecContext(ctx, `INSERT INTO downloads.events(job_id,actor_id,action) VALUES($1,$2,'requested')`, id, a.ID); e != nil {
				return j, e
			}
		} else if e != nil {
			return j, e
		}
	} else {
		return j, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO downloads.receipts(actor_id,campaign_id,request_key,request_hash,job_id) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, a.ID, c, p.Options.RequestKey, hash, id); e != nil {
		return j, e
	}
	if created && p.RetryOf > 0 {
		if _, e = tx.ExecContext(ctx, `INSERT INTO downloads.parts(job_id,ordinal,file) SELECT $1,p.ordinal,p.file FROM downloads.parts p JOIN downloads.jobs old ON old.id=p.job_id WHERE old.id=$2 AND old.actor_id=$3 AND old.campaign_id=$4 AND old.state IN('failed','cancelled') AND old.expires_at>clock_timestamp() ON CONFLICT DO NOTHING`, id, p.RetryOf, a.ID, c); e != nil {
			return j, e
		}
	}
	j, e = scanDownload(tx.QueryRowContext(ctx, `SELECT `+downloadColumns+` FROM downloads.jobs j WHERE id=$1`, id))
	if e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func (r *CampaignDownloads) Cancel(ctx context.Context, a models.StaffProfile, c, id int64) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "campaign_download.go.Cancel")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = downloadAccess(ctx, tx, a, c, false); e != nil {
		return e
	}
	res, e := tx.ExecContext(ctx, `UPDATE downloads.jobs SET state='cancelled',lease_token='',lease_until=NULL,finished_at=clock_timestamp() WHERE id=$1 AND actor_id=$2 AND ($3::bigint=0 OR campaign_id=$3) AND state IN('queued','running')`, id, a.ID, c)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return services.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO downloads.events(job_id,actor_id,action) VALUES($1,$2,'cancelled')`, id, a.ID); e != nil {
		return e
	}
	return tx.Commit()
}
func (r *CampaignDownloads) Claim(ctx context.Context) (models.DownloadJob, error) {
	var j models.DownloadJob
	tx, e := beginTrackedTx(ctx, r.db, nil, nil, "campaign_download.go.Claim")
	if e != nil {
		return j, e
	}
	defer tx.Rollback()
	var id int64
	e = tx.QueryRowContext(ctx, `SELECT id FROM downloads.jobs WHERE expires_at>clock_timestamp() AND (state='queued' OR state='running' AND lease_until<clock_timestamp()) ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id)
	if e != nil {
		return j, e
	}
	var token [24]byte
	if _, e = rand.Read(token[:]); e != nil {
		return j, e
	}
	_, e = tx.ExecContext(ctx, `UPDATE downloads.jobs SET state='running',lease_token=$2,lease_until=clock_timestamp()+interval '2 minutes',attempts=attempts+1 WHERE id=$1`, id, hex.EncodeToString(token[:]))
	if e != nil {
		return j, e
	}
	j, e = scanDownload(tx.QueryRowContext(ctx, `SELECT `+downloadColumns+` FROM downloads.jobs j WHERE id=$1`, id))
	if e != nil {
		return j, e
	}
	return j, tx.Commit()
}
func (r *CampaignDownloads) Alive(ctx context.Context, j models.DownloadJob) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, j, "campaign_download.go.Alive")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = downloadAccess(ctx, tx, models.StaffProfile{ID: j.ActorID, Role: "admin", AuthVersion: j.AuthVersion}, j.CampaignID, false); e != nil {
		return e
	}
	res, e := tx.ExecContext(ctx, `UPDATE downloads.jobs SET lease_until=clock_timestamp()+interval '2 minutes' WHERE id=$1 AND lease_token=$2 AND state='running' AND lease_until>clock_timestamp() AND expires_at>clock_timestamp()`, j.ID, j.Lease)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return services.ErrConflict
	}
	return tx.Commit()
}
func (r *CampaignDownloads) Progress(ctx context.Context, j models.DownloadJob, completed, percent int, label string) error {
	res, e := trackedExec(ctx, r.db, j, "postgres.campaign_download.go.Progress", `UPDATE downloads.jobs SET completed=greatest(completed,$3),progress=greatest(progress,$4),current=$5 WHERE id=$1 AND lease_token=$2 AND state='running' AND lease_until>clock_timestamp() AND expires_at>clock_timestamp()`, j.ID, j.Lease, completed, percent, label)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return services.ErrConflict
	}
	return nil
}
func (r *CampaignDownloads) Parts(ctx context.Context, j models.DownloadJob) (map[int]models.DownloadFile, error) {
	out := map[int]models.DownloadFile{}
	rows, e := r.db.QueryContext(ctx, `SELECT ordinal,file FROM downloads.parts WHERE job_id=$1`, j.ID)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var n int
		var raw []byte
		var f models.DownloadFile
		if e = rows.Scan(&n, &raw); e != nil {
			return out, e
		}
		if e = json.Unmarshal(raw, &f); e != nil {
			return out, e
		}
		out[n] = f
	}
	return out, rows.Err()
}
func (r *CampaignDownloads) Checkpoint(ctx context.Context, j models.DownloadJob, n int, f models.DownloadFile) error {
	res, e := trackedExec(ctx, r.db, j, "postgres.campaign_download.go.Checkpoint", `INSERT INTO downloads.parts(job_id,ordinal,file) SELECT id,$3,$4::jsonb FROM downloads.jobs WHERE id=$1 AND lease_token=$2 AND state='running' AND lease_until>clock_timestamp() AND expires_at>clock_timestamp() FOR UPDATE ON CONFLICT DO NOTHING`, j.ID, j.Lease, n, downloadJSON(f))
	if e != nil {
		return e
	}
	count, _ := res.RowsAffected()
	if count == 0 {
		return services.ErrConflict
	}
	return nil
}
func (r *CampaignDownloads) Finish(ctx context.Context, j models.DownloadJob, asset models.FlightAsset, manifest []models.DownloadMember, warnings []string, message string) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, j, "campaign_download.go.Finish")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	state := "ready"
	if message != "" {
		state = "failed"
	} else if e = downloadAccess(ctx, tx, models.StaffProfile{ID: j.ActorID, Role: "admin", AuthVersion: j.AuthVersion}, j.CampaignID, false); e != nil {
		return e
	}
	res, e := tx.ExecContext(ctx, `UPDATE downloads.jobs SET state=$3,progress=CASE WHEN $3='ready' THEN 100 ELSE progress END,completed=CASE WHEN $3='ready' THEN total ELSE completed END,current='',asset=$4,storage_key=$5,manifest=$6,warnings=$7,error=$8,finished_at=clock_timestamp(),expires_at=CASE WHEN $3='ready' THEN clock_timestamp()+interval '24 hours' ELSE expires_at END,lease_until=NULL WHERE id=$1 AND lease_token=$2 AND state='running' AND lease_until>clock_timestamp() AND expires_at>clock_timestamp()`, j.ID, j.Lease, state, downloadJSON(asset), asset.StorageKey, downloadJSON(manifest), downloadJSON(warnings), message)
	if e != nil {
		return e
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return services.ErrConflict
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO downloads.events(job_id,actor_id,action,data) VALUES($1,$2,$3,jsonb_build_object('digest',$4::text))`, j.ID, j.ActorID, state, asset.Digest); e != nil {
		return e
	}
	if state == "ready" {
		_, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: fmt.Sprintf("download:%d:ready", j.ID), EventType: "campaign_download_ready", Category: "sales", SubjectType: "proposal", SubjectID: j.CampaignID, CampaignID: j.CampaignID, ActorID: j.ActorID, Title: "Campaign download ready", Summary: j.Name, Metadata: map[string]any{"downloadJobId": j.ID}})
		if e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (r *CampaignDownloads) LiveKeys(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	rows, e := r.db.QueryContext(ctx, `SELECT storage_key,payload FROM downloads.jobs WHERE expires_at>clock_timestamp()`)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var k string
		var raw []byte
		if e = rows.Scan(&k, &raw); e != nil {
			break
		}
		out[k] = true
		var p models.DownloadPayload
		if e = json.Unmarshal(raw, &p); e != nil {
			break
		}
		for _, f := range p.Files {
			out[f.Key] = true
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	rows, e = r.db.QueryContext(ctx, `SELECT p.file->>'key' FROM downloads.parts p JOIN downloads.jobs j ON j.id=p.job_id WHERE j.expires_at>clock_timestamp()`)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if e = rows.Scan(&k); e != nil {
			return out, e
		}
		out[k] = true
	}
	return out, rows.Err()
}

func stringsReplacePayload(s string) string {
	return strings.Replace(strings.Replace(s, "j.payload,", "'{}'::jsonb,", 1), "j.manifest,", "'[]'::jsonb,", 1)
}
