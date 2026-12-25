package postgres

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"gohst/app/contracts"
	"gohst/app/models"
	"gohst/app/services"
	"strconv"
	"strings"
	"time"
)

type Contracts struct{ db *sql.DB }

func NewContracts(db *sql.DB) *Contracts { return &Contracts{db} }

// A withdrawn draft is not an issued agreement, even though both can have a
// cancelled state. Visibility follows issuance evidence, not state names alone.
const contractVendorVisible = `kind='vendor' AND NOT is_deleted AND ((legacy_id IS NULL AND EXISTS(SELECT 1 FROM contracts.events visible WHERE visible.kind='vendor' AND visible.record_id=contracts.records.id AND visible.action='issue')) OR (legacy_id IS NOT NULL AND (coalesce(data->>'miInitials','')<>'' OR coalesce(data->>'vendorInitials','')<>'')))`
const contractColumns = `kind,id,legacy_id,campaign_id,party_id,revision,is_deleted,phase,data,original_source_bytes,original_source_encodings,bytes_snapshot_id`

func contractValues(data []byte) map[string]string {
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(data, &raw)
	out := map[string]string{}
	for k, v := range raw {
		if string(v) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
		} else if len(v) > 0 && v[0] != '[' && v[0] != '{' {
			out[k] = string(v)
		}
	}
	return out
}
func contractRecord(row scanner) (models.ContractRecord, error) {
	var r models.ContractRecord
	e := row.Scan(&r.Kind, &r.ID, &r.LegacyID, &r.CampaignID, &r.PartyID, &r.Revision, &r.Deleted, &r.Phase, &r.Data, &r.OriginalSourceBytes, &r.OriginalSourceEncodings, &r.BytesSnapshotID)
	if e != nil {
		return r, e
	}
	r.Values = contractValues(r.Data)
	var original map[string]*string
	var encodings map[string]string
	_ = json.Unmarshal(r.OriginalSourceBytes, &original)
	_ = json.Unmarshal(r.OriginalSourceEncodings, &encodings)
	if r.LegacyID != nil && (r.Kind == "vendor" || r.Kind == "agency") {
		for key, value := range original {
			if key == "serialItems" || key == "vendorNotes" || value == nil {
				continue
			}
			raw, err := hex.DecodeString(*value)
			if err != nil {
				continue
			}
			if text, err := contracts.OriginalText(raw, encodings[key]); err == nil {
				r.Values[key] = text
			}
		}
	}
	originalHex := func(key string) string {
		if p := original[key]; p != nil {
			return *p
		}
		return ""
	}

	if r.Kind == "agency" && r.LegacyID != nil {
		for _, x := range []struct{ from, to string }{{"clientName", "vendorName"}, {"clientAddress1", "vendorAddress1"}, {"clientAddress2", "vendorAddress2"}, {"clientCity", "vendorCity"}, {"clientState", "vendorState"}, {"clientZip", "vendorZip"}, {"clientContactFirst", "vendorContactFirst"}, {"clientContactLast", "vendorContactLast"}, {"clientInitials", "vendorInitials"}, {"clientInitials2", "vendorInitials2"}, {"clientInitialsTS", "vendorInitialsTS"}, {"clientInitials2TS", "vendorInitials2TS"}} {
			r.Values[x.to] = r.Values[x.from]
		}
		if r.Value("termsAndConditions") == "" {
			r.Values["termsAndConditions"] = contracts.AgencyTerms(r.Value("ourCompanyName"))
		}
	}
	if r.Kind == "selection" && r.Values["profileId"] == "" {
		r.Values["profileId"] = r.Value("vendorBillingProfileId")
	}
	if r.LegacyID != nil && r.Kind == "vendor" {
		r.Values["termsAndConditions"] = contracts.VendorTerms(r.Value("ourCompanyName"), r.Value("vendorName"))
	}
	r.Warnings = []string{}
	r.Lines = []map[string]string{}
	r.Notes = []map[string]string{}
	var native struct {
		Lines       []map[string]string     `json:"nativeLines"`
		Notes       []map[string]string     `json:"nativeNotes"`
		Attachments []models.ContractRecord `json:"nativeAttachments"`
		Warnings    []string                `json:"warnings"`
	}
	if e = json.Unmarshal(r.Data, &native); e != nil {
		return r, e
	}
	r.Lines = native.Lines
	r.Notes = native.Notes
	r.Attachments = native.Attachments
	r.Warnings = append(r.Warnings, native.Warnings...)
	if r.LegacyID != nil && (r.Kind == "vendor" || r.Kind == "agency") {
		r.Lines, r.EncodingRecovered, e = contracts.SourceRows(r.Value("serialItems"), originalHex("serialItems"), encodings["serialItems"])
		if e != nil {
			r.Warnings = append(r.Warnings, "The original line data could not be decoded safely. Its raw source remains available for download.")
		}
		if len(r.Lines) == 0 {
			r.Warnings = append(r.Warnings, "No line snapshot was stored for this historical agreement. Its original totals and signatures are retained; current inventory is not used to invent historical line items.")
		}
		r.Notes, _, e = contracts.SourceRows(r.Value("vendorNotes"), originalHex("vendorNotes"), encodings["vendorNotes"])
		if e != nil {
			r.Warnings = append(r.Warnings, "The original notes require review; raw source retained.")
		}
	}
	return r, nil
}
func readContract(ctx context.Context, tx *sql.Tx, campaign int64, kind string, id int64, lock bool) (models.ContractRecord, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	v, e := contractRecord(tx.QueryRowContext(ctx, "SELECT "+contractColumns+" FROM contracts.records WHERE (campaign_id=$1 OR kind='profile' AND campaign_id=0) AND kind=$2 AND id=$3"+suffix, campaign, kind, id))
	if v.Kind == "profile" {
		v.CampaignID = campaign
	}
	return v, e
}
func (r *Contracts) List(ctx context.Context, a models.StaffProfile, campaign, party int64, state, q string, page int, vendor bool) (models.CampaignContracts, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	d := models.CampaignContracts{Records: []models.ContractRecord{}, Vendors: []models.FlightOption{}, State: state, Query: q, Page: page, PartyID: party}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: !vendor, Isolation: sql.LevelRepeatableRead}, a, "campaign_contract.go.List")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	if vendor {
		if _, e = authorizeRFP(ctx, tx, a, party, false); e != nil {
			return d, e
		}
	} else {
		d.Campaign, e = flightCampaign(ctx, tx, campaign, false)
		if e != nil {
			return d, e
		}
	}
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT s.imported_at FROM contracts.snapshots s JOIN contracts.import i ON i.snapshot_id=s.id)`).Scan(&d.ImportedAt); e != nil {
		return d, e
	}
	where := `campaign_id=$1 AND ($2::bigint=0 OR party_id=$2) AND kind IN('vendor','agency') AND ($3='all' OR ($3='deleted' AND is_deleted) OR ($3='history' AND NOT is_deleted AND (phase IN('superseded','cancelled') OR phase='legacy' AND data->>'status'='3')) OR ($3='current' AND NOT is_deleted AND phase NOT IN('superseded','cancelled') AND (phase<>'legacy' OR coalesce(data->>'status','')<>'3'))) AND ($4='' OR concat_ws(' ',data->>'contractNumber',data->>'vendorName',data->>'clientName',data->>'campaignName') ILIKE $5)`
	args := []any{campaign, party, state, q, literalSearch(q)}
	if vendor {
		where = `party_id=$2 AND ` + contractVendorVisible + ` AND ($1::bigint=0 OR campaign_id=$1) AND ($4='' OR concat_ws(' ',data->>'contractNumber',data->>'campaignName') ILIKE $5) AND $3::text IS NOT NULL AND EXISTS(SELECT 1 FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=campaign_id AND p.row_status=1 AND coalesce(p.hide_from_vendors,0)<>1)`
	}

	if e = tx.QueryRowContext(ctx, "SELECT count(*) FROM contracts.records WHERE "+where, args...).Scan(&d.Total); e != nil {
		return d, e
	}
	args = append(args, (page-1)*25)
	rows, e := tx.QueryContext(ctx, "SELECT "+contractColumns+" FROM contracts.records WHERE "+where+" ORDER BY id DESC LIMIT 25 OFFSET $6", args...)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		v, err := contractRecord(rows)
		if err != nil {
			rows.Close()
			return d, err
		}
		if v.Kind == "profile" {
			v.CampaignID = campaign
		}
		d.Records = append(d.Records, v)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return d, e
	}
	if !vendor {
		rows, e = tx.QueryContext(ctx, `SELECT DISTINCT id,name FROM (SELECT coalesce(c.id,(b.data->>'companyId')::bigint) id,coalesce(c.name,'Vendor #'||(b.data->>'companyId')) name FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id JOIN inventory.effective b ON b.snapshot_id=m.snapshot_id AND b.source_table='billboard' AND b.source_id=m.unit_id LEFT JOIN crm.companies c ON c.id=(b.data->>'companyId')::bigint WHERE m.campaign_id=$1 AND m.status=1 AND m.row_status=1 UNION SELECT r.party_id,coalesce(c.name,'Party #'||r.party_id::text) FROM contracts.records r LEFT JOIN crm.companies c ON c.id=r.party_id WHERE r.campaign_id=$1 AND r.party_id>0) x ORDER BY name,id`, campaign)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var id int64
			var name string
			if e = rows.Scan(&id, &name); e != nil {
				break
			}
			d.Vendors = append(d.Vendors, models.FlightOption{Value: strconv.FormatInt(id, 10), Label: name})
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
		rows, e = tx.QueryContext(ctx, "SELECT "+contractColumns+` FROM contracts.records WHERE (campaign_id=$1 OR kind='profile' AND campaign_id=0 AND party_id=$2) AND kind NOT IN('vendor','agency','mbox','approval') AND ($2::bigint=0 OR party_id IN(0,$2)) AND ($3='all' OR is_deleted=($3='deleted')) ORDER BY kind,id LIMIT 5001`, campaign, party, state)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			v, err := contractRecord(rows)
			if err != nil {
				rows.Close()
				return d, err
			}
			if v.Kind == "profile" {
				v.CampaignID = campaign
			}
			d.Records = append(d.Records, v)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return d, e
		}
	}
	if !vendor {
		d.Options = map[string][]models.FlightOption{}
		rows, e = tx.QueryContext(ctx, `SELECT source_table,source_id,coalesce(data->>'dmaShort',data->>'content','') FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table IN('lu_market','lu_advertisingtype') AND coalesce(data->>'rowStatus','1')='1' ORDER BY source_table,3,source_id`)
		if e != nil {
			return d, e
		}
		for rows.Next() {
			var table, label string
			var id int64
			if e = rows.Scan(&table, &id, &label); e != nil {
				break
			}
			key := "marketId"
			if table == "lu_advertisingtype" {
				key = "typeId"
			}
			d.Options[key] = append(d.Options[key], models.FlightOption{Value: strconv.FormatInt(id, 10), Label: label})
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return d, e
		}
	}

	return d, tx.Commit()
}
func (r *Contracts) Detail(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id int64, vendor bool) (models.CampaignContracts, error) {
	d := models.CampaignContracts{History: []models.ContractEvent{}}
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: !vendor, Isolation: sql.LevelRepeatableRead}, a, "campaign_contract.go.Detail")
	if e != nil {
		return d, e
	}
	defer tx.Rollback()
	if vendor {
		if kind != "vendor" {
			return d, services.ErrForbidden
		}
		var party int64
		if e = tx.QueryRowContext(ctx, `SELECT campaign_id,party_id FROM contracts.records WHERE id=$1 AND `+contractVendorVisible, id).Scan(&campaign, &party); e != nil {
			return d, e
		}
		if _, e = authorizeRFP(ctx, tx, a, party, false); e != nil {
			return d, e
		}
	}
	d.Campaign, e = flightCampaign(ctx, tx, campaign, false)
	if e != nil {
		return d, e
	}
	if vendor && (d.Campaign.RowStatus != 1 || d.Campaign.HideFromVendors == 1) {
		return d, services.ErrForbidden
	}
	d.Detail, e = readContract(ctx, tx, campaign, kind, id, false)
	if e != nil {
		return d, e
	}
	if d.Detail.LegacyID != nil {
		stateRows, err := tx.QueryContext(ctx, `SELECT id,code FROM crm.states`)
		if err != nil {
			return d, err
		}
		for stateRows.Next() {
			var id int64
			var code string
			if err = stateRows.Scan(&id, &code); err != nil {
				break
			}
			for _, key := range []string{"ourCompanyState", "vendorState"} {
				if d.Detail.Value(key) == strconv.FormatInt(id, 10) {
					d.Detail.Values[key] = code
				}
			}
		}
		if err == nil {
			err = stateRows.Err()
		}
		stateRows.Close()
		if err != nil {
			return d, err
		}
	}

	rows, e := tx.QueryContext(ctx, `SELECT e.id,e.revision,e.action,concat_ws(' ',u.firstname,u.lastname),e.created_at,e.evidence FROM contracts.events e JOIN users u ON u.id=e.actor_id WHERE (e.campaign_id=$1 OR $2='profile') AND e.kind=$2 AND e.record_id=$3 ORDER BY e.id`, campaign, kind, id)
	if e != nil {
		return d, e
	}
	for rows.Next() {
		var v models.ContractEvent
		if e = rows.Scan(&v.ID, &v.Revision, &v.Action, &v.Actor, &v.Date, &v.Evidence); e != nil {
			break
		}
		var signature map[string]json.RawMessage
		_ = json.Unmarshal(v.Evidence, &signature)
		var signedName string
		if json.Unmarshal(signature["name"], &signedName) == nil && signedName != "" {
			v.Actor = signedName
		}
		if vendor {
			var evidence map[string]any
			_ = json.Unmarshal(v.Evidence, &evidence)
			for k := range evidence {
				if k != "initials" && k != "consent" && k != "terms_consent" && k != "document_hash" && k != "name" && k != "reason" {
					delete(evidence, k)
				}
			}
			v.Evidence, _ = json.Marshal(evidence)
		}
		d.History = append(d.History, v)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	return d, tx.Commit()
}
func (r *Contracts) Preview(ctx context.Context, campaign, party int64, kind string) (models.ContractRecord, error) {
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}, nil, "campaign_contract.go.Preview")
	if e != nil {
		return models.ContractRecord{}, e
	}
	defer tx.Rollback()
	v, e := contractPreview(ctx, tx, campaign, party, kind)
	if e != nil {
		return v, e
	}
	return v, tx.Commit()
}
func contractError(message string) error {
	return &services.ValidationError{Fields: map[string]string{"_form": message}}
}
func contractJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
func contractEvent(ctx context.Context, tx *sql.Tx, a models.StaffProfile, r models.ContractRecord, action string, evidence any) (int64, error) {
	var id int64
	e := tx.QueryRowContext(ctx, `INSERT INTO contracts.events(campaign_id,kind,record_id,revision,actor_id,action,evidence) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, r.CampaignID, r.Kind, r.ID, r.Revision, a.ID, action, contractJSON(evidence)).Scan(&id)
	return id, e
}
func (r *Contracts) AddAsset(ctx context.Context, campaign, actor int64, a models.FlightAsset) (models.FlightAsset, error) {
	tx, e := beginTrackedTx(ctx, r.db, nil, actor, "campaign_contract.go.AddAsset")
	if e != nil {
		return a, e
	}
	defer tx.Rollback()
	if _, e = flightCampaign(ctx, tx, campaign, true); e != nil {
		return a, e
	}
	a.CampaignID = campaign
	e = tx.QueryRowContext(ctx, `INSERT INTO contracts.assets(campaign_id,storage_key,name,mime,size,digest,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, campaign, a.StorageKey, a.Name, a.MIME, a.Size, a.Digest, actor).Scan(&a.ID)
	if e != nil {
		return a, e
	}
	return a, tx.Commit()
}
func (r *Contracts) Asset(ctx context.Context, a models.StaffProfile, campaign, id int64, vendor bool) (models.FlightAsset, error) {
	var v models.FlightAsset
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{ReadOnly: !vendor}, a, "campaign_contract.go.Asset")
	if e != nil {
		return v, e
	}
	defer tx.Rollback()
	if vendor {
		// Frozen attachment membership and issued-document visibility are checked before bytes open.
		var party int64
		e = tx.QueryRowContext(ctx, `SELECT r.party_id FROM contracts.records r WHERE r.campaign_id=$1 AND r.kind='vendor' AND r.phase IN('issued','executed') AND NOT r.is_deleted AND EXISTS(SELECT 1 FROM jsonb_array_elements(r.data->'nativeAttachments') at WHERE (at->'values'->>'assetId')::bigint=$2) ORDER BY r.id DESC LIMIT 1`, campaign, id).Scan(&party)
		if e != nil {
			return v, e
		}
		if _, e = authorizeRFP(ctx, tx, a, party, false); e != nil {
			return v, e
		}
	}
	e = tx.QueryRowContext(ctx, `SELECT id,campaign_id,storage_key,name,mime,size,digest FROM contracts.assets WHERE campaign_id=$1 AND id=$2`, campaign, id).Scan(&v.ID, &v.CampaignID, &v.StorageKey, &v.Name, &v.MIME, &v.Size, &v.Digest)
	if e != nil {
		return v, e
	}
	return v, tx.Commit()
}

// Source attachment paths never enter a public URL or an arbitrary file opener.
func (r *Contracts) Attachment(ctx context.Context, campaign, id int64) (string, error) {
	var path string
	e := r.db.QueryRowContext(ctx, `SELECT data->>'document' FROM contracts.records WHERE campaign_id=$1 AND kind='attachment' AND id=$2`, campaign, id).Scan(&path)
	if path == "" && e == nil {
		e = sql.ErrNoRows
	}
	return strings.TrimPrefix(path, "/"), e
}
