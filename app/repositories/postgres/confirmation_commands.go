package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/confirmation"
	"gohst/app/models"
	"gohst/app/services"
	"slices"
	"strings"
	"time"
)

func (r *Confirmations) Command(ctx context.Context, a models.StaffProfile, c, v int64, cmd confirmation.Command) (confirmation.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out := confirmation.Response{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "confirmation."+cmd.Action)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off;SET LOCAL lock_timeout='5s'`); e != nil {
		return out, e
	}
	if !cmd.Preview {
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('confirmation-receipt:'||$1::text||':'||$2,0))`, a.ID, cmd.RequestKey); e != nil {
			return out, e
		}
	}
	p, contact, e := confirmationAccess(ctx, tx, a, c, v, true)
	if e != nil {
		return out, e
	}
	if a.Role == "vendor" && (p.StageID == 3 || p.StageID == 4 || cmd.Kind == "reconfirm" && p.StageID == 2) {
		return out, confirmation.Problem("This campaign is no longer accepting this type of confirmation.")
	}
	digest := mediaHash([]any{c, v, cmd})
	if !cmd.Preview {
		var previous string
		var result []byte
		e = tx.QueryRowContext(ctx, `SELECT digest,result FROM confirmation.receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&previous, &result)
		if e == nil {
			if previous != digest {
				return out, services.ErrConflict
			}
			var res confirmation.Result
			if e = json.Unmarshal(result, &res); e != nil {
				return out, e
			}
			out.Result = &res
			return out, tx.Commit()
		}
		if e != sql.ErrNoRows {
			return out, e
		}
	}
	// Match the inventory editor's campaign -> inventory -> source lock order.
	// Image/spec edits and source activation cannot change the reviewed question
	// between validation and committing its answers.
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(617230460)`); e != nil {
		return out, e
	}
	for _, q := range []string{`SELECT snapshot_id FROM legacy.current_snapshot FOR SHARE`, `SELECT snapshot_id FROM grid_source.import FOR SHARE`, `SELECT id FROM crm.companies WHERE id=$1 FOR SHARE`} {
		args := []any{}
		if strings.Contains(q, "$1") {
			args = append(args, v)
		}
		rs, err := tx.QueryContext(ctx, q, args...)
		if err != nil {
			return out, err
		}
		for rs.Next() {
		}
		err = rs.Err()
		rs.Close()
		if err != nil {
			return out, err
		}
	}
	w, e := confirmationBase(ctx, tx, a, c, confirmation.Query{Kind: cmd.Kind, CompanyID: v, State: "all", Page: 1})
	if e != nil {
		return out, e
	}
	if cmd.Proof != w.Proof {
		return out, services.ErrConflict
	}
	ids := []int64{}
	expected := map[int64]confirmation.Target{}
	for _, t := range cmd.Targets {
		ids = append(ids, t.ID)
		expected[t.ID] = t
	}
	rows := []confirmation.Row{}
	if cmd.Action != "address" {
		rows, _, e = readConfirmationRows(ctx, tx, c, confirmation.Query{Kind: cmd.Kind, CompanyID: v, State: "all", Page: 1}, ids, true)
		if e != nil {
			return out, e
		}
		if len(rows) != len(cmd.Targets) {
			return out, services.ErrConflict
		}
		for _, row := range rows {
			t := expected[row.Question.TargetID]
			if row.Proof != t.Proof || row.Revision != t.Revision || row.Generation != t.Generation {
				return out, services.ErrConflict
			}
		}
	}
	review := confirmation.Review{Action: cmd.Action, Company: w.CompanyName, Count: len(rows), Rows: rows, Warnings: []string{}}
	if cmd.Action == "request" || cmd.Action == "reset" {
		var transferred bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM confirmation.targets WHERE campaign_id=$1 AND kind=$2 AND target_id=ANY($3)AND company_id<>$4)`, c, cmd.Kind, pq.Array(ids), v).Scan(&transferred); e != nil {
			return out, e
		}
		if transferred {
			return out, confirmation.Problem("A selected row already belongs to a confirmation round for another vendor. Reconcile the inventory/placement ownership before preparing a replacement; its earlier vendor evidence has been retained.")
		}
	}
	if cmd.Action == "request" || cmd.Action == "reset" {
		if p.StageID == 3 || p.StageID == 4 || cmd.Kind == "reconfirm" && p.StageID == 2 {
			return out, confirmation.Problem("Closed proposals cannot request reconfirmation; use the correct current lifecycle first.")
		}
		if !w.SourceReady {
			return out, confirmation.Problem("Import the complete flight or proposal source before preparing these questions.")
		}
		due, _ := confirmation.LocalTime(cmd.ResponseDue)
		if !due.After(time.Now()) {
			return out, confirmation.Problem("Choose a response deadline in the future.")
		}
		for _, row := range rows {
			if !row.Question.Available || !confirmation.Date(row.Question.Start) || !confirmation.Date(row.Question.End) || row.Question.End < row.Question.Start {
				return out, confirmation.Problem("Every question needs active owned inventory/parents and a valid flight or campaign date range.")
			}
			for _, window := range row.Question.Windows {
				if !confirmation.Date(window.Start) || !confirmation.Date(window.End) || window.End < window.Start {
					return out, confirmation.Problem("Correct invalid assignment/flight date windows before requesting confirmation.")
				}
			}
			if cmd.Action == "request" && !slices.Contains([]string{"unrequested", "withdrawn"}, row.State) {
				return out, confirmation.Problem("A selected row already has a request or response. Use the reviewed reset action to start another round.")
			}
		}
		contactRows, err := tx.QueryContext(ctx, `SELECT ct.id FROM crm.contacts ct JOIN rfp.campaign_contacts p ON p.contact_id=ct.id AND p.campaign_id=$1 WHERE ct.id=ANY($2)AND ct.company_id=$3 AND ct.business_status=1 AND NOT ct.is_deleted AND p.availability FOR SHARE OF ct,p`, c, pq.Array(cmd.Contacts), v)
		if err != nil {
			return out, err
		}
		locked := 0
		for contactRows.Next() {
			locked++
		}
		err = contactRows.Err()
		contactRows.Close()
		if err != nil {
			return out, err
		}
		if locked != len(cmd.Contacts) {
			return out, services.ErrConflict
		}
		allowed := map[int64]bool{}
		for _, o := range w.Recipients {
			allowed[o.ID] = true
		}
		for _, id := range cmd.Contacts {
			if !allowed[id] {
				return out, confirmation.Problem("Choose only this vendor's active campaign availability contacts.")
			}
		}
		review.Warnings = append(review.Warnings, "Captured email subject: "+confirmation.NoticeSubject(cmd.Kind, cmd.Subject))
		review.Warnings = append(review.Warnings, "This publishes a vendor portal task and prepares notification records. Prepared notifications are not proof of email delivery.", "Vendor answers apply only to the captured question; changed dates, ownership or prices require a new reviewed round.")
	}
	if cmd.Action == "reset" || cmd.Action == "withdraw" {
		for _, row := range rows {
			if row.State == "unrequested" || row.State == "withdrawn" {
				return out, confirmation.Problem("Choose existing responses or pending requests for reset/withdrawal.")
			}
		}
		if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM confirmation.outbox o WHERE o.state='prepared'AND o.request_id=ANY($1)`, pq.Array(confirmationRequestIDs(rows))).Scan(&review.PreparedCancelled); e != nil {
			return out, e
		}
		var enteredTransport int64
		if e = tx.QueryRowContext(ctx, `SELECT count(*)FROM confirmation.deliveries d JOIN confirmation.outbox o ON o.id=d.notice_id WHERE o.request_id=ANY($1)AND d.state IN('sending','accepted','uncertain','closed')`, pq.Array(confirmationRequestIDs(rows))).Scan(&enteredTransport); e != nil {
			return out, e
		}
		if enteredTransport > 0 {
			review.Warnings = append(review.Warnings, confirmationID(enteredTransport)+" notices already entered transport or have recorded/unknown outcomes. Reset cannot recall email; their delivery evidence is retained.")
		}
		if review.PreparedCancelled > 0 {
			review.Warnings = append(review.Warnings, "Earlier prepared messages are cancelled as whole messages and may have listed unchecked rows. Those questions and responses remain in the portal; review any further notification needs explicitly.")
		}
		review.Warnings = append(review.Warnings, "Only the checked rows for "+w.CompanyName+" change. Previous answers, authors, documents and dates remain in immutable history.", "Old vendor forms cannot submit against the new round. Other vendors and unchecked responses remain unchanged.", "This does not cancel a signed agreement, release an external vendor commitment, change flight prices or delete media. Coordinate those consequences separately.")
	}
	answers := map[int64]confirmation.Answer{}
	if cmd.Action == "respond" || cmd.Action == "details" {
		addressSnapshots := map[int64]*confirmation.Address{}
		addressIDs, documentIDs := []int64{}, []int64{}
		for _, answer := range cmd.Answers {
			if answer.ShipToID > 0 {
				addressIDs = append(addressIDs, answer.ShipToID)
			}
			if answer.SpecDocumentID > 0 {
				documentIDs = append(documentIDs, answer.SpecDocumentID)
			}
		}
		addressRows, err := tx.QueryContext(ctx, `SELECT id,data FROM confirmation.shipping WHERE company_id=$1 AND id=ANY($2)`, v, pq.Array(addressIDs))
		if err != nil {
			return out, err
		}
		for addressRows.Next() {
			var id int64
			var raw []byte
			if err = addressRows.Scan(&id, &raw); err != nil {
				break
			}
			var address confirmation.Address
			if err = json.Unmarshal(raw, &address); err != nil {
				break
			}
			addressSnapshots[id] = &address
		}
		if err == nil {
			err = addressRows.Err()
		}
		addressRows.Close()
		if err != nil {
			return out, err
		}
		specVersions := map[int64]int64{}
		specRows, err := tx.QueryContext(ctx, `WITH scoped AS MATERIALIZED(SELECT d.id FROM documents.records d JOIN documents.links l ON l.document_id=d.id AND l.owner_type=6 AND l.campaign_id=$1 AND l.company_id=$2 AND NOT l.is_deleted WHERE d.id=ANY($3)AND NOT d.is_deleted FOR SHARE OF d,l)SELECT DISTINCT ON(f.document_id)f.document_id,f.id FROM documents.files f JOIN scoped s ON s.id=f.document_id WHERE f.storage_key<>'' AND f.size>0 AND length(f.digest)=64 AND f.mime IN('application/pdf','image/jpeg','image/png')ORDER BY f.document_id,f.revision DESC`, c, v, pq.Array(documentIDs))
		if err != nil {
			return out, err
		}
		for specRows.Next() {
			var id, file int64
			if err = specRows.Scan(&id, &file); err != nil {
				break
			}
			specVersions[id] = file
		}
		if err == nil {
			err = specRows.Err()
		}
		specRows.Close()
		if err != nil {
			return out, err
		}
		for _, answer := range cmd.Answers {
			answers[answer.TargetID] = answer
		}
		for _, row := range rows {
			answer := answers[row.Question.TargetID]
			if answer.Revision != row.Revision || answer.Generation != row.Generation {
				return out, services.ErrConflict
			}
			if cmd.Action == "respond" && !row.CanRespond || cmd.Action == "details" && (row.RequestID == 0 || !slices.Contains([]string{"accepted", "backup"}, row.State) || answer.State != row.State || row.Stale || row.Expired || !row.Question.Available) {
				return out, confirmation.Problem("A question changed, expired, was answered or needs staff reset. Reload the current vendor task.")
			}
			if row.Question.Kind == "reconfirm" {
				answer.PixelWidth = 0
				answer.PixelHeight = 0
				answer.BleedWidth = 0
				answer.BleedHeight = 0
				answer.ShipToID = 0
				answer.SpecDocumentID = 0
			} else if row.Question.Digital {
				answer.ShipToID = 0
				answer.BleedWidth = 0
				answer.BleedHeight = 0
				answer.SpecDocumentID = 0
			} else {
				answer.PixelWidth = 0
				answer.PixelHeight = 0
			}
			answer.ShipTo = addressSnapshots[answer.ShipToID]
			answer.SpecFileID = specVersions[answer.SpecDocumentID]
			hasSpec := answer.SpecFileID > 0
			if answer.SpecDocumentID > 0 && !hasSpec {
				return out, confirmation.Problem("The custom specification document is missing, unavailable or belongs to another vendor/campaign.")
			}

			if e = confirmation.ValidateAnswer(row.Question, answer, answer.ShipTo != nil, hasSpec); e != nil {
				return out, e
			}
			if answer.State == "backup" && answer.BackupUntil < time.Now().In(confirmationLocation()).Format("2006-01-02") {
				return out, confirmation.Problem("The primary hold expiry cannot be in the past.")
			}
			answers[answer.TargetID] = answer
		}
		review.Warnings = append(review.Warnings, "This certifies the captured availability/hold and production details. Official inventory, agreed prices, signed contracts and earlier answers remain unchanged.")
	}
	semantic := cmd
	semantic.Preview = false
	semantic.ReviewToken = ""
	review.Token = mediaHash([]any{c, v, semantic, rows, answers, w.Recipients, w.Addresses, w.Documents, review.PreparedCancelled})
	if cmd.Preview {
		out.Review = &review
		return out, tx.Commit()
	}
	if cmd.ReviewToken == "" || cmd.ReviewToken != review.Token {
		return out, confirmation.Problem("The task or reviewed inputs changed. Preview the action again before saving.")
	}
	result := confirmation.Result{Count: len(rows), Message: "Confirmation changes saved with complete history."}
	if cmd.Action == "details" {
		changed := []confirmation.Row{}
		for _, row := range rows {
			before, after := row.Answer, answers[row.Question.TargetID]
			before.Revision = 0
			before.Generation = 0
			after.Revision = 0
			after.Generation = 0
			if mediaHash(before) != mediaHash(after) {
				changed = append(changed, row)
			}
		}
		rows = changed
		result.Count = len(rows)
		if len(rows) == 0 {
			result.Message = "No production details changed; no response or history event was added."
		}
	}
	label := strings.TrimSpace(a.FirstName + " " + a.LastName)
	if label == "" {
		label = "Account #" + confirmationID(a.ID)
	}
	if cmd.Action == "address" {
		var active bool
		if e = tx.QueryRowContext(ctx, `SELECT type_id=3 AND business_status=1 AND NOT is_deleted FROM crm.companies WHERE id=$1`, v).Scan(&active); e != nil {
			return out, e
		}
		if !active {
			return out, services.ErrForbidden
		}
	}
	if cmd.Action == "address" {
		e = tx.QueryRowContext(ctx, `INSERT INTO confirmation.addresses(company_id,data)VALUES($1,$2)RETURNING id`, v, confirmationJSON(cmd.Address)).Scan(&result.AddressID)
		if e != nil {
			return out, e
		}
		result.Count = 1
		result.Message = "Shipping location added for this vendor. Reload the task to select it."
	} else if len(rows) > 0 {
		if cmd.Action == "reset" || cmd.Action == "withdraw" {
			if _, e = tx.ExecContext(ctx, `UPDATE confirmation.outbox SET state='cancelled',cancel_reason=$2,revision=revision+1 WHERE request_id=ANY($1)AND state='prepared'`, pq.Array(confirmationRequestIDs(rows)), cmd.Reason); e != nil {
				return out, e
			}
		}
		switch cmd.Action {
		case "request", "reset":
			result.RequestID, e = confirmationPublish(ctx, tx, a, label, c, v, cmd, rows)
		case "respond", "details":
			e = confirmationRespond(ctx, tx, a, label, contact, c, v, cmd, rows, answers)
		case "withdraw":
			_, e = tx.ExecContext(ctx, `UPDATE confirmation.targets SET state='withdrawn',revision=revision+1 WHERE campaign_id=$1 AND company_id=$2 AND kind=$3 AND target_id=ANY($4)`, c, v, cmd.Kind, pq.Array(ids))
			// Untouched legacy answers are materialized before withdrawal, retaining their
			// old state in the explicit event; no source table is updated.
			if e == nil {
				e = confirmationWithdrawLegacy(ctx, tx, a, label, c, v, cmd, rows)
			}
		}
		if e != nil {
			return out, e
		}
		if cmd.Kind == "hold" {
			if e = confirmationApplyFlightState(ctx, tx, a, c, cmd, rows, answers); e != nil {
				return out, e
			}
		}
		events := []map[string]any{}
		for _, row := range rows {
			after := map[string]any{"action": cmd.Action, "request_id": result.RequestID, "acknowledged": cmd.Acknowledged, "certified": cmd.Certified, "review_digest": review.Token, "selected_rows": result.Count}
			if answer, ok := answers[row.Question.TargetID]; ok {
				after["answer"] = answer
			}
			events = append(events, map[string]any{"target_id": row.Question.TargetID, "before": row, "after": after})
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.events(campaign_id,company_id,kind,target_id,action,actor_id,actor_label,reason,before_state,after_state)SELECT $1,$2,$3,x.target_id,$4,$5,$6,$7,x.before,x.after FROM jsonb_to_recordset($8)AS x(target_id bigint,before jsonb,after jsonb)`, c, v, cmd.Kind, cmd.Action, a.ID, label, cmd.Reason, confirmationJSON(events)); e != nil {
			return out, e
		}
		kind := "proposal_updated"
		if cmd.Action == "respond" || cmd.Action == "details" {
			kind = "vendor_hold_response_submitted"
		}
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: "confirmation:" + confirmationID(a.ID) + ":" + cmd.RequestKey, EventType: kind, Category: "vendor", RelatedLegacyUsers: []int64{p.OwnerID, p.CSRID}, SubjectType: "proposal", SubjectID: c, CampaignID: c, ActorID: a.ID, Title: map[string]string{"request": "Vendor confirmation requested", "reset": "Vendor responses reset for a new round", "withdraw": "Vendor confirmation withdrawn", "respond": "Vendor confirmation received", "details": "Vendor confirmation details corrected"}[cmd.Action], Summary: w.CompanyName, Metadata: map[string]any{"companyId": v, "confirmationKind": cmd.Kind, "rows": len(rows)}}); e != nil {
			return out, e
		}
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO confirmation.receipts(actor_id,request_key,digest,result)VALUES($1,$2,$3,$4)`, a.ID, cmd.RequestKey, digest, confirmationJSON(result)); e != nil {
		return out, e
	}
	out.Result = &result
	return out, tx.Commit()
}
func confirmationLocation() *time.Location {
	loc, _ := time.LoadLocation("America/New_York")
	return loc
}
func confirmationRequestIDs(rows []confirmation.Row) []int64 {
	ids := []int64{}
	seen := map[int64]bool{}
	for _, r := range rows {
		if r.RequestID > 0 && !seen[r.RequestID] {
			seen[r.RequestID] = true
			ids = append(ids, r.RequestID)
		}
	}
	return ids
}
