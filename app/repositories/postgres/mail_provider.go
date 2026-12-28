package postgres

import (
	"context"
	"database/sql"
	"gohst/app/maildelivery"
	"strings"
)

func deliveryProviderDiagnostics(ctx context.Context, tx *sql.Tx, notices []maildelivery.Notice) error {
	payload := []map[string]any{}
	byID := map[int64]*maildelivery.Notice{}
	for i := range notices {
		n := &notices[i]
		group := int64(0)
		if n.Message != nil {
			group = n.Message.GroupID
		}
		payload = append(payload, map[string]any{"id": n.ID, "email": strings.ToLower(n.Email), "group": group})
		byID[n.ID] = n
	}
	if len(payload) == 0 {
		return nil
	}
	rows, e := tx.QueryContext(ctx, `SELECT x.id,EXISTS(SELECT 1 FROM mail_provider.suppressions s WHERE s.email=x.email AND s.active AND(s.scope='all'OR s.scope='group:'||x."group")),EXISTS(SELECT 1 FROM mail_provider.status p WHERE p.notice_id=x.id AND p.accepted_evidence_at IS NOT NULL)FROM jsonb_to_recordset($1)AS x(id bigint,email text,"group" bigint)`, confirmationJSON(payload))
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var suppressed, accepted bool
		if e = rows.Scan(&id, &suppressed, &accepted); e != nil {
			return e
		}
		n := byID[id]
		messages := []string{}
		if suppressed {
			messages = append(messages, "The captured recipient is suppressed by verified provider evidence. An administrator must review the address and provider suppression before further sending.")
		}
		if accepted {
			messages = append(messages, "Verified provider acceptance already exists for this retained message. Reconcile the recorded outcome instead of resending.")
		}
		for _, m := range messages {
			found := false
			for _, d := range n.Diagnostics {
				if d == m {
					found = true
				}
			}
			if !found {
				n.Diagnostics = append(n.Diagnostics, m)
			}
		}
	}
	return rows.Err()
}
func deliveryProviderHistory(ctx context.Context, tx *sql.Tx, p *maildelivery.Page, id int64, page int) error {
	if page < 1 {
		page = 1
	}
	p.ProviderPage = page
	e := tx.QueryRowContext(ctx, `SELECT state,delivered_at,opened_at,last_event_at FROM mail_provider.status WHERE notice_id=$1`, id).Scan(&p.Provider.State, &p.Provider.DeliveredAt, &p.Provider.OpenedAt, &p.Provider.LastAt)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	rows, e := tx.QueryContext(ctx, `SELECT id,kind,occurred_at,received_at,reason,provider_id,machine_open FROM mail_provider.events WHERE notice_id=$1 ORDER BY id DESC LIMIT 26 OFFSET $2`, id, (page-1)*25)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var v maildelivery.ProviderEvent
		if e = rows.Scan(&v.ID, &v.Kind, &v.At, &v.Received, &v.Reason, &v.ProviderID, &v.Machine); e != nil {
			return e
		}
		p.ProviderHistory = append(p.ProviderHistory, v)
	}
	p.ProviderMore = len(p.ProviderHistory) > 25
	if p.ProviderMore {
		p.ProviderHistory = p.ProviderHistory[:25]
	}
	return rows.Err()
}
