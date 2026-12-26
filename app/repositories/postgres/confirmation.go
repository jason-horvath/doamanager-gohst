package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/confirmation"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

type Confirmations struct{ db *sql.DB }

func NewConfirmations(db *sql.DB) *Confirmations { return &Confirmations{db} }
func confirmationAccess(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c, v int64, write bool) (models.Campaign, int64, error) {
	var p models.Campaign
	var contact int64
	var e error
	if write {
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230421,$1::integer)`, c); e != nil {
			return p, 0, e
		}
	}
	if a.Role == "admin" {
		var id int64
		e = tx.QueryRowContext(ctx, `SELECT u.id FROM users u JOIN roles role ON role.id=u.role_id WHERE u.id=$1 AND u.active AND role.name='admin'AND u.auth_version=$2 FOR SHARE OF u`, a.ID, a.AuthVersion).Scan(&id)
		if e == sql.ErrNoRows {
			e = services.ErrForbidden
		}
	} else if a.Role == "vendor" && v > 0 {
		contact, e = authorizeRFP(ctx, tx, a, v, write)
	} else {
		return p, 0, services.ErrForbidden
	}
	if e != nil {
		return p, 0, e
	}
	if a.Role == "vendor" {
		var scoped bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM confirmation.requests WHERE campaign_id=$1 AND company_id=$2)OR EXISTS(SELECT 1 FROM rfp.requests WHERE campaign_id=$1 AND company_id=$2)OR EXISTS(SELECT 1 FROM flights.records f JOIN readmodel.inventory b ON b.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)AND b.id=nullif(f.data->>'billboardId','')::bigint AND b.company_id=$2 WHERE f.campaign_id=$1 AND f.kind='assignment'AND NOT f.is_deleted)`, c, v).Scan(&scoped); e != nil {
			return p, 0, e
		}
		if !scoped {
			return p, 0, services.ErrForbidden
		}
	}
	p, e = flightCampaign(ctx, tx, c, false)
	if e != nil {
		return p, 0, e
	}
	if a.Role == "vendor" && (p.RowStatus != 1 || p.HideFromVendors != 0) {
		return p, 0, services.ErrForbidden
	}
	if write && p.RowStatus != 1 {
		return p, 0, services.ErrDeleted
	}
	return p, contact, nil
}
func confirmationBase(ctx context.Context, tx *sql.Tx, a models.StaffProfile, c int64, q confirmation.Query) (confirmation.Workspace, error) {
	w := confirmation.Workspace{CampaignID: c, CompanyID: q.CompanyID, Vendor: a.Role == "vendor", Query: q, Rows: []confirmation.Row{}, Vendors: []confirmation.Vendor{}, Recipients: []confirmation.Option{}, Addresses: []confirmation.Option{}, Documents: []confirmation.Option{}, Respondents: []confirmation.Option{}, History: []confirmation.Event{}}
	p, _, e := confirmationAccess(ctx, tx, a, c, q.CompanyID, false)
	if e != nil {
		return w, e
	}
	w.CampaignName = p.DisplayName()
	w.Stage = p.StageID
	w.Archived = p.RowStatus != 1
	w.Hidden = p.HideFromVendors != 0
	var source []byte
	if e = tx.QueryRowContext(ctx, `SELECT jsonb_build_array(p.data,(SELECT snapshot_id FROM flights.import),(SELECT snapshot_id FROM grid_source.import)),CASE WHEN $2='hold'THEN EXISTS(SELECT 1 FROM flights.import)ELSE coalesce((s.metadata->>'version')::int>=5,false)END FROM campaign.effective p JOIN legacy.current_snapshot cs ON cs.snapshot_id=p.snapshot_id JOIN legacy.snapshots s ON s.id=p.snapshot_id WHERE p.source_id=$1`, c, q.Kind).Scan(&source, &w.SourceReady); e != nil {
		return w, e
	}
	if q.CompanyID > 0 {
		if e = tx.QueryRowContext(ctx, `SELECT name FROM crm.companies WHERE id=$1`, q.CompanyID).Scan(&w.CompanyName); e != nil {
			return w, e
		}
		if e = confirmationOptions(ctx, tx, &w); e != nil {
			return w, e
		}
	}
	w.Proof = mediaHash([]any{p, source, q.Kind, q.CompanyID, w.Recipients, w.Addresses, w.Documents})
	return w, nil
}

