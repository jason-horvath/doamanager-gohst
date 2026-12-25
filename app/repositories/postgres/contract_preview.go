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
	"strconv"
	"strings"
	"time"
)

func contractCompany(ctx context.Context, tx *sql.Tx, id int64) (map[string]string, error) {
	var data []byte
	e := tx.QueryRowContext(ctx, `SELECT coalesce(r.data,'{}') || jsonb_build_object('companyName',c.name,'companyTypeId',c.type_id,'status',c.business_status,'email',c.email,'phone',c.phone,'address1',coalesce(a.address1,''),'address2',coalesce(a.address2,''),'city',coalesce(a.city,''),'state',coalesce(st.code,''),'zip',coalesce(a.postal_code,''),'isDeleted',c.is_deleted) FROM crm.companies c JOIN legacy.current_snapshot s ON true LEFT JOIN legacy.records r ON r.snapshot_id=s.snapshot_id AND r.source_table='company' AND r.source_id=c.legacy_id LEFT JOIN crm.company_addresses a ON a.company_id=c.id AND a.kind='primary' LEFT JOIN crm.states st ON st.id=a.state_id WHERE c.id=$1`, id).Scan(&data)
	if e != nil {
		return nil, e
	}
	return contractValues(data), nil
}
func contractPreview(ctx context.Context, tx *sql.Tx, campaign, party int64, kind string) (models.ContractRecord, error) {
	d := models.ContractRecord{Kind: kind, CampaignID: campaign, PartyID: party, Phase: "draft", Values: map[string]string{}, Lines: []map[string]string{}, Notes: []map[string]string{}, Attachments: []models.ContractRecord{}, Warnings: []string{}}
	p, e := flightCampaign(ctx, tx, campaign, false)
	if e != nil {
		return d, e
	}
	var original []byte
	var base int64
	e = tx.QueryRowContext(ctx, `SELECT r.data,r.snapshot_id FROM campaign.effective r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='proposal' AND r.source_id=$1`, campaign).Scan(&original, &base)
	if e != nil {
		return d, e
	}
	pv := contractValues(original)
	billing, _ := strconv.Atoi(pv["billingTypeId"])
	if p.RowStatus != 1 {
		d.Warnings = append(d.Warnings, "This campaign is deleted.")
	}
	if p.StageID != 2 && p.StageID != 5 {
		d.Warnings = append(d.Warnings, "Contracts can be issued for won or on-hold campaigns only.")
	}

	if p.JobStageID == 3 {
		d.Warnings = append(d.Warnings, "This job is cancelled.")
	}
	if kind == "agency" && party != p.AgencyID && party != p.ClientID {
		return d, contractError("Choose this campaign's agency or advertiser.")
	}
	co, e := contractCompany(ctx, tx, party)
	if e != nil {
		return d, e
	}
	if kind == "vendor" && co["companyTypeId"] != "3" {
		d.Warnings = append(d.Warnings, "Insertion orders require a vendor company. Use an agency/advertiser agreement for this party.")
	}
	if co["status"] != "1" {
		d.Warnings = append(d.Warnings, "Activate the business party before issuing a new agreement.")
	}
	if co["isDeleted"] == "true" {
		d.Warnings = append(d.Warnings, "The agreement party is deleted.")
	}
	values := d.Values
	values["campaignName"] = p.DisplayName()
	var brief []byte
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(b.content,p.brief) FROM readmodel.effective_campaigns p LEFT JOIN campaign.briefs b ON b.campaign_id=p.id WHERE p.snapshot_id=$1 AND p.id=$2`, base, campaign).Scan(&brief); err != nil {
		return d, err
	}
	briefValues := contractValues(brief)
	values["specialNotes"] = briefValues["specialNotes"]
	values["specialInstructions"] = briefValues["specialInstructions"]
	values["csrName"] = p.OwnerName
	values["sourceCsrId"] = strconv.FormatInt(p.OwnerID, 10)
	values["proposalId"] = strconv.FormatInt(campaign, 10)
	values["vendorId"] = strconv.FormatInt(party, 10)
	values["vendorName"] = co["companyName"]
	values["agencyName"] = p.AgencyName
	values["clientName"] = p.ClientName
	values["agencyId"] = strconv.FormatInt(p.AgencyID, 10)
	values["clientId"] = strconv.FormatInt(p.ClientID, 10)
	values["billingTypeId"] = strconv.Itoa(billing)
	values["hardTakeDownDate"] = pv["hardTakeDownDate"]
	values["contractDate"] = contracts.BusinessDate(time.Now())
	values["baseSnapshotId"] = strconv.FormatInt(base, 10)
	for _, x := range []struct{ from, to string }{{"address1", "vendorAddress1"}, {"address2", "vendorAddress2"}, {"city", "vendorCity"}, {"state", "vendorState"}, {"zip", "vendorZip"}, {"contractEmail", "contractEmail"}} {
		values[x.to] = co[x.from]
	}
	// DOA defaults mirror its current source configuration, frozen in each version.
	values["ourCompanyName"] = "Digital Outdoor Advertising"
	values["ourCompanyAddress"] = "1040 Broad Street, Suite 203"
	values["ourCompanyCity"] = "Shrewsbury"
	values["ourCompanyState"] = "NJ"
	values["ourCompanyZip"] = "07702"
	values["ourCompanyPhone"] = "(732) 603-1902"
	values["issuerContractEmail"] = "contract@digitaloutdooradvertising.com"
	values["popEmail"] = "production@digitaloutdooradvertising.com"
	values["issuerAttention"] = "Larry Clark"
	values["vendorContractEmail"] = values["contractEmail"]
	values["contractEmail"] = values["issuerContractEmail"]
	if p.ClientID > 0 {
		client, err := contractCompany(ctx, tx, p.ClientID)
		if err != nil {
			return d, err
		}
		values["clientTerms"] = client["termsAndConditions"]
		values["clientCode"] = client["companyCode"]
		if values["clientCode"] != "" {
			values["clientName"] += " (" + values["clientCode"] + ")"
		}
	}
	if p.AgencyID > 0 {
		agency, err := contractCompany(ctx, tx, p.AgencyID)
		if err != nil {
			return d, err
		}
		values["agencyTerms"] = agency["termsAndConditions"]
	}
	if pv["cancellationId"] != "" && pv["cancellationId"] != "0" {
		var terms string
		e = tx.QueryRowContext(ctx, `SELECT coalesce(data->>'title','')||'<br>'||coalesce(data->>'content','') FROM legacy.records WHERE snapshot_id=$1 AND source_table='lu_cancellation_clause' AND source_id=$2::bigint`, base, pv["cancellationId"]).Scan(&terms)
		if e != nil && e != sql.ErrNoRows {
			return d, e
		}
		values["agencyTerms"] += "<br>" + terms
	}
	if kind == "vendor" {
		values["termsAndConditions"] = contracts.VendorTerms(values["ourCompanyName"], values["vendorName"])
	} else {
		values["termsAndConditions"] = contracts.AgencyTerms(values["ourCompanyName"])
	}
	var version int64
	e = tx.QueryRowContext(ctx, `SELECT coalesce(max(coalesce(nullif(data->>'versionNumber',''),'0')::bigint),0)+1 FROM contracts.records WHERE campaign_id=$1 AND party_id=$2 AND kind=$3`, campaign, party, kind).Scan(&version)
	if e != nil {
		return d, e
	}
	values["versionNumber"] = strconv.FormatInt(version, 10)
	values["contractNumber"] = fmt.Sprintf("D-%04d-%05d-0000", campaign, party)
	if kind == "agency" {
		values["contractNumber"] = fmt.Sprintf("C-%04d-%05d", campaign, party)
	}
	var imported bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM flights.import)`).Scan(&imported); e != nil {
		return d, e
	}
	if !imported {
		d.Warnings = append(d.Warnings, "Complete Flights import is required before calculating agreements.")
	}
	var selected int64
	e = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT coalesce(data->>'vendorBillingProfileId',data->>'profileId')::bigint FROM contracts.records WHERE kind='selection' AND campaign_id=$1 AND party_id=$2 AND NOT is_deleted ORDER BY id DESC LIMIT 1),0)`, campaign, party).Scan(&selected)
	if e != nil {
		return d, e
	}
	if kind == "vendor" && selected > 0 {
		var raw []byte
		e = tx.QueryRowContext(ctx, `SELECT data FROM contracts.records WHERE kind='profile' AND id=$1 AND party_id=$2 AND NOT is_deleted`, selected, party).Scan(&raw)
		if e == sql.ErrNoRows {
			d.Warnings = append(d.Warnings, "The selected billing profile is missing or inactive. Select a valid profile or the vendor address.")
		} else if e != nil {
			return d, e
		} else {
			profile := contractValues(raw)
			values["vendorBillingProfileId"] = strconv.FormatInt(selected, 10)
			values["billingProfileLabel"] = profile["label"]
			if profile["billingCompanyName"] != "" {
				values["vendorName"] = profile["billingCompanyName"]
			}
			for _, x := range []struct{ from, to string }{{"address1", "vendorAddress1"}, {"address2", "vendorAddress2"}, {"city", "vendorCity"}, {"state", "vendorState"}, {"zip", "vendorZip"}} {
				values[x.to] = profile[x.from]
			}
		}
	}
	if kind == "vendor" {
		values["termsAndConditions"] = contracts.VendorTerms(values["ourCompanyName"], values["vendorName"])
	}
	// Preparation is frozen, not joined again when the agreement is later viewed.
	rows, e := tx.QueryContext(ctx, "SELECT "+contractColumns+` FROM contracts.records WHERE campaign_id=$1 AND kind IN('line','note','attachment','review','clearance') AND NOT is_deleted AND (party_id=0 OR $3='agency' OR party_id=$2) ORDER BY kind,id`, campaign, party, kind)
	if e != nil {
		return d, e
	}
	prep := []models.ContractRecord{}
	reviews := map[string]models.ContractRecord{}
	for rows.Next() {
		v, err := contractRecord(rows)
		if err != nil {
			rows.Close()
			return d, err
		}
		prep = append(prep, v)
		if v.Kind == "review" {
			reviews[v.Value("reference")] = v
		}
		if v.Kind == "note" && (v.Value("noteType") == "3" || kind == "vendor" && v.Value("noteType") == "1" || kind == "agency" && v.Value("noteType") == "2") {
			d.Notes = append(d.Notes, v.Values)
		}
		if v.Kind == "attachment" && (v.PartyID == party || v.PartyID == 0) {
			d.Attachments = append(d.Attachments, v)
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return d, e
	}
	if p.JobStageID == 0 {
		reviewed := false
		for _, v := range prep {
			if v.Kind == "clearance" && v.Value("basisHash") == contractStatusBasis(p) {
				reviewed = true
				values["statusReview"] = v.Value("reason")
			}
		}
		if !reviewed {
			d.Warnings = append(d.Warnings, "The legacy query excludes this campaign because its job status is unset. Record a status review and explicit decision before creating an agreement.")
		}
	}
	// Raw assignment identity stays distinct even when the old SQL grouped two
	// assignments together. Such rows require reviewed totals before issuance.
	rows, e = tx.QueryContext(ctx, `SELECT a.id,a.data,f.id,f.data,b.data,
 (SELECT count(*) FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=s.snapshot_id AND m.campaign_id=$1 AND m.unit_id=(a.data->>'billboardId')::bigint AND m.status=1 AND m.row_status=1),
 coalesce(c.name,''),coalesce(m.data->>'dmaShort',''),coalesce(t.data->>'content','')
 FROM flights.records a JOIN flights.records f ON f.kind='flight' AND f.id=a.flight_id AND f.campaign_id=a.campaign_id
 CROSS JOIN legacy.current_snapshot s JOIN inventory.effective b ON b.snapshot_id=s.snapshot_id AND b.source_table='billboard' AND b.source_id=(a.data->>'billboardId')::bigint
 LEFT JOIN crm.companies c ON c.id=(b.data->>'companyId')::bigint
 LEFT JOIN legacy.records m ON m.snapshot_id=s.snapshot_id AND m.source_table='lu_market' AND m.source_id=(b.data->>'marketId')::bigint
 LEFT JOIN legacy.records t ON t.snapshot_id=s.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=(b.data->>'typeId')::bigint
 WHERE a.kind='assignment' AND a.campaign_id=$1 AND NOT a.is_deleted AND NOT f.is_deleted AND f.data->>'isBillable'='1' AND ($3='agency' OR (b.data->>'companyId')::bigint=$2) ORDER BY f.id,a.id`, campaign, party, kind)
	if e != nil {
		return d, e
	}
	type assigned struct {
		id, flight             int64
		a, f, b                map[string]string
		selected               int
		company, market, media string
	}
	assignments := []assigned{}
	groups := map[string]int{}
	for rows.Next() {
		var x assigned
		var a, f, b []byte
		if e = rows.Scan(&x.id, &a, &x.flight, &f, &b, &x.selected, &x.company, &x.market, &x.media); e != nil {
			break
		}
		x.a = contractValues(a)
		x.f = contractValues(f)
		x.b = contractValues(b)
		if x.selected > 0 {
			assignments = append(assignments, x)
			groups[fmt.Sprintf("%d:%s", x.flight, x.a["billboardId"])]++
		}
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return d, e
	}
	if kind == "vendor" && p.AgencyID > 0 {
		agencyFiles, err := contractCompanyDocuments(ctx, tx, campaign, p.AgencyID)
		if err != nil {
			return d, err
		}
		d.Attachments = append(d.Attachments, agencyFiles...)
	}
	fingerprintInputs := []any{json.RawMessage(original), co, prep, values, d.Attachments}
	for _, x := range assignments {
		fingerprintInputs = append(fingerprintInputs, []any{x.id, x.a, x.f, x.b, x.selected})
	}
	for _, x := range assignments {
		ref := fmt.Sprintf("assignment:%d", x.id)
		line := map[string]string{"reference": ref, "billboardId": x.a["billboardId"], "bpId": strconv.FormatInt(x.id, 10), "unitNumber": x.b["unitNumber"], "description": x.b["locationName"], "dmaShort": x.market, "advertisingType": x.media, "height": x.b["height"], "width": x.b["width"], "quantity": x.a["quantity"], "spots": x.a["vendorSpots"], "numPeriods": x.f["periods"], "startDate": x.f["startDate"], "endDate": x.f["endDate"], "displayZeroMediaCost": x.a["displayZeroMediaCost"], "vendorName": x.company}
		prefix := "vendor"
		if kind == "agency" {
			prefix = ""
			line["spots"] = x.a["clientSpots"]
		}
		rateKey := prefix + "PeriodCost"
		installKey := prefix + "InstallCost"
		prodKey := prefix + "ProductionCost"
		if prefix == "" {
			rateKey = "periodCost"
			installKey = "installCost"
			prodKey = "productionCost"
		}
		rate, install, prod := x.a[rateKey], x.a[installKey], x.a[prodKey]
		if install == "" {
			install = "0"
		}
		if prod == "" {
			prod = "0"
		}
		line["vendorQuote"] = rate
		line["installCost"] = install
		line["productionCost"] = prod
		amount, err := contracts.Cost(rate, x.f["periods"], line["spots"], install, prod, billing)
		issues := []string{}
		if err != nil {
			issues = append(issues, err.Error())
		}
		if x.selected > 1 {
			issues = append(issues, "duplicate selected-media entries change the old query's fees")
		}
		if (billing == 4 || billing == 5) && groups[fmt.Sprintf("%d:%s", x.flight, x.a["billboardId"])] > 1 {
			issues = append(issues, "the old upfront/flat query grouped multiple assignments")
		}
		if periods, er := contracts.Decimal(x.f["periods"]); er != nil || periods.Sign() <= 0 {
			issues = append(issues, "missing or nonpositive flight periods")
		}
		start, se := time.Parse("2006-01-02", x.f["startDate"])
		end, ee := time.Parse("2006-01-02", x.f["endDate"])
		if se != nil || ee != nil || end.Before(start) {
			d.Warnings = append(d.Warnings, ref+": correct the flight dates in Flights before creating an agreement; reviewing an amount cannot approve an invalid schedule.")
		}

		if review, ok := reviews[ref]; ok {
			basis, er := reviewBasis(ctx, tx, campaign, 0, ref)
			if er != nil {
				return d, er
			}
			if review.Value("basisHash") != basis {
				d.Warnings = append(d.Warnings, ref+": the reviewed amount is stale; review the changed source again")
			}
			key := "vendorAmount"
			if kind == "agency" {
				key = "clientAmount"
			}
			if _, er := contracts.Decimal(review.Value(key)); er == nil && review.Value("basisHash") == basis {
				amount = review.Value(key)
				issues = nil
				line["reviewReason"] = review.Value("reason")
				line["reviewId"] = strconv.FormatInt(review.ID, 10)
			}
		}
		line["totalCost"] = amount
		if len(issues) > 0 {
			line["reviewRequired"] = strings.Join(issues, "; ")
			d.Warnings = append(d.Warnings, ref+": "+line["reviewRequired"])
		}
		d.Lines = append(d.Lines, line)
	}
	for _, x := range prep {
		if x.Kind != "line" {
			continue
		}
		ref := fmt.Sprintf("line:%d", x.ID)
		line := map[string]string{}
		for k, v := range x.Values {
			line[k] = v
		}
		for _, x := range []struct{ key, table, to string }{{"marketId", "lu_market", "dmaShort"}, {"typeId", "lu_advertisingtype", "advertisingType"}} {
			if line[x.key] != "" {
				var label string
				err := tx.QueryRowContext(ctx, `SELECT coalesce(data->>'dmaShort',data->>'content','') FROM legacy.records WHERE snapshot_id=$1 AND source_table=$2 AND source_id=$3::bigint`, base, x.table, line[x.key]).Scan(&label)
				if err != nil {
					return d, err
				}
				line[x.to] = label
			}
		}

		line["reference"] = ref
		line["numPeriods"] = x.Value("periods")
		line["spots"] = "1"
		line["installCost"] = "0"
		line["productionCost"] = "0"
		rate := x.Value("periodCost")
		if kind == "agency" {
			rate = x.Value("clientPeriodCost")
		}
		line["vendorQuote"] = rate
		amount, err := contracts.Cost(rate, x.Value("periods"), "1", "0", "0", 1)
		if review, ok := reviews[ref]; ok {
			basis, er := reviewBasis(ctx, tx, campaign, 0, ref)
			if er != nil {
				return d, er
			}
			if review.Value("basisHash") != basis {
				d.Warnings = append(d.Warnings, ref+": the reviewed amount is stale; review the changed source again")
			}
			key := "vendorAmount"
			if kind == "agency" {
				key = "clientAmount"
			}
			amount = review.Value(key)
			_, err = contracts.Decimal(amount)
			line["reviewReason"] = review.Value("reason")
		}
		line["totalCost"] = amount
		if err != nil {
			d.Warnings = append(d.Warnings, ref+": missing or invalid custom-line amount")
		}
		d.Lines = append(d.Lines, line)
	}
	if len(d.Lines) == 0 {
		d.Warnings = append(d.Warnings, "No billable assignments or custom lines are available. Use an explicit cancellation for an existing order.")
	}
	total := "0"
	for _, l := range d.Lines {
		if l["totalCost"] != "" {
			var err error
			total, err = contracts.Sum(total, l["totalCost"])
			if err != nil {
				return d, err
			}
		}
	}
	values["totalCost"] = total
	fingerprintValues := map[string]string{}
	for k, v := range values {
		if k != "versionNumber" && k != "contractDate" {
			fingerprintValues[k] = v
		}
	}
	fingerprintInputs[3] = fingerprintValues
	inputJSON := contractJSON(fingerprintInputs)
	sum := sha256.Sum256([]byte(inputJSON))
	values["inputHash"] = hex.EncodeToString(sum[:])
	data := map[string]any{}
	for k, v := range values {
		data[k] = v
	}
	data["nativeLines"] = d.Lines
	data["nativeNotes"] = d.Notes
	data["nativeAttachments"] = d.Attachments
	data["warnings"] = d.Warnings
	d.Data = json.RawMessage(contractJSON(data))
	return d, nil
}

func contractStatusBasis(p models.Campaign) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%d:%d", p.ID, p.StageID, p.JobStageID, p.RowStatus)))
	return hex.EncodeToString(sum[:])
}

// Source company files are distinct from numerically matching campaign/board
// owners. Include exactly the agency's active, explicitly included documents.
func contractCompanyDocuments(ctx context.Context, tx *sql.Tx, campaign, agency int64) ([]models.ContractRecord, error) {
	out := []models.ContractRecord{}
	rows, e := tx.QueryContext(ctx, `SELECT d.id,d.revision,d.data,f.id,f.storage_key,f.name,f.mime,f.digest FROM documents.records d JOIN documents.files f ON f.id=d.current_file WHERE NOT d.is_deleted AND d.data->>'includeInProposal'='1' AND EXISTS(SELECT 1 FROM documents.links l WHERE l.document_id=d.id AND l.owner_type=1 AND l.owner_id=$1 AND NOT l.is_deleted) ORDER BY coalesce(nullif(d.data->>'documentLocation','')::bigint,0),d.id`, agency)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var id, revision, file int64
		var raw []byte
		var key, name, mime, digest string
		if e = rows.Scan(&id, &revision, &raw, &file, &key, &name, &mime, &digest); e != nil {
			return out, e
		}
		v := contractValues(raw)
		out = append(out, models.ContractRecord{Kind: "attachment", ID: id, CampaignID: campaign, Revision: revision, Values: map[string]string{"docName": v["title"], "document": key, "originalFileName": name, "mime": mime, "sourceDocumentId": strconv.FormatInt(id, 10), "sourceDocumentRevision": strconv.FormatInt(revision, 10), "sourceFileId": strconv.FormatInt(file, 10), "sourceDigest": digest, "sourceOwner": "company"}})
	}
	return out, rows.Err()
}
