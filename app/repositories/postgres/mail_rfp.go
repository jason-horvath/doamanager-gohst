package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lib/pq"
	"gohst/app/maildelivery"
	"time"
)

// RFP-specific business freshness uses one brief read and one recipient/request batch.
func deliveryRFPBatchDiagnostics(ctx context.Context, tx *sql.Tx, c int64, notices []maildelivery.Notice) error {
	ids := []int64{}
	for _, n := range notices {
		if n.Kind == "rfp" {
			ids = append(ids, n.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, brief, blocked, e := campaignRFPState(ctx, tx, c)
	if e != nil {
		return e
	}
	type state struct {
		native    bool
		status    string
		revision  int64
		recipient bool
	}
	states := map[int64]state{}
	rows, e := tx.QueryContext(ctx, `SELECT e.id,r.state,r.revision,r.native,EXISTS(SELECT 1 FROM rfp.request_recipients rc WHERE rc.request_id=r.id AND rc.contact_id=e.contact_id AND rc.company_id=e.company_id AND lower(rc.email)=lower(e.email))FROM mail_queue.envelopes e JOIN rfp.requests r ON r.id=e.request_id AND r.campaign_id=e.campaign_id AND r.company_id=e.company_id WHERE e.campaign_id=$1 AND e.id=ANY($2)`, c, pq.Array(ids))
	if e != nil {
		return e
	}
	for rows.Next() {
		var id int64
		var s state
		if e = rows.Scan(&id, &s.status, &s.revision, &s.native, &s.recipient); e != nil {
			break
		}
		states[id] = s
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return e
	}
	for i := range notices {
		n := &notices[i]
		if n.Kind != "rfp" {
			continue
		}
		s, ok := states[n.ID]
		var captured maildelivery.RFPPayload
		if n.OutboxState != "prepared" {
			n.Diagnostics = append(n.Diagnostics, "This RFP notice was cancelled or superseded.")
		}
		if blocked != "" {
			n.Diagnostics = append(n.Diagnostics, blocked)
		}
		if !ok || !s.native || s.revision != n.RequestRevision || (s.status != "open" && s.status != "working") || !s.recipient {
			n.Diagnostics = append(n.Diagnostics, "RFP revision, response state or selected recipient changed. Publish a fresh request.")
		}
		if json.Unmarshal(n.Payload, &captured) != nil || maildelivery.Hash(captured.Brief) != maildelivery.Hash(brief) {
			n.Diagnostics = append(n.Diagnostics, "The captured RFP brief differs from current campaign details. Publish a fresh request.")
		}
		due, valid := maildelivery.ScheduledTime(captured.Brief.Due)
		if !validTime(valid, due) {
			n.Diagnostics = append(n.Diagnostics, "The captured RFP response deadline has passed or is missing.")
		}
		n.Basis = maildelivery.Hash([]any{n.Proof, s.status, s.revision, s.native, s.recipient, brief, n.Diagnostics})
	}
	return nil
}
func validTime(e error, t time.Time) bool { return e == nil && !t.IsZero() && t.After(time.Now()) }