const confirmationRowsCTE = `WITH candidates AS MATERIALIZED(SELECT * FROM confirmation.candidates($1,$2,$3,$4)),current_rows AS MATERIALIZED(
 SELECT c.*,to_jsonb(t)native,coalesce(t.state,c.question->>'source_state')state,r.response_due,coalesce(r.hold_until,confirmation.safe_date(p.data->>'holdUntilDate'))hold_until,r.created_at,r.message,
 CASE WHEN coalesce(t.state,c.question->>'source_state')='pending' AND r.response_due<(clock_timestamp()AT TIME ZONE 'America/New_York')THEN true WHEN $2='hold'AND coalesce(t.state,c.question->>'source_state')NOT IN('declined','withdrawn')THEN coalesce(r.hold_until,confirmation.safe_date(p.data->>'holdUntilDate'))<((clock_timestamp()AT TIME ZONE 'America/New_York')::date)WHEN $2='reconfirm'AND t.state='accepted'THEN confirmation.safe_date(c.question->>'end')<((clock_timestamp()AT TIME ZONE 'America/New_York')::date)ELSE false END expired,
 t.answered_contact,t.answered_by,t.answered_at,coalesce(u.firstname||' '||u.lastname,'')actor,i.question frozen
 FROM candidates c LEFT JOIN confirmation.targets t ON t.campaign_id=$1 AND t.kind=$2 AND t.target_id=c.target_id AND t.company_id=c.company_id
 LEFT JOIN confirmation.requests r ON r.id=t.request_id LEFT JOIN confirmation.items i ON i.request_id=t.request_id AND i.target_id=t.target_id
 LEFT JOIN users u ON u.id=t.answered_by JOIN campaign.effective p ON p.source_id=$1 AND p.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)
) `

