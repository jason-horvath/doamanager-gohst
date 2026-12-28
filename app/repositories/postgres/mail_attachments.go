package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"gohst/app/services"
	"strings"
	"time"
)

type MailAttachments struct{ db *sql.DB }

func NewMailAttachments(db *sql.DB) *MailAttachments { return &MailAttachments{db} }

const attachmentLinkAllowed = `(l.owner_type=2 AND l.owner_id=e.campaign_id AND l.vendor_id=0 OR l.owner_type=6 AND l.owner_id=e.campaign_id AND l.vendor_id=e.company_id)`
const attachmentColumns = `f.id,d.id,l.id,d.revision,md5(to_jsonb(l)::text),f.name,f.mime,f.size,f.digest,f.storage_key`

func scanMailAttachment(row scanner) (maildelivery.Attachment, error) {
	var f maildelivery.Attachment
	e := row.Scan(&f.FileID, &f.DocumentID, &f.LinkID, &f.DocumentRevision, &f.LinkProof, &f.Name, &f.MIME, &f.Size, &f.Digest, &f.StorageKey)
	f.Valid = e == nil
	return f, e
}

// One indexed batch reads metadata only, including current authorization and freshness.
func deliveryAttachmentState(ctx context.Context, tx *sql.Tx, notices []maildelivery.Notice) error {
	if len(notices) == 0 {
		return nil
	}
	ids := []int64{}
	byID := map[int64]*maildelivery.Notice{}
	for i := range notices {
		n := &notices[i]
		ids = append(ids, n.ID)
		byID[n.ID] = n
	}
	rows, e := tx.QueryContext(ctx, `SELECT e.id,coalesce(a.revision,0),coalesce(jsonb_agg(jsonb_build_object('file_id',f.id,'document_id',s.document_id,'link_id',s.link_id,'document_revision',s.document_revision,'link_proof',s.link_proof,'name',f.name,'mime',f.mime,'size',f.size,'sha256',f.digest,'storage',f.storage_key,'valid',d.id IS NOT NULL AND NOT d.is_deleted AND d.revision=s.document_revision AND d.current_file=s.file_id AND NOT l.is_deleted AND md5(to_jsonb(l)::text)=s.link_proof AND `+attachmentLinkAllowed+`)ORDER BY s.position)FILTER(WHERE s.file_id IS NOT NULL),'[]')FROM mail_queue.envelopes e LEFT JOIN mail_queue.attachment_sets a ON a.notice_id=e.id LEFT JOIN mail_queue.attachment_selections s ON s.notice_id=e.id LEFT JOIN documents.records d ON d.id=s.document_id LEFT JOIN documents.files f ON f.id=s.file_id LEFT JOIN documents.links l ON l.id=s.link_id WHERE e.id=ANY($1)GROUP BY e.id,a.revision`, pq.Array(ids))
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, revision int64
		var raw []byte
		if e = rows.Scan(&id, &revision, &raw); e != nil {
			return e
		}
		n := byID[id]
		n.AttachmentRevision = revision
		var files []struct {
			maildelivery.Attachment
			Storage string `json:"storage"`
			Current bool   `json:"valid"`
		}
		if e = json.Unmarshal(raw, &files); e != nil {
			return e
		}
		n.Attachments = []maildelivery.Attachment{}
		for _, v := range files {
			f := v.Attachment
			f.StorageKey = v.Storage
			f.Valid = v.Current
			n.Attachments = append(n.Attachments, f)
			if !f.Valid {
				n.Diagnostics = append(n.Diagnostics, "A selected attachment changed or is unavailable. Review the file selection before first approval; for retained email, publish a fresh notice.")
			}
		}
		if revision > 0 {
			n.Proof = maildelivery.Hash([]any{n.Proof, revision, n.Attachments, n.Diagnostics})
		}
	}
	return rows.Err()
}
func deliveryAttachmentLocks(ctx context.Context, tx *sql.Tx, c int64, ids []int64) error {
	for _, q := range []string{`SELECT pg_advisory_xact_lock_shared(617230440),pg_advisory_xact_lock_shared(617230430)`, `SELECT notice_id FROM mail_queue.attachment_sets WHERE notice_id=ANY($1)ORDER BY notice_id FOR SHARE`, `SELECT d.id FROM documents.records d JOIN mail_queue.attachment_selections s ON s.document_id=d.id WHERE s.notice_id=ANY($1)ORDER BY d.id FOR SHARE OF d`, `SELECT l.id FROM documents.links l JOIN mail_queue.attachment_selections s ON s.link_id=l.id WHERE s.notice_id=ANY($1)ORDER BY l.id FOR SHARE OF l`} {
		var args []any
		if strings.Contains(q, "$1") {
			args = []any{pq.Array(ids)}
		}
		rows, e := tx.QueryContext(ctx, q, args...)
		if e != nil {
			return e
		}
		for rows.Next() {
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
	}
	return nil
}
func (r *MailAttachments) Prepare(ctx context.Context, a models.StaffProfile, c int64, ids []int64) ([]maildelivery.Notice, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "mail.attachments.prepare")
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if _, e = deliveryAccess(ctx, tx, a, c, false); e != nil {
		return nil, e
	}
	selectedIDs := []int64{}
	selected, e := tx.QueryContext(ctx, `SELECT DISTINCT s.notice_id FROM mail_queue.attachment_selections s JOIN mail_queue.envelopes e ON e.id=s.notice_id WHERE e.campaign_id=$1 AND s.notice_id=ANY($2)AND NOT EXISTS(SELECT 1 FROM confirmation.delivery_messages m WHERE m.notice_id=s.notice_id)ORDER BY s.notice_id`, c, pq.Array(ids))
	if e != nil {
		return nil, e
	}
	for selected.Next() {
		var id int64
		if e = selected.Scan(&id); e != nil {
			break
		}
		selectedIDs = append(selectedIDs, id)
	}
	if e == nil {
		e = selected.Err()
	}
	selected.Close()
	if e != nil {
		return nil, e
	}
	if len(selectedIDs) == 0 {
		return nil, tx.Commit()
	}
	rows, e := deliveryRead(ctx, tx, c, selectedIDs, true)
	if e != nil {
		return nil, e
	}
	if len(rows) != len(selectedIDs) {
		return nil, services.ErrNotFound
	}
	return rows, tx.Commit()
}
func (r *MailAttachments) Page(ctx context.Context, a models.StaffProfile, c, id int64, q maildelivery.AttachmentQuery) (maildelivery.AttachmentPage, error) {
	p := maildelivery.AttachmentPage{CampaignID: c, NoticeID: id, Candidates: []maildelivery.Attachment{}, Selected: []maildelivery.Attachment{}, History: []maildelivery.AttachmentEvent{}, Query: q}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "mail.attachments.read")
	if e != nil {
		return p, e
	}
	defer tx.Rollback()
	if _, e = deliveryAccess(ctx, tx, a, c, false); e != nil {
		return p, e
	}
	ns, e := deliveryRead(ctx, tx, c, []int64{id}, false)
	if e != nil {
		return p, e
	}
	if len(ns) != 1 {
		return p, services.ErrNotFound
	}
	n := ns[0]
	if n.Kind == "staff_copy" {
		return p, services.ErrNotFound
	}
	p.Recipient = n.Email
	p.Vendor = n.Vendor
	p.State = n.State
	p.Revision = n.AttachmentRevision
	p.Selected = n.Attachments
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM confirmation.delivery_messages WHERE notice_id=$1),state<>'prepared' FROM mail_queue.envelopes WHERE id=$1`, id).Scan(&p.Captured, &p.Frozen); e != nil {
		return p, e
	}
	p.Frozen = p.Frozen || p.Captured
	rows, e := tx.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM mail_queue.envelopes e JOIN documents.links l ON `+attachmentLinkAllowed+` JOIN documents.records d ON d.id=l.document_id AND NOT d.is_deleted JOIN documents.files f ON f.id=d.current_file WHERE e.id=$1 AND NOT l.is_deleted AND length(f.digest)=64 AND f.storage_key LIKE 'native/%' AND f.size BETWEEN 1 AND $2 AND($3=''OR concat_ws(' ',f.name,d.data->>'title')ILIKE $4)ORDER BY d.id DESC,l.id LIMIT 26 OFFSET $5`, id, maildelivery.MaxAttachmentBytes, q.Query, literalSearch(q.Query), (q.Page-1)*25)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		f, err := scanMailAttachment(rows)
		if err != nil {
			e = err
			break
		}
		p.Candidates = append(p.Candidates, f)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	p.More = len(p.Candidates) > 25
	if p.More {
		p.Candidates = p.Candidates[:25]
	}
	rows, e = tx.QueryContext(ctx, `SELECT ev.revision,trim(concat_ws(' ',u.firstname,u.lastname)),ev.reason,ev.created_at::text,ev.after_state FROM mail_queue.attachment_events ev JOIN users u ON u.id=ev.actor_id WHERE ev.notice_id=$1 ORDER BY ev.id DESC LIMIT 26 OFFSET $2`, id, (q.HistoryPage-1)*25)
	if e != nil {
		return p, e
	}
	for rows.Next() {
		var v maildelivery.AttachmentEvent
		var raw []byte
		if e = rows.Scan(&v.Revision, &v.Actor, &v.Reason, &v.At, &raw); e != nil {
			break
		}
		if e = json.Unmarshal(raw, &v.Files); e != nil {
			break
		}
		p.History = append(p.History, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return p, e
	}
	p.HistoryMore = len(p.History) > 25
	if p.HistoryMore {
		p.History = p.History[:25]
	}
	return p, tx.Commit()
}
func (r *MailAttachments) Save(ctx context.Context, a models.StaffProfile, c, id int64, cmd maildelivery.AttachmentCommand) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "mail.attachments.save")
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	if _, e = deliveryAccess(ctx, tx, a, c, true); e != nil {
		return 0, e
	}
	if e = deliveryAttachmentLocks(ctx, tx, c, []int64{id}); e != nil {
		return 0, e
	}
	var state string
	var frozen bool
	if e = tx.QueryRowContext(ctx, `SELECT state,EXISTS(SELECT 1 FROM confirmation.delivery_messages WHERE notice_id=$1)FROM mail_queue.envelopes WHERE campaign_id=$2 AND id=$1 FOR UPDATE`, id, c).Scan(&state, &frozen); e == sql.ErrNoRows {
		return 0, services.ErrNotFound
	}
	if e != nil {
		return 0, e
	}
	digest := maildelivery.Hash([]any{c, id, cmd})
	var old string
	var result []byte
	e = tx.QueryRowContext(ctx, `SELECT digest,result FROM mail_queue.attachment_receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&old, &result)
	if e == nil {
		if old != digest {
			return 0, services.ErrConflict
		}
		var value int64
		if e = json.Unmarshal(result, &value); e != nil {
			return 0, e
		}
		return value, tx.Commit()
	}
	if e != sql.ErrNoRows {
		return 0, e
	}
	if frozen || state != "prepared" {
		return 0, deliveryProblem("This email already has retained content or was cancelled. Its file selection is frozen; publish a fresh notice to change attachments.")
	}
	ns, e := deliveryRead(ctx, tx, c, []int64{id}, false)
	if e != nil {
		return 0, e
	}
	n := ns[0]
	if n.Kind == "staff_copy" {
		return 0, services.ErrNotFound
	}
	if cmd.Revision != n.AttachmentRevision {
		return 0, services.ErrConflict
	}
	before := n.Attachments
	files := []maildelivery.Attachment{}
	// Five selected identities are resolved in one scoped query, then rows are locked in ID order.
	if len(cmd.Files) > 0 {
		requested := []map[string]int64{}
		byID := map[int64]maildelivery.Attachment{}
		for _, f := range cmd.Files {
			requested = append(requested, map[string]int64{"file": f.FileID, "link": f.LinkID})
			byID[f.FileID] = f
		}
		rows, e := tx.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM jsonb_to_recordset($3)AS x(file bigint,link bigint)JOIN documents.links l ON l.id=x.link JOIN documents.records d ON d.id=l.document_id JOIN documents.files f ON f.id=x.file AND f.document_id=d.id JOIN mail_queue.envelopes e ON e.id=$1 AND e.campaign_id=$2 WHERE `+attachmentLinkAllowed+` AND NOT d.is_deleted AND NOT l.is_deleted AND d.current_file=f.id AND length(f.digest)=64 AND f.storage_key LIKE 'native/%'AND f.size BETWEEN 1 AND $4 ORDER BY d.id,l.id FOR SHARE OF d,l`, id, c, confirmationJSON(requested), maildelivery.MaxAttachmentBytes)
		if e != nil {
			return 0, e
		}
		for rows.Next() {
			f, err := scanMailAttachment(rows)
			if err != nil {
				e = err
				break
			}
			expected := byID[f.FileID]
			if expected.DocumentRevision != f.DocumentRevision || expected.LinkProof != f.LinkProof {
				e = services.ErrConflict
				break
			}
			files = append(files, f)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return 0, e
		}
		if len(files) != len(cmd.Files) {
			return 0, services.ErrForbidden
		}
		total := int64(0)
		mapFiles := map[int64]maildelivery.Attachment{}
		for _, f := range files {
			total += f.Size
			mapFiles[f.FileID] = f
		}
		if total > maildelivery.MaxAttachmentBytes {
			return 0, deliveryProblem("Choose at most five attachments totaling 2 MiB. Larger files belong in the secure document workflow.")
		}
		files = nil
		for _, f := range cmd.Files {
			files = append(files, mapFiles[f.FileID])
		}
	}
	revision := n.AttachmentRevision + 1
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_queue.attachment_sets(notice_id,revision,reason)VALUES($1,$2,$3)ON CONFLICT(notice_id)DO UPDATE SET revision=excluded.revision,reason=excluded.reason`, id, revision, cmd.Reason); e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, `DELETE FROM mail_queue.attachment_selections WHERE notice_id=$1`, id); e != nil {
		return 0, e
	}
	for i, f := range files {
		if _, e = tx.ExecContext(ctx, `INSERT INTO mail_queue.attachment_selections(notice_id,position,file_id,document_id,link_id,document_revision,link_proof)VALUES($1,$2,$3,$4,$5,$6,$7)`, id, i+1, f.FileID, f.DocumentID, f.LinkID, f.DocumentRevision, f.LinkProof); e != nil {
			return 0, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_queue.attachment_events(notice_id,actor_id,revision,reason,before_state,after_state)VALUES($1,$2,$3,$4,$5,$6)`, id, a.ID, revision, cmd.Reason, confirmationJSON(before), confirmationJSON(files)); e != nil {
		return 0, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO mail_queue.attachment_receipts(actor_id,request_key,digest,result)VALUES($1,$2,$3,$4)`, a.ID, cmd.RequestKey, digest, confirmationJSON(revision)); e != nil {
		return 0, e
	}
	return revision, tx.Commit()
}
