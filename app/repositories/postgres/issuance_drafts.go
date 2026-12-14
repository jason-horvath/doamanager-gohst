package postgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"gohst/app/issuance"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"time"
)

func issuanceNonce() (string, error) {
	var b [24]byte
	_, e := rand.Read(b[:])
	return hex.EncodeToString(b[:]), e
}
func (r *Issuance) SaveMapping(ctx context.Context, a models.StaffProfile, c int64, co issuance.Connection, cmd issuance.Command) error {
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.Mapping")
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = financialLock(ctx, tx, c); e != nil {
		return e
	}
	in, e := issuanceInputTx(ctx, tx, a, c, co)
	if e != nil {
		return e
	}
	p, e := issuance.Build(in, issuance.Query{})
	if e != nil {
		return e
	}
	if p.Fingerprint != cmd.Fingerprint || cmd.Mapping.Revision != in.Mapping.Revision {
		return services.ErrConflict
	}
	if !in.Connection.Ready || cmd.Mapping.Namespace != co.Namespace() {
		return services.ErrConflict
	}
	cmd.Mapping.CustomerCompanyID = in.Preparation.Billing.Campaign.AgencyID
	stored := *cmd.Mapping
	stored.Revision = 0 // physical revision is authoritative; identical saves are no-ops
	raw, _ := json.Marshal(stored)
	_, e = tx.ExecContext(ctx, `INSERT INTO financial.issuance_mappings(campaign_id,namespace,configuration,reason,created_by)VALUES($1,$2,$3,$4,$5) ON CONFLICT(campaign_id)DO UPDATE SET namespace=excluded.namespace,configuration=excluded.configuration,reason=excluded.reason,updated_by=$5 WHERE(issuance_mappings.namespace,issuance_mappings.configuration)IS DISTINCT FROM(excluded.namespace,excluded.configuration)`, c, co.Namespace(), string(raw), cmd.Reason, a.ID)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func allocateIssuanceNumbers(ctx context.Context, tx *sql.Tx, a models.StaffProfile, namespace, kind string, start int64, count int) (int64, error) {
	if count == 0 {
		return 0, nil
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO financial.issuance_numbers(namespace,kind,next_value,created_by)VALUES($1,$2,1,$3)ON CONFLICT DO NOTHING`, namespace, kind, a.ID); e != nil {
		return 0, e
	}
	var next int64
	if e := tx.QueryRowContext(ctx, `SELECT next_value FROM financial.issuance_numbers WHERE namespace=$1 AND kind=$2 FOR UPDATE`, namespace, kind).Scan(&next); e != nil {
		return 0, e
	}
	if start > 0 {
		if start > next {
			next = start
		}
	}
	_, e := tx.ExecContext(ctx, `UPDATE financial.issuance_numbers SET next_value=$3,updated_by=$4 WHERE namespace=$1 AND kind=$2`, namespace, kind, next+int64(count), a.ID)
	return next, e
}
func (r *Issuance) Draft(ctx context.Context, a models.StaffProfile, c int64, co issuance.Connection, cmd issuance.Command) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "issuance.Draft")
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	if e = financialLock(ctx, tx, c); e != nil {
		return 0, e
	}
	if _, e = mediaAccess(ctx, tx, a, c, true); e != nil {
		return 0, e
	}
	receiptHash := finance.Hash([]any{cmd.Fingerprint, cmd.Selection, cmd.AllMatching, cmd.Query})
	var existing int64
	var previous string
	e = tx.QueryRowContext(ctx, `SELECT id,selection_hash FROM financial.issuance_batches WHERE created_by=$1 AND request_key=$2`, a.ID, cmd.RequestKey).Scan(&existing, &previous)
	if e == nil {
		if previous != receiptHash {
			return 0, services.ErrConflict
		}
		return existing, nil
	}
	if e != sql.ErrNoRows {
		return 0, e
	}
	in, e := issuanceInputTx(ctx, tx, a, c, co)
	if e != nil {
		return 0, e
	}
	preview, e := issuance.Build(in, cmd.Query)
	if e != nil {
		return 0, e
	}
	if !in.Connection.Ready || preview.Fingerprint != cmd.Fingerprint {
		return 0, services.ErrConflict
	}
	selected := map[string]bool{}
	for _, key := range cmd.Selection {
		if selected[key] {
			return 0, services.ErrInvalidFilter
		}
		selected[key] = true
	}
	groups := []issuance.Group{}
	pool := preview.All
	if cmd.AllMatching {
		pool = issuance.Matching(preview.All, preview.Query)
	}
	for _, g := range pool {
		if cmd.AllMatching || selected[g.Key] {
			if len(g.Issues) > 0 {
				return 0, plannerProblem("Selected group is not ready: " + g.Issues[0])
			}
			groups = append(groups, g)
			delete(selected, g.Key)
		}
	}
	if len(selected) > 0 || len(groups) == 0 || len(groups) > issuance.MaxDocuments {
		return 0, plannerProblem("Select between one and 100 complete, ready groups from the current view.")
	}
	nonce, e := issuanceNonce()
	if e != nil {
		return 0, e
	}
	snapshot, _ := json.Marshal(map[string]any{"mapping": in.Mapping, "financial_snapshot": in.Preparation.SnapshotID, "billing_snapshots": in.Preparation.Billing.Source.Snapshots, "campaign": in.Preparation.Billing.Campaign, "nonce": nonce})
	var batch int64
	e = tx.QueryRowContext(ctx, `INSERT INTO financial.issuance_batches(campaign_id,namespace,realm_id,environment,company,config_fingerprint,input_hash,selection_hash,request_key,snapshot,reason,created_by)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)RETURNING id`, c, co.Namespace(), co.Realm, co.Environment, co.Company, co.Signature, preview.InputHash, receiptHash, cmd.RequestKey, string(snapshot), cmd.Reason, a.ID).Scan(&batch)
	if e != nil {
		return 0, e
	}
	invoiceCount, billCount := 0, 0
	for _, g := range groups {
		if g.Kind == "invoice" {
			invoiceCount++
		} else {
			billCount++
		}
	}
	invoiceNext, e := allocateIssuanceNumbers(ctx, tx, a, co.Namespace(), "invoice", in.Mapping.InvoiceStart, invoiceCount)
	if e != nil {
		return 0, e
	}
	billNext, e := allocateIssuanceNumbers(ctx, tx, a, co.Namespace(), "bill", in.Mapping.BillStart, billCount)
	if e != nil {
		return 0, e
	}
	invoiceNumbers := map[string][]string{}
	invoiceDocs := map[string][]int64{}
	totalBytes := 0
	for _, g := range groups {
		number := in.Mapping.InvoicePrefix + strconv.FormatInt(invoiceNext, 10)
		if g.Kind == "invoice" {
			invoiceNext++
		} else {
			number = in.Mapping.BillPrefix + strconv.FormatInt(billNext, 10)
			billNext++
			for _, event := range g.Events {
				for _, n := range invoiceNumbers[event] {
					found := false
					for _, old := range g.InvoiceNumbers {
						found = found || old == n
					}
					if !found {
						g.InvoiceNumbers = append(g.InvoiceNumbers, n)
					}
				}
			}
		}
		if len(number) > 21 {
			return 0, plannerProblem("Reserved document number exceeds the provider's 21-character limit.")
		}
		requestID := "doa-" + nonce[:20] + g.Key[:20]
		marker := fmt.Sprintf("DOA issuance %s\nCampaign #%d · packet #%d", requestID, c, batch)
		payload := issuance.Payload(g, number, marker, in.Mapping)
		if err := issuance.ValidateCustomFields(payload); err != nil {
			return 0, plannerProblem(err.Error())
		}
		groupRaw, _ := json.Marshal(g)
		totalBytes += len(payload) + len(groupRaw)
		if totalBytes > 16<<20 {
			return 0, plannerProblem("Frozen packet exceeds 16 MB. Select fewer groups.")
		}
		var id int64
		e = tx.QueryRowContext(ctx, `INSERT INTO financial.issuance_documents(batch_id,campaign_id,namespace,kind,doc_number,snapshot,payload,payload_digest,request_id,created_by)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)RETURNING id`, batch, c, co.Namespace(), g.Kind, number, string(groupRaw), string(payload), finance.Hash(json.RawMessage(payload)), requestID, a.ID).Scan(&id)
		if e != nil {
			return 0, e
		}
		for _, key := range g.Claims {
			var reserved int64
			e = tx.QueryRowContext(ctx, `INSERT INTO financial.issuance_claims(namespace,campaign_id,claim_key,document_id,reason,created_by)VALUES($1,$2,$3,$4,$5,$6)ON CONFLICT(namespace,campaign_id,claim_key)DO UPDATE SET document_id=excluded.document_id,is_deleted=false,reason=excluded.reason,updated_by=$6 WHERE issuance_claims.is_deleted RETURNING document_id`, co.Namespace(), c, key, id, cmd.Reason, a.ID).Scan(&reserved)
			if e == sql.ErrNoRows {
				return 0, services.ErrConflict
			}
			if e != nil {
				return 0, e
			}
		}
		if g.Kind == "invoice" {
			for _, event := range g.Events {
				invoiceNumbers[event] = append(invoiceNumbers[event], number)
				invoiceDocs[event] = append(invoiceDocs[event], id)
			}
		} else {
			seen := map[int64]bool{}
			for _, event := range g.Events {
				for _, dependency := range invoiceDocs[event] {
					if !seen[dependency] {
						_, e = tx.ExecContext(ctx, `INSERT INTO financial.issuance_dependencies(document_id,invoice_id)VALUES($1,$2)`, id, dependency)
						if e != nil {
							return 0, e
						}
						seen[dependency] = true
					}
				}
			}
		}
	}
	return batch, tx.Commit()
}