func readConfirmationRows(ctx context.Context, tx *sql.Tx, c int64, q confirmation.Query, ids []int64, all bool) ([]confirmation.Row, int64, error) {
	out := []confirmation.Row{}
	args := []any{c, q.Kind, q.CompanyID, pq.Array(ids), q.State, q.RespondentID, q.Search, literalSearch(q.Search)}
	where := ` WHERE($5='all'OR($5='expired'AND coalesce(expired,false))OR state=$5)AND($6::bigint=0 OR answered_contact=$6)AND($7=''OR concat_ws(' ',question->>'number',question->>'market',question->>'vendor')ILIKE $8)`
	var total int64
	if !all {
		if e := tx.QueryRowContext(ctx, confirmationRowsCTE+`SELECT count(*)FROM current_rows`+where, args...).Scan(&total); e != nil {
			return out, 0, e
		}
	}
	limit, offset := 51, (q.Page-1)*50
	if all {
		limit = 5001
		offset = 0
	}
	args = append(args, limit, offset)
	rows, e := tx.QueryContext(ctx, confirmationRowsCTE+`SELECT question,coalesce(native,'{}'),coalesce(response_due::text,''),coalesce(hold_until::text,''),coalesce(created_at::text,''),coalesce(expired,false),coalesce(actor,''),coalesce(answered_at::text,''),coalesce(frozen,'{}'),coalesce(message,'') FROM current_rows`+where+` ORDER BY target_id LIMIT $9 OFFSET $10`, args...)
	if e != nil {
		return out, 0, e
	}
	defer rows.Close()
	for rows.Next() {
		var x confirmation.Row
		var question, native, frozen []byte
		if e = rows.Scan(&question, &native, &x.ResponseDue, &x.HoldUntil, &x.RequestedAt, &x.Expired, &x.Actor, &x.AnsweredAt, &frozen, &x.Message); e != nil {
			return out, 0, e
		}
		if e = json.Unmarshal(question, &x.Question); e != nil {
			return out, 0, e
		}
		var n struct {
			Revision        int64
			Generation      int
			RequestID       int64 `json:"request_id"`
			State           string
			Response        confirmation.Answer
			AnsweredBy      int64 `json:"answered_by"`
			AnsweredContact int64 `json:"answered_contact"`
		}
		// Nullable original actors stay unknown rather than becoming the importing user.
		if e = json.Unmarshal(native, &n); e != nil {
			return out, 0, e
		}
		x.Revision = n.Revision
		x.Generation = n.Generation
		x.RequestID = n.RequestID
		x.AnsweredBy = n.AnsweredBy
		x.AnsweredContact = n.AnsweredContact
		x.State = n.State
		x.Answer = n.Response
		if x.State == "" {
			x.State = x.Question.SourceState
			x.Answer = confirmation.Answer{TargetID: x.Question.TargetID, State: x.State, Reason: x.Question.SourceReason, BackupUntil: x.Question.SourceBackup, PixelWidth: x.Question.Width, PixelHeight: x.Question.Height, BleedWidth: x.Question.BleedWidth, BleedHeight: x.Question.BleedHeight, ShipToID: x.Question.ShipToID}
		}
		if x.State == "pending" {
			x.Answer = confirmation.Answer{TargetID: x.Question.TargetID, PixelWidth: x.Question.Width, PixelHeight: x.Question.Height, BleedWidth: x.Question.BleedWidth, BleedHeight: x.Question.BleedHeight, ShipToID: x.Question.ShipToID, SpecDocumentID: x.Question.CustomSpecID}
		}
		var old confirmation.Question
		_ = json.Unmarshal(frozen, &old)
		x.Stale = x.RequestID > 0 && old.Basis != x.Question.Basis
		if x.RequestID > 0 {
			x.CapturedQuestion = &old
		}
		x.CanRespond = x.RequestID > 0 && x.State == "pending" && !x.Stale && !x.Expired && x.Question.Available
		x.Proof = mediaHash([]any{json.RawMessage(question), json.RawMessage(native), x.ResponseDue, x.HoldUntil, x.Expired, json.RawMessage(frozen)})
		out = append(out, x)
	}
	if e = rows.Err(); e != nil {
		return out, 0, e
	}
	if all {
		total = int64(len(out))
		if len(out) > 5000 {
			return out, 0, confirmation.Problem("Select at most 5,000 rows for one reviewed action; nothing was truncated.")
		}
	}
	return out, total, nil
}
func (r *Confirmations) Workspace(ctx context.Context, a models.StaffProfile, c int64, q confirmation.Query) (confirmation.Workspace, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "confirmation.read")
	if e != nil {
		return confirmation.Workspace{}, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off`); e != nil {
		return confirmation.Workspace{}, e
	}
	w, e := confirmationBase(ctx, tx, a, c, q)
	if e != nil {
		return w, e
	}
	rows, e := tx.QueryContext(ctx, confirmationRowsCTE+`SELECT company_id,max(question->>'vendor'),count(*),count(*)FILTER(WHERE state='pending'),count(*)FILTER(WHERE state='accepted'),count(*)FILTER(WHERE state='declined'),count(*)FILTER(WHERE state='backup'),count(*)FILTER(WHERE expired),count(*)FILTER(WHERE state='withdrawn')FROM current_rows GROUP BY company_id ORDER BY max(question->>'vendor'),company_id`, c, q.Kind, q.CompanyID, pq.Array([]int64(nil)))
	if e != nil {
		return w, e
	}
	for rows.Next() {
		var v confirmation.Vendor
		if e = rows.Scan(&v.ID, &v.Name, &v.Counts.Total, &v.Counts.Pending, &v.Counts.Accepted, &v.Counts.Declined, &v.Counts.Backup, &v.Counts.Expired, &v.Counts.Withdrawn); e != nil {
			break
		}
		w.Vendors = append(w.Vendors, v)
		w.Counts.Total += v.Counts.Total
		w.Counts.Pending += v.Counts.Pending
		w.Counts.Accepted += v.Counts.Accepted
		w.Counts.Declined += v.Counts.Declined
		w.Counts.Backup += v.Counts.Backup
		w.Counts.Expired += v.Counts.Expired
		w.Counts.Withdrawn += v.Counts.Withdrawn
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return w, e
	}
	if q.CompanyID > 0 {
		w.Rows, w.Filtered, e = readConfirmationRows(ctx, tx, c, q, nil, false)
		if e != nil {
			return w, e
		}
		w.HasMore = len(w.Rows) > 50
		if w.HasMore {
			w.Rows = w.Rows[:50]
		}
		if w.History, e = confirmationHistory(ctx, tx, c, q.CompanyID, q.Kind, q.HistoryPage); e != nil {
			return w, e
		}
		w.HistoryHasMore = len(w.History) > 25
		if w.HistoryHasMore {
			w.History = w.History[:25]
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM confirmation.outbox o JOIN confirmation.requests r ON r.id=o.request_id WHERE r.campaign_id=$1 AND r.company_id=$2 AND r.kind=$3 AND o.state='prepared' AND NOT EXISTS(SELECT 1 FROM confirmation.deliveries d WHERE d.notice_id=o.id)`, c, q.CompanyID, q.Kind).Scan(&w.Prepared); e != nil {
			return w, e
		}
	}
	return w, tx.Commit()
}
func confirmationOptions(ctx context.Context, tx *sql.Tx, w *confirmation.Workspace) error {
	for _, option := range []struct {
		query string
		dest  *[]confirmation.Option
	}{
		{`SELECT ct.id,concat_ws(' ',ct.first_name,ct.last_name)||' · '||ct.email FROM rfp.campaign_contacts p JOIN crm.contacts ct ON ct.id=p.contact_id WHERE p.campaign_id=$1 AND ct.company_id=$2 AND p.availability AND ct.business_status=1 AND NOT ct.is_deleted ORDER BY ct.last_name,ct.id LIMIT 201`, &w.Recipients},
		{`SELECT id,concat_ws(', ',data->>'name',data->>'address',data->>'city',data->>'state',data->>'zip')FROM confirmation.shipping WHERE company_id=$2 AND $1>0 ORDER BY id DESC LIMIT 501`, &w.Addresses},
		{`SELECT DISTINCT c.id,concat_ws(' ',c.first_name,c.last_name)FROM confirmation.targets t JOIN crm.contacts c ON c.id=t.answered_contact WHERE t.campaign_id=$1 AND t.company_id=$2 ORDER BY 2,1`, &w.Respondents},
	} {
		rows, e := tx.QueryContext(ctx, option.query, w.CampaignID, w.CompanyID)
		if e != nil {
			return e
		}
		for rows.Next() {
			var v confirmation.Option
			if e = rows.Scan(&v.ID, &v.Label); e != nil {
				break
			}
			*option.dest = append(*option.dest, v)
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return e
		}
	}
	// Existing vendor uploads are private, versioned master documents. The chosen
	// file version is frozen in each answer, not resolved again from a mutable title.
	rows, e := tx.QueryContext(ctx, `SELECT DISTINCT d.id,coalesce(d.data->>'title','Document #'||d.id)FROM documents.records d JOIN documents.links l ON l.document_id=d.id WHERE l.campaign_id=$1 AND l.company_id=$2 AND l.owner_type=6 AND NOT l.is_deleted AND NOT d.is_deleted AND EXISTS(SELECT 1 FROM documents.files f WHERE f.document_id=d.id AND f.storage_key<>'' AND f.size>0 AND length(f.digest)=64)ORDER BY d.id DESC LIMIT 101`, w.CampaignID, w.CompanyID)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var v confirmation.Option
		if e = rows.Scan(&v.ID, &v.Label); e != nil {
			return e
		}
		w.Documents = append(w.Documents, v)
	}
	return rows.Err()
}
func confirmationHistory(ctx context.Context, tx *sql.Tx, c, v int64, k string, page int) ([]confirmation.Event, error) {
	out := []confirmation.Event{}
	rows, e := tx.QueryContext(ctx, `SELECT id,action,kind,actor_label,reason,target_id,created_at,before_state,after_state FROM confirmation.events WHERE campaign_id=$1 AND company_id=$2 AND kind=$3 ORDER BY id DESC LIMIT 26 OFFSET $4`, c, v, k, (page-1)*25)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var ev confirmation.Event
		if e = rows.Scan(&ev.ID, &ev.Action, &ev.Kind, &ev.Actor, &ev.Reason, &ev.TargetID, &ev.At, &ev.Before, &ev.After); e != nil {
			return out, e
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
func confirmationJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
func confirmationID(v int64) string { return strconv.FormatInt(v, 10) }

func (r *Confirmations) Tasks(ctx context.Context, a models.StaffProfile, v int64, page int) ([]confirmation.Task, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out := []confirmation.Task{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "confirmation.tasks")
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = authorizeRFP(ctx, tx, a, v, false); e != nil {
		return out, e
	}
	rows, e := tx.QueryContext(ctx, `WITH tasks AS(SELECT campaign_id FROM confirmation.requests WHERE company_id=$1 UNION SELECT f.campaign_id FROM flights.records f JOIN readmodel.inventory b ON b.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)AND b.id=nullif(f.data->>'billboardId','')::bigint AND b.company_id=$1 WHERE f.kind='assignment'AND NOT f.is_deleted)SELECT p.id,p.name,(SELECT count(*)FROM confirmation.targets t WHERE t.campaign_id=p.id AND t.company_id=$1 AND t.state='pending')FROM tasks t JOIN readmodel.effective_campaigns p ON p.id=t.campaign_id AND p.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot)WHERE p.row_status=1 AND coalesce(p.hide_from_vendors,0)=0 ORDER BY p.id DESC LIMIT 26 OFFSET $2`, v, (page-1)*25)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var t confirmation.Task
		if e = rows.Scan(&t.CampaignID, &t.Name, &t.Pending); e != nil {
			return out, e
		}
		out = append(out, t)
	}
	if e = rows.Err(); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
