package mailarchive

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/lib/pq"
)

// ReprojectDates corrects only derived metadata, with an immutable before/after ledger.
// The complete original snapshot's checksum and every row checksum must match.
func ReprojectDates(ctx context.Context, db *sql.DB, path string) (Result, error) {
	m, e := Verify(path)
	if e != nil {
		return Result{}, e
	}
	out := Result{SHA: m.SHA, Messages: m.Counts["email_queue"], Rows: m.Rows}
	conn, e := db.Conn(ctx)
	if e != nil {
		return out, e
	}
	defer conn.Close()
	if _, e = conn.ExecContext(ctx, `SELECT pg_advisory_lock(617230520)`); e != nil {
		return out, e
	}
	defer conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(617230520)`)
	if e = conn.QueryRowContext(ctx, `SELECT id FROM mail_archive.snapshots WHERE digest=$1 AND state='complete'`, m.SHA).Scan(&out.Snapshot); e != nil {
		return out, e
	}
	var exists bool
	if e = conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mail_archive.projection_events WHERE snapshot_id=$1 AND version=2)`, out.Snapshot).Scan(&exists); e != nil {
		return out, e
	}
	if exists {
		out.Complete = true
		out.Resumed = true
		return out, nil
	}
	tx, e := conn.BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `CREATE TEMP TABLE date_projection(id bigint PRIMARY KEY,digest text,state text,queued_at timestamptz,desired_at timestamptz,sent_at timestamptz,opened_at timestamptz)ON COMMIT DROP`); e != nil {
		return out, e
	}
	stmt, e := tx.PrepareContext(ctx, pq.CopyIn("date_projection", "id", "digest", "state", "queued_at", "desired_at", "sent_at", "opened_at"))
	if e != nil {
		return out, e
	}
	defer stmt.Close()
	hash := sha256.New()
	e = scan(path, func(raw []byte, r Record) error {
		if r.Kind != "row" {
			return nil
		}
		hash.Write(raw)
		hash.Write([]byte{'\n'})
		if r.Table != "email_queue" {
			return nil
		}
		var d map[string]json.RawMessage
		if e := json.Unmarshal(r.Data, &d); e != nil {
			return e
		}
		s := func(k string) string { return value(d[k]) }
		state := "legacy_pending"
		if date(s("datetimeSent")) != nil {
			state = "legacy_sent"
		}
		if number(d["permanentFail"]) == 1 {
			state = "legacy_failed"
		}
		if number(d["rowStatus"]) != 1 {
			state = "legacy_deleted"
		}
		h := sha256.Sum256(r.Data)
		_, e := stmt.ExecContext(ctx, number(d["id"]), hex.EncodeToString(h[:]), state, date(s("datetimeQueued")), date(s("datetimeDesired")), date(s("datetimeSent")), date(s("datetimeOpen")))
		return e
	})
	if e != nil {
		return out, e
	}
	if _, e = stmt.ExecContext(ctx); e != nil {
		return out, e
	}
	if e = stmt.Close(); e != nil {
		return out, e
	}
	if hex.EncodeToString(hash.Sum(nil)) != m.SHA {
		return out, errors.New("Source changed during projection verification")
	}
	var matched, total int64
	if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM date_projection p JOIN mail_archive.messages m ON m.snapshot_id=$1 AND m.id=p.id AND m.digest=p.digest`, out.Snapshot).Scan(&matched); e != nil {
		return out, e
	}
	if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM mail_archive.messages WHERE snapshot_id=$1`, out.Snapshot).Scan(&total); e != nil {
		return out, e
	}
	if matched != m.Counts["email_queue"] || total != matched {
		return out, errors.New("Original row checksums or counts differ; no projection was changed")
	}
	var before, after []byte
	counts := `SELECT jsonb_build_object('states',(SELECT jsonb_object_agg(state,n)FROM(SELECT state,count(*)n FROM mail_archive.messages WHERE snapshot_id=$1 GROUP BY state)x),'queued',(SELECT count(*)FROM mail_archive.messages WHERE snapshot_id=$1 AND queued_at IS NOT NULL),'sent',(SELECT count(*)FROM mail_archive.messages WHERE snapshot_id=$1 AND sent_at IS NOT NULL),'opened',(SELECT count(*)FROM mail_archive.messages WHERE snapshot_id=$1 AND opened_at IS NOT NULL))`
	if e = tx.QueryRowContext(ctx, counts, out.Snapshot).Scan(&before); e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT set_config('mail_archive.projection','fractional_dates_v2',true)`); e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `UPDATE mail_archive.messages m SET state=p.state,queued_at=p.queued_at,desired_at=p.desired_at,sent_at=p.sent_at,opened_at=p.opened_at FROM date_projection p WHERE m.snapshot_id=$1 AND m.id=p.id AND ROW(m.state,m.queued_at,m.desired_at,m.sent_at,m.opened_at)IS DISTINCT FROM ROW(p.state,p.queued_at,p.desired_at,p.sent_at,p.opened_at)`, out.Snapshot); e != nil {
		return out, e
	}
	if e = tx.QueryRowContext(ctx, counts, out.Snapshot).Scan(&after); e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_archive.projection_events(snapshot_id,version,source_digest,reason,actor_label,before_counts,after_counts)VALUES($1,2,$2,'Recognize MySQL fractional-second timestamps; original payloads and native delivery evidence remain unchanged.','Mail archive projection CLI',$3,$4)`, out.Snapshot, m.SHA, string(before), string(after)); e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	out.Complete = true
	return out, nil
}
