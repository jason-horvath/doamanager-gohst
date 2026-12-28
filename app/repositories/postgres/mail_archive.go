package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"gohst/app/mailarchive"
	"gohst/app/models"
	"gohst/app/proposalmail"
	"time"
)

func (r *ProposalMail) Archive(ctx context.Context, a models.StaffProfile, c, id int64) (proposalmail.Archive, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out := proposalmail.Archive{CampaignID: c, ID: id, Fields: []proposalmail.SourceField{}, Attachments: []proposalmail.Attachment{}}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "proposal.mail.archive.read")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	campaign, e := deliveryAccess(ctx, tx, a, c, false)
	if e != nil {
		return out, e
	}
	out.Campaign = campaign.DisplayName()
	var cold []byte
	var size int
	var actor, recipient, vendor, kind string
	e = tx.QueryRowContext(ctx, `SELECT m.snapshot_id,s.captured_at,s.completed_at,m.digest,m.raw_bytes,m.subject,m.source_actor,m.recipient,m.vendor,m.type_label,b.compressed FROM mail_archive.messages m JOIN mail_archive.current active ON active.snapshot_id=m.snapshot_id JOIN mail_archive.snapshots s ON s.id=m.snapshot_id AND s.state='complete'JOIN mail_archive.contents b ON b.snapshot_id=m.snapshot_id AND b.id=m.id WHERE m.campaign_id=$1 AND m.id=$2`, c, id).Scan(&out.Snapshot, &out.CapturedAt, &out.ImportedAt, &out.SHA, &size, &out.Subject, &actor, &recipient, &vendor, &kind, &cold)
	if e != nil {
		return out, e
	}
	raw, e := mailarchive.Decode(cold, 8<<20)
	if e != nil {
		return out, e
	}
	digest := sha256.Sum256(raw)
	if len(raw) != size || hex.EncodeToString(digest[:]) != out.SHA {
		return out, deliveryProblem("Archived source checksum does not match retained content")
	}
	out.Original = raw
	var source map[string]json.RawMessage
	if e = json.Unmarshal(raw, &source); e != nil {
		return out, e
	}
	text := func(key string) string {
		var v string
		if json.Unmarshal(source[key], &v) == nil {
			return v
		}
		if string(source[key]) == "null" {
			return "Unknown / source null"
		}
		return string(source[key])
	}
	out.Body = text("message")
	out.Fields = append(out.Fields, proposalmail.SourceField{Label: "Captured recipient name", Value: recipient}, proposalmail.SourceField{Label: "Captured vendor", Value: vendor}, proposalmail.SourceField{Label: "Original email type", Value: kind}, proposalmail.SourceField{Label: "Source actor (not native authorization)", Value: actor})
	for _, f := range []struct{ key, label string }{{"to", "Original To"}, {"cc", "Original CC"}, {"fromName", "Original sender name"}, {"fromEmail", "Original sender address"}, {"datetimeQueued", "Queued · raw source time"}, {"datetimeDesired", "Desired · raw source time"}, {"datetimeSent", "Marked sent · raw source time"}, {"datetimeOpen", "Tracking open · raw source time"}, {"rowStatus", "Original row status"}, {"permanentFail", "Original permanent-failure flag"}, {"failedAttempts", "Original failed-attempt count"}, {"parentId", "Original parent message ID"}, {"massMessageId", "Original batch ID"}, {"contactId", "Original contact ID"}, {"companyId", "Original explicit company ID"}, {"employeeId", "Original employee recipient ID"}, {"userId", "Original initiating user ID"}, {"fromId", "Original sender account ID"}, {"attachments", "Original attachment field"}, {"useTemplate", "Original template flag"}} {
		out.Fields = append(out.Fields, proposalmail.SourceField{Label: f.label, Value: text(f.key)})
	}
	rows, e := tx.QueryContext(ctx, `SELECT l.id,(l.data->>'documentId')::bigint,coalesce(nullif(d.data->>'originalFileName',''),d.data->>'title','Unresolved source document'),coalesce(d.data->>'document',''),coalesce(l.data->>'rowStatus','Unknown'),coalesce(d.data->>'rowStatus','Unknown'),coalesce(v.id,0),coalesce(f.name,''),coalesce(f.digest,''),coalesce(f.size,0),coalesce(v.method,''),coalesce(st.state,'unchecked'),coalesce(st.detail,''),coalesce((SELECT jsonb_agg(x ORDER BY x.id DESC)FROM(SELECT av.id,fv.name,av.method,av.reason,av.created_at AS at,coalesce(nullif(trim(concat_ws(' ',u.firstname,u.lastname)),''),'Archive transfer worker')actor FROM mail_archive.asset_versions av JOIN documents.files fv ON fv.id=av.file_id LEFT JOIN users u ON u.id=av.actor_id WHERE av.snapshot_id=l.snapshot_id AND av.document_id=(l.data->>'documentId')::bigint ORDER BY av.id DESC LIMIT 10)x),'[]')FROM mail_archive.records l LEFT JOIN mail_archive.records d ON d.snapshot_id=l.snapshot_id AND d.kind='document'AND d.id=(l.data->>'documentId')::bigint LEFT JOIN LATERAL(SELECT id,file_id,method FROM mail_archive.asset_versions WHERE snapshot_id=l.snapshot_id AND document_id=(l.data->>'documentId')::bigint ORDER BY id DESC LIMIT 1)v ON true LEFT JOIN documents.files f ON f.id=v.file_id LEFT JOIN mail_archive.asset_states st ON st.snapshot_id=l.snapshot_id AND st.document_id=(l.data->>'documentId')::bigint WHERE l.snapshot_id=$1 AND l.kind='documentlookup'AND l.data->>'documentForTable'='4'AND(l.data->>'documentForId')::bigint=$2 ORDER BY l.id LIMIT 501`, out.Snapshot, id)
	if e != nil {
		return out, e
	}
	for rows.Next() {
		var f proposalmail.Attachment
		var history []byte
		if e = rows.Scan(&f.LinkID, &f.DocumentID, &f.Name, &f.SourcePath, &f.LinkStatus, &f.DocumentStatus, &f.Version, &f.FileName, &f.Digest, &f.Size, &f.Method, &f.State, &f.Detail, &history); e != nil {
			break
		}
		if e = json.Unmarshal(history, &f.History); e != nil {
			break
		}
		out.Attachments = append(out.Attachments, f)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return out, e
	}
	if len(out.Attachments) > 500 {
		return out, deliveryProblem("More than 500 source attachment links: use the retained source export for this message")
	}
	return out, tx.Commit()
}
