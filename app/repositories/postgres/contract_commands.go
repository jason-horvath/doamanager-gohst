package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/contracts"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

func (r *Contracts) Change(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id int64, action string, c models.ContractChange) (models.ContractRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var d models.ContractRecord
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "contract_commands.go.Change")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL lock_timeout='5s'`); e != nil {
		return d, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock_shared(617230430),pg_advisory_xact_lock_shared(617230420)`); e != nil {
		return d, e
	}
	if _, e = tx.ExecContext(ctx, `SELECT snapshot_id FROM legacy.current_snapshot FOR SHARE`); e != nil {
		return d, e
	}
	p, e := flightCampaign(ctx, tx, campaign, true)
	if e != nil {
		return d, e
	}
	payload := contractJSON(map[string]any{"kind": kind, "id": id, "action": action, "change": c})
	if c.RequestKey != "" {
		var prev string
		var prevKind string
		var prevID int64
		e = tx.QueryRowContext(ctx, `SELECT payload::text,kind,record_id FROM contracts.commands WHERE request_key=$1 AND actor_id=$2 AND campaign_id=$3`, c.RequestKey, a.ID, campaign).Scan(&prev, &prevKind, &prevID)
		if e == nil {
			var l, r any
			_ = json.Unmarshal([]byte(prev), &l)
			_ = json.Unmarshal([]byte(payload), &r)
			if contractJSON(l) != contractJSON(r) {
				return d, services.ErrConflict
			}
			d, e = readContract(ctx, tx, campaign, prevKind, prevID, false)
			return d, e
		}
		if e != sql.ErrNoRows {
			return d, e
		}
	}
	if id > 0 {
		d, e = readContract(ctx, tx, campaign, kind, id, true)
		if e != nil {
			return d, e
		}
		if d.Revision != c.Revision {
			return d, services.ErrConflict
		}
		c.PartyID = d.PartyID
	}
	if c.PartyID <= 0 && kind != "note" && kind != "attachment" {
		return d, contractError("Choose a business party first.")
	}
	var authorizedContact int64
	if action == "vendor-sign" {
		if authorizedContact, e = authorizeRFP(ctx, tx, a, d.PartyID, true); e != nil {
			return d, e
		}
	} else {
		var valid bool
		e = tx.QueryRowContext(ctx, `SELECT u.active AND role.name='admin' AND u.auth_version=$2 FROM users u JOIN roles role ON role.id=u.role_id WHERE u.id=$1 FOR SHARE OF u`, a.ID, a.AuthVersion).Scan(&valid)
		if e != nil {
			return d, e
		}
		if !valid {
			return d, services.ErrForbidden
		}
	}
	if c.PartyID > 0 {
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230431,$1::integer)`, c.PartyID); e != nil {
			return d, e
		}
		var exists bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM crm.companies WHERE id=$1 AND NOT is_deleted)`, c.PartyID).Scan(&exists); e != nil {
			return d, e
		}
		if !exists {
			return d, contractError("The selected business party is missing or deleted.")
		}
	}
	before := d
	evidence := map[string]any{"before": json.RawMessage(d.Data), "reason": c.Reason}
	if len(d.Data) == 0 {
		delete(evidence, "before")
	}
	switch action {
	case "create", "update":
		if len(models.ContractFields(kind)) == 0 {
			return d, services.ErrInvalidFilter
		}
		if id > 0 && d.Deleted {
			return d, services.ErrDeleted
		}
		data := map[string]any{}
		if id > 0 {
			_ = json.Unmarshal(d.Data, &data)
		}
		for k, v := range c.Fields {
			data[k] = v
		}
		data["proposalId"] = strconv.FormatInt(campaign, 10)
		data["vendorId"] = strconv.FormatInt(c.PartyID, 10)

		if kind == "line" {
			for _, x := range []struct{ key, table string }{{"marketId", "lu_market"}, {"typeId", "lu_advertisingtype"}} {
				value := c.Fields[x.key]
				if value == "" {
					return d, contractError("Choose a market and media type.")
				}
				var valid bool
				if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table=$1 AND source_id=$2::bigint AND (coalesce(data->>'rowStatus','1')='1' OR $3))`, x.table, value, id > 0 && before.Value(x.key) == value).Scan(&valid); e != nil {
					return d, services.ErrInvalidFilter
				}
				if !valid {
					return d, contractError("Choose an available market and media type.")
				}
			}
		}
		if kind == "profile" {
			data["companyId"] = strconv.FormatInt(c.PartyID, 10)
		}
		if kind == "attachment" && data["assetId"] != nil && data["assetId"] != "" {
			var valid bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM contracts.assets WHERE id=$1::bigint AND campaign_id=$2)`, data["assetId"], campaign).Scan(&valid); e != nil {
				return d, e
			}
			if !valid {
				return d, services.ErrNotFound
			}
		}
		if kind == "clearance" {
			data["basisHash"] = contractStatusBasis(p)
		}
		if kind == "review" {
			hash, err := reviewBasis(ctx, tx, campaign, c.PartyID, c.Fields["reference"])
			if err != nil {
				return d, err
			}
			data["basisHash"] = hash
		}
		if action == "create" {
			if id != 0 {
				return d, services.ErrInvalidFilter
			}
			d, e = contractRecord(tx.QueryRowContext(ctx, `INSERT INTO contracts.records(kind,campaign_id,party_id,data,phase,updated_by,updated_at) VALUES($1,$2,$3,$4,'draft',$5,clock_timestamp()) RETURNING `+contractColumns, kind, func() int64 {
				if kind == "profile" {
					return 0
				}
				return campaign
			}(), c.PartyID, contractJSON(data), a.ID))
		} else {
			_, e = tx.ExecContext(ctx, `UPDATE contracts.records SET data=$4,revision=revision+1,updated_by=$5,updated_at=clock_timestamp() WHERE (campaign_id=$1 OR kind='profile' AND campaign_id=0) AND kind=$2 AND id=$3`, campaign, kind, id, contractJSON(data), a.ID)
		}
	case "delete", "restore":
		if id <= 0 || kind == "vendor" || kind == "agency" {
			return d, services.ErrInvalidFilter
		}
		deleted := action == "delete"
		if d.Deleted == deleted {
			return d, services.ErrConflict
		}
		_, e = tx.ExecContext(ctx, `UPDATE contracts.records SET is_deleted=$4,deleted_at=CASE WHEN $4 THEN clock_timestamp() ELSE NULL END,revision=revision+1,updated_by=$5,updated_at=clock_timestamp() WHERE (campaign_id=$1 OR kind='profile' AND campaign_id=0) AND kind=$2 AND id=$3`, campaign, kind, id, deleted, a.ID)
	case "select":
		var currentSelection int64
		if e = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM contracts.records WHERE kind='selection' AND campaign_id=$1 AND party_id=$2 AND NOT is_deleted ORDER BY id DESC LIMIT 1),0)`, campaign, c.PartyID).Scan(&currentSelection); e != nil {
			return d, e
		}
		if c.ExpectedSelectionID != currentSelection {
			return d, services.ErrConflict
		}
		if kind != "selection" {
			return d, services.ErrInvalidFilter
		}
		profile, err := strconv.ParseInt(c.Fields["profileId"], 10, 64)
		if err != nil || profile < 0 {
			return d, services.ErrInvalidFilter
		}
		if profile > 0 {
			var valid bool
			if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM contracts.records WHERE kind='profile' AND id=$1 AND party_id=$2 AND NOT is_deleted)`, profile, c.PartyID).Scan(&valid); e != nil {
				return d, e
			}
			if !valid {
				return d, contractError("Choose an active billing profile belonging to this vendor.")
			}
		}
		// Append selection evidence; earlier selections and issued addresses survive.
		d, e = contractRecord(tx.QueryRowContext(ctx, `INSERT INTO contracts.records(kind,campaign_id,party_id,data,phase,updated_by,updated_at) VALUES('selection',$1,$2,$3,'draft',$4,clock_timestamp()) RETURNING `+contractColumns, campaign, c.PartyID, contractJSON(map[string]any{"proposalId": campaign, "vendorId": c.PartyID, "vendorBillingProfileId": profile}), a.ID))
	case "draft":
		if kind != "vendor" && kind != "agency" {
			return d, services.ErrInvalidFilter
		}
		d, e = contractPreview(ctx, tx, campaign, c.PartyID, kind)
		if e != nil {
			return d, e
		}
		if c.Fingerprint == "" || d.Value("inputHash") != c.Fingerprint {
			return d, services.ErrConflict
		}
		if len(d.Warnings) > 0 {
			return d, contractError("Resolve the preparation checks before creating an agreement.")
		}
		d, e = contractRecord(tx.QueryRowContext(ctx, `INSERT INTO contracts.records(kind,campaign_id,party_id,data,phase,updated_by,updated_at) VALUES($1,$2,$3,$4,'draft',$5,clock_timestamp()) RETURNING `+contractColumns, kind, campaign, c.PartyID, string(d.Data), a.ID))
	case "issue":
		if d.Phase != "draft" || d.Deleted || (kind != "vendor" && kind != "agency") {
			return d, services.ErrConflict
		}
		if err := contractDraftStillCurrent(ctx, tx, d); err != nil {
			return d, err
		}

		_, e = tx.ExecContext(ctx, `UPDATE contracts.records SET phase='issued',revision=revision+1,updated_by=$4,updated_at=clock_timestamp() WHERE (campaign_id=$1 OR kind='profile' AND campaign_id=0) AND kind=$2 AND id=$3`, campaign, kind, id, a.ID)
		evidence["name"] = strings.TrimSpace(a.FirstName + " " + a.LastName)
		evidence["initials"] = c.Initials
		evidence["consent"] = c.Consent
		evidence["ip"] = c.IP
		evidence["document_hash"] = documentHash(d)
		// Supersede earlier active versions explicitly, without rewriting snapshots.
		oldRows, err := tx.QueryContext(ctx, `SELECT `+contractColumns+` FROM contracts.records WHERE campaign_id=$1 AND kind=$2 AND party_id=$3 AND id<>$4 AND NOT is_deleted AND (phase IN('issued','executed') OR phase='legacy' AND coalesce(data->>'status','')<>'3') ORDER BY id FOR UPDATE`, campaign, kind, d.PartyID, d.ID)
		if err != nil {
			return d, err
		}
		olds := []models.ContractRecord{}
		for oldRows.Next() {
			v, er := contractRecord(oldRows)
			if er != nil {
				oldRows.Close()
				return d, er
			}
			olds = append(olds, v)
		}
		err = oldRows.Err()
		oldRows.Close()
		if err != nil {
			return d, err
		}
		for _, old := range olds {
			if _, err = tx.ExecContext(ctx, `UPDATE contracts.records SET phase='superseded',revision=revision+1 WHERE kind=$1 AND id=$2`, kind, old.ID); err != nil {
				return d, err
			}
			old.Revision++
			if _, err = contractEvent(ctx, tx, a, old, "superseded", map[string]any{"successor": d.ID}); err != nil {
				return d, err
			}
		}
	case "vendor-sign":
		if kind != "vendor" || d.Phase != "issued" || d.LegacyID != nil || d.Deleted {
			return d, contractError("Historical agreements remain available to read. Ask DOA to prepare and issue an immutable new version before adding a signature here.")
		}

		_, e = tx.ExecContext(ctx, `UPDATE contracts.records SET phase='executed',revision=revision+1,updated_by=$3,updated_at=clock_timestamp() WHERE kind='vendor' AND id=$1 AND campaign_id=$2`, id, campaign, a.ID)
		evidence = map[string]any{"name": strings.TrimSpace(a.FirstName + " " + a.LastName), "initials": c.Initials, "consent": c.Consent, "terms_consent": c.TermsConsent, "contact_id": authorizedContact, "company_id": d.PartyID, "auth_version": a.AuthVersion, "ip": c.IP, "document_hash": documentHash(d)}
	case "external-sign":
		if kind != "agency" || d.Phase != "issued" || d.Deleted {
			return d, services.ErrConflict
		}
		assetID, err := strconv.ParseInt(c.Fields["assetId"], 10, 64)
		if err != nil || assetID <= 0 {
			return d, contractError("Attach the externally signed agreement as evidence.")
		}
		var exists bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM contracts.assets WHERE id=$1 AND campaign_id=$2)`, assetID, campaign).Scan(&exists); e != nil {
			return d, e
		}
		if !exists {
			return d, services.ErrNotFound
		}
		_, e = tx.ExecContext(ctx, `UPDATE contracts.records SET phase='executed',revision=revision+1,updated_by=$4,updated_at=clock_timestamp() WHERE (campaign_id=$1 OR kind='profile' AND campaign_id=0) AND kind=$2 AND id=$3`, campaign, kind, id, a.ID)
		evidence = map[string]any{"external_evidence": c.Reason, "asset_id": assetID, "recorded_by": a.ID, "document_hash": documentHash(d)}
	case "cancel", "withdraw":
		if kind != "vendor" && kind != "agency" {
			return d, services.ErrInvalidFilter
		}
		if d.Deleted || d.Phase == "cancelled" || d.Phase == "superseded" {
			return d, services.ErrConflict
		}
		if action == "cancel" {
			if d.Phase == "legacy" && d.Value("status") == "3" {
				return d, services.ErrConflict
			}
			var later bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM contracts.records WHERE campaign_id=$1 AND kind=$2 AND party_id=$3 AND NOT is_deleted AND (phase IN('issued','executed') OR phase='legacy' AND coalesce(data->>'status','')<>'3') AND coalesce(nullif(data->>'versionNumber',''),'0')::bigint>$4)`, campaign, kind, d.PartyID, d.Int("versionNumber")).Scan(&later); err != nil {
				return d, err
			}
			if later {
				return d, services.ErrConflict
			}
		}
		if action == "cancel" && d.Phase == "draft" {
			return d, services.ErrConflict
		}
		if action == "withdraw" && d.Phase != "draft" {
			return d, services.ErrConflict
		}
		_, e = tx.ExecContext(ctx, `UPDATE contracts.records SET phase='cancelled',revision=revision+1,updated_by=$4,updated_at=clock_timestamp() WHERE (campaign_id=$1 OR kind='profile' AND campaign_id=0) AND kind=$2 AND id=$3`, campaign, kind, id, a.ID)
		evidence["document_hash"] = documentHash(d)
		evidence["cancellation_notice"] = action == "cancel"
	default:
		return d, services.ErrInvalidFilter
	}
	if e != nil {
		return d, e
	}
	target := d.ID
	if id > 0 {
		target = id
	}
	d, e = readContract(ctx, tx, campaign, kind, target, false)
	if e != nil {
		return d, e
	}
	if action == "create" || action == "update" || action == "delete" || action == "restore" {
		evidence["after"] = json.RawMessage(d.Data)
		evidence["before_deleted"] = before.Deleted
		evidence["after_deleted"] = d.Deleted
	}
	var cancellation *models.ContractRecord
	if action == "cancel" {
		child, err := contractCancellationDraft(ctx, tx, a, d, c.Reason)
		if err != nil {
			return d, err
		}
		cancellation = &child
		evidence["cancellation_agreement_id"] = child.ID
	}

	event, e := contractEvent(ctx, tx, a, d, action, evidence)
	if e != nil {
		return d, e
	}
	if action == "issue" || action == "cancel" || action == "vendor-sign" || action == "external-sign" {
		recipients, err := contractRecipients(ctx, tx, d, p)
		if err != nil {
			return d, err
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO contracts.delivery_outbox(event_id,recipient_snapshot) VALUES($1,$2)`, event, recipients); e != nil {
			return d, e
		}
	}
	if cancellation != nil {
		if _, e = contractEvent(ctx, tx, a, *cancellation, "draft", map[string]any{"cancellation_of": d.ID, "reason": c.Reason}); e != nil {
			return d, e
		}
		d = *cancellation
	}

	if c.RequestKey != "" {
		if _, e = tx.ExecContext(ctx, `INSERT INTO contracts.commands(request_key,actor_id,campaign_id,payload,kind,record_id) VALUES($1,$2,$3,$4,$5,$6)`, c.RequestKey, a.ID, campaign, payload, kind, d.ID); e != nil {
			return d, e
		}
	}
	return d, tx.Commit()
}
func documentHash(d models.ContractRecord) string {
	payload := append([]byte(nil), d.Data...)
	if d.LegacyID != nil && len(d.OriginalSourceBytes) > 2 {
		payload = append(payload, d.OriginalSourceBytes...)
		payload = append(payload, d.OriginalSourceEncodings...)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
func reviewBasis(ctx context.Context, tx *sql.Tx, campaign, party int64, ref string) (string, error) {
	parts := strings.Split(ref, ":")
	if len(parts) != 2 {
		return "", contractError("Use an assignment:ID or line:ID reference.")
	}
	id, e := strconv.ParseInt(parts[1], 10, 64)
	if e != nil {
		return "", services.ErrInvalidFilter
	}
	var data []byte
	switch parts[0] {
	case "assignment":
		e = tx.QueryRowContext(ctx, `SELECT jsonb_build_array(a.data,f.data,b.data,(SELECT jsonb_agg(to_jsonb(m) ORDER BY m.id) FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=s.snapshot_id AND m.campaign_id=a.campaign_id AND m.unit_id=(a.data->>'billboardId')::bigint)) FROM flights.records a JOIN flights.records f ON f.kind='flight' AND f.id=a.flight_id AND f.campaign_id=a.campaign_id JOIN legacy.current_snapshot s ON true JOIN inventory.effective b ON b.snapshot_id=s.snapshot_id AND b.source_table='billboard' AND b.source_id=(a.data->>'billboardId')::bigint WHERE a.kind='assignment' AND a.id=$1 AND a.campaign_id=$2 AND NOT a.is_deleted AND ($3::bigint=0 OR (b.data->>'companyId')::bigint=$3)`, id, campaign, party).Scan(&data)
	case "line":
		e = tx.QueryRowContext(ctx, `SELECT data FROM contracts.records WHERE kind='line' AND id=$1 AND campaign_id=$2 AND NOT is_deleted AND ($3::bigint=0 OR party_id=$3)`, id, campaign, party).Scan(&data)
	default:
		return "", services.ErrInvalidFilter
	}
	if e != nil {
		return "", e
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
func contractRecipients(ctx context.Context, tx *sql.Tx, d models.ContractRecord, p models.Campaign) (string, error) {
	// Hold an explicit recipient snapshot. Contact responsibility is business data,
	// never an implicit grant of login access.
	rows, e := tx.QueryContext(ctx, `SELECT c.id,c.email,c.first_name,c.last_name FROM crm.contacts c JOIN crm.contact_responsibility_summary r ON r.contact_id=c.id WHERE c.company_id=$1 AND NOT c.is_deleted AND c.business_status=1 AND r.contracts AND c.email<>'' ORDER BY c.id`, d.PartyID)
	if e != nil {
		return "", e
	}
	recipients := []map[string]any{}
	for rows.Next() {
		var id int64
		var email, first, last string
		if e = rows.Scan(&id, &email, &first, &last); e != nil {
			break
		}
		recipients = append(recipients, map[string]any{"contact_id": id, "email": email, "name": first + " " + last})
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return "", e
	}
	return contractJSON(map[string]any{"party": recipients, "source_staff_owner_id": p.OwnerID, "source": "contract responsibilities at command time", "document": fmt.Sprintf("%s:%d", d.Kind, d.ID), "document_revision": d.Revision, "document_unit_format": func() string {
		if d.Kind == "vendor" {
			return "vendor"
		}
		return "both"
	}()}), nil
}

func contractDraftStillCurrent(ctx context.Context, tx *sql.Tx, d models.ContractRecord) error {
	var later bool
	if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM contracts.records WHERE campaign_id=$1 AND kind=$2 AND party_id=$3 AND NOT is_deleted AND phase IN('issued','executed') AND coalesce(nullif(data->>'versionNumber',''),'0')::bigint>$4)`, d.CampaignID, d.Kind, d.PartyID, d.Int("versionNumber")).Scan(&later); e != nil {
		return e
	}
	if later {
		return services.ErrConflict
	}
	if d.Value("isCancelation") == "1" && d.Int("cancellationOf") > 0 {
		parent, e := readContract(ctx, tx, d.CampaignID, d.Kind, d.Int("cancellationOf"), false)
		if e != nil {
			return e
		}
		if parent.Phase != "cancelled" || parent.Revision != d.Int("cancelledParentRevision") || documentHash(parent) != d.Value("cancelledParentHash") {
			return services.ErrConflict
		}
		return nil
	}
	fresh, e := contractPreview(ctx, tx, d.CampaignID, d.PartyID, d.Kind)
	if e != nil {
		return e
	}
	var oldData, newData map[string]any
	_ = json.Unmarshal(d.Data, &oldData)
	_ = json.Unmarshal(fresh.Data, &newData)
	for _, key := range []string{"inputHash", "versionNumber", "contractDate"} {
		delete(oldData, key)
		delete(newData, key)
	}
	if contractJSON(oldData) != contractJSON(newData) {
		return contractError("The campaign or contract preparation changed after this draft. Create and review a new version.")
	}
	if fresh.Value("inputHash") != d.Value("inputHash") {
		return services.ErrConflict
	}
	if len(fresh.Warnings) > 0 {
		return contractError("Resolve preparation checks before issuing.")
	}
	return nil
}
func contractCancellationDraft(ctx context.Context, tx *sql.Tx, a models.StaffProfile, parent models.ContractRecord, reason string) (models.ContractRecord, error) {
	var version int64
	if e := tx.QueryRowContext(ctx, `SELECT coalesce(max(coalesce(nullif(data->>'versionNumber',''),'0')::bigint),0)+1 FROM contracts.records WHERE campaign_id=$1 AND party_id=$2 AND kind=$3`, parent.CampaignID, parent.PartyID, parent.Kind).Scan(&version); e != nil {
		return models.ContractRecord{}, e
	}
	data := map[string]any{}
	for k, v := range parent.Values {
		data[k] = v
	}
	for _, k := range []string{"id", "status", "rowStatus", "revisedBy", "dateRevised", "serialItems", "vendorNotes"} {
		delete(data, k)
	}
	for _, k := range []string{"miUserId", "miFirst", "miLast", "miInitials", "miInitialsTS", "miInitialsIP", "vendorContactId", "vendorContactFirst", "vendorContactLast", "vendorInitials", "vendorInitials2", "vendorInitialsTS", "vendorInitials2TS", "vendorSignIP", "clientContactId", "clientContactFirst", "clientContactLast", "clientInitials", "clientInitials2", "clientInitialsTS", "clientInitials2TS", "clientSignIP"} {
		data[k] = ""
	}
	data["versionNumber"] = strconv.FormatInt(version, 10)
	data["contractDate"] = contracts.BusinessDate(time.Now())
	data["isCancelation"] = "1"
	data["cancellationOf"] = strconv.FormatInt(parent.ID, 10)
	data["cancelledParentRevision"] = strconv.FormatInt(parent.Revision, 10)
	data["cancelledParentHash"] = documentHash(parent)
	data["cancellationReason"] = reason
	data["originalTotalCost"] = parent.Value("totalCost")
	data["totalCost"] = "0"
	data["originalAgreementSnapshot"] = map[string]any{"fields": json.RawMessage(parent.Data), "original_source_bytes": json.RawMessage(parent.OriginalSourceBytes), "original_source_encodings": json.RawMessage(parent.OriginalSourceEncodings)}
	lines := []map[string]string{}
	for _, old := range parent.Lines {
		line := map[string]string{}
		for k, v := range old {
			line[k] = v
		}
		for _, k := range []string{"totalCost", "vendorQuote", "installCost", "productionCost", "taxesAndFees", "agencyFee", "copyChangeCost"} {
			line[k] = "0"
		}
		line["displayZeroMediaCost"] = "1"
		delete(line, "reviewReason")
		delete(line, "reviewRequired")
		lines = append(lines, line)
	}
	data["nativeLines"] = lines
	data["nativeNotes"] = []map[string]string{}
	data["nativeAttachments"] = []models.ContractRecord{}
	data["warnings"] = []string{}
	data["inputHash"] = documentHash(parent)
	return contractRecord(tx.QueryRowContext(ctx, `INSERT INTO contracts.records(kind,campaign_id,party_id,data,phase,updated_by,updated_at) VALUES($1,$2,$3,$4,'draft',$5,clock_timestamp()) RETURNING `+contractColumns, parent.Kind, parent.CampaignID, parent.PartyID, contractJSON(data), a.ID))
}
