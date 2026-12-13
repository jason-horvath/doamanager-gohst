package migration_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/contracts"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
)

// A document-port double isolates database workflow checks; the browser harness
// below uses the real renderer/private files and checks actual PDF byte retention.
type contractFixtureAsset struct{ *bytes.Reader }

func (contractFixtureAsset) Close() error { return nil }

type contractFixtureFiles struct{}

func (contractFixtureFiles) Put(context.Context, string, io.Reader) (models.FlightAsset, error) {
	return models.FlightAsset{}, errors.New("not used by workflow fixture")
}
func (contractFixtureFiles) Open(ctx context.Context, key string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	if !strings.HasPrefix(key, "fixture/") {
		return nil, services.ActivityAssetInfo{}, os.ErrNotExist
	}
	return contractFixtureAsset{bytes.NewReader([]byte("fixture generated PDF bytes"))}, services.ActivityAssetInfo{MIME: "application/pdf"}, nil
}
func TestRealCampaignContracts(t *testing.T) {
	if os.Getenv("DOA_ALLOW_CONTRACT_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_contracts.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	ctx := context.Background()
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("refusing non-disposable database", e)
	}
	campaign, _ := strconv.ParseInt(os.Getenv("DOA_CONTRACTS_CAMPAIGN"), 10, 64)
	a := models.StaffProfile{Role: "admin", FirstName: "Contracts", LastName: "Verification"}
	if e = db.QueryRow(`SELECT id,auth_version FROM users WHERE email='contracts-verification@example.invalid'`).Scan(&a.ID, &a.AuthVersion); e != nil {
		t.Fatal(e)
	}
	svc := services.NewContractService(postgres.NewContracts(db)).WithFiles(contractFixtureFiles{})
	counts := map[string]int64{}
	decoded, bad, recovered, withoutSnapshot := 0, 0, 0, 0
	mappings := map[string]string{"insertion_order": "vendor", "agency_contract": "agency", "insertion_order_custom_line_items": "line", "insertionOrderNotes": "note", "insertionOrderDocuments": "attachment", "vendor_billing_profile": "profile", "proposal_vendor_billing_profile": "selection", "insertion_order_approval": "approval", "mbox_export": "mbox"}
	for table, kind := range mappings {
		var n, c, diff int64
		if e = db.QueryRow(`SELECT count(*) FROM contracts.source WHERE snapshot_id=(SELECT snapshot_id FROM contracts.import) AND source_table=$1`, table).Scan(&n); e != nil {
			t.Fatal(e)
		}
		if e = db.QueryRow(`SELECT count(*) FROM contracts.records WHERE kind=$1 AND legacy_id IS NOT NULL`, kind).Scan(&c); e != nil {
			t.Fatal(e)
		}
		if e = db.QueryRow(`SELECT count(*) FROM contracts.source s LEFT JOIN contracts.records r ON r.legacy_id=s.source_id AND r.kind=$1 WHERE s.snapshot_id=(SELECT snapshot_id FROM contracts.import) AND s.source_table=$2 AND (r.id IS NULL OR r.data IS DISTINCT FROM s.data OR r.original_source_bytes IS DISTINCT FROM s.raw_columns OR r.deleted_at IS NOT NULL OR r.is_deleted IS DISTINCT FROM CASE WHEN s.data ? 'rowStatus' THEN coalesce(s.data->>'rowStatus','0')<>'1' ELSE false END)`, kind, table).Scan(&diff); e != nil || diff != 0 || n != c {
			t.Fatalf("%s lost facts: %d/%d diff %d: %v", table, n, c, diff, e)
		}
		counts[table] = n
	}
	rows, e := db.Query(`SELECT data->>'serialItems',original_source_bytes->>'serialItems',original_source_encodings->>'serialItems' FROM contracts.records WHERE kind='vendor' AND legacy_id IS NOT NULL ORDER BY id`)
	if e != nil {
		t.Fatal(e)
	}
	for rows.Next() {
		var raw, original, charset sql.NullString
		if e = rows.Scan(&raw, &original, &charset); e != nil {
			t.Fatal(e)
		}
		if raw.String == "" {
			withoutSnapshot++
		}
		if _, used, e := contracts.SourceRows(raw.String, original.String, charset.String); e != nil {
			bad++
		} else {
			decoded++
			if used {
				recovered++
			}
		}
	}
	rows.Close()
	raw, e := os.ReadFile(os.Getenv("DOA_CONTRACT_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	var expected []struct {
		Assignment int64  `json:"assignment_id"`
		Vendor     int64  `json:"vendor_id"`
		Amount     string `json:"amount"`
		Client     string `json:"client_amount"`
	}
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	checked := 0
	var first models.ContractRecord
	var party int64
	for _, x := range expected {
		p, err := svc.Preview(ctx, a, campaign, x.Vendor, "vendor")
		if err != nil {
			t.Fatal("preview", err)
		}
		if len(p.Warnings) > 0 {
			t.Fatal("real source blocked", p.Warnings)
		}
		found := false
		for _, l := range p.Lines {
			if l["bpId"] == strconv.FormatInt(x.Assignment, 10) {
				want, _ := contracts.Decimal(x.Amount)
				got, err := contracts.Decimal(l["totalCost"])
				if err != nil || want.Cmp(got) != 0 {
					t.Fatalf("original PHP query differs assignment %d got %s want %s", x.Assignment, l["totalCost"], x.Amount)
				}
				found = true
				checked++
			}
		}
		if !found {
			t.Fatal("missing source line", x.Assignment)
		}
		first = p
		party = x.Vendor
	}
	key := 0
	change := func(kind string, id int64, action string, c models.ContractChange) models.ContractRecord {
		t.Helper()
		key++
		if action == "create" || action == "draft" {
			c.RequestKey = fmt.Sprintf("contracts-unique-request-%08d", key)
		}
		if c.PartyID == 0 {
			c.PartyID = party
		}

		if action == "issue" {
			_, err := svc.SaveArtifact(ctx, a, campaign, kind, id, c.Revision, "both", models.FlightAsset{Name: "workflow fixture.pdf", MIME: "application/pdf", StorageKey: fmt.Sprintf("fixture/%s/%d/%d", kind, id, c.Revision), Digest: strings.Repeat("f", 64), Size: 27})
			if err != nil {
				t.Fatal("fixture document proof", err)
			}
		}
		v, err := svc.Change(ctx, a, campaign, kind, id, action, c)
		if err != nil {
			t.Fatalf("%s %s: %v", kind, action, err)
		}
		return v
	}
	profile := change("profile", 0, "create", models.ContractChange{Fields: map[string]string{"label": "Alternate remittance", "billingCompanyName": "Billing snapshot company", "address1": "123 Original Lane", "address2": "", "city": "Test City", "state": "NJ", "zip": "07000", "email": "billing@example.invalid", "phone": "555-0100"}})
	selectionList, err := svc.List(ctx, a, campaign, party, "current", "", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	var selectedID int64
	for _, v := range selectionList.Records {
		if v.Kind == "selection" && v.ID > selectedID {
			selectedID = v.ID
		}
	}
	change("selection", 0, "select", models.ContractChange{ExpectedSelectionID: selectedID, Fields: map[string]string{"profileId": strconv.FormatInt(profile.ID, 10)}})
	custom := change("line", 0, "create", models.ContractChange{Fields: map[string]string{"marketId": "1", "typeId": "1", "unitNumber": "CREDIT-1", "description": "Reviewed credit", "size": "10 x 20", "quantity": "7", "startDate": "2027-01-01", "endDate": "2027-01-28", "periods": "1.5", "periodCost": "-25.55", "clientPeriodCost": "-15.25"}})
	note := change("note", 0, "create", models.ContractChange{Fields: map[string]string{"title": "Posting instruction", "note": "<p>Use approved artwork.</p><script>alert(1)</script>", "noteType": "1"}})
	if strings.Contains(note.Value("note"), "script") {
		t.Fatal("unsafe note")
	}
	prepared, e := svc.Preview(ctx, a, campaign, party, "vendor")
	if e != nil || len(prepared.Warnings) > 0 || prepared.Value("vendorAddress1") != "123 Original Lane" {
		t.Fatal("preparation snapshot", prepared.Warnings, e)
	}
	diff, e := contracts.Sum(prepared.Value("totalCost"), "38.325")
	n, _ := contracts.Decimal(diff)
	old, _ := contracts.Decimal(first.Value("totalCost"))
	if e != nil || n.Cmp(old) != 0 {
		t.Fatal("quantity multiplied or credit lost", diff, first.Value("totalCost"), e)
	}
	draft := change("vendor", 0, "draft", models.ContractChange{Fingerprint: prepared.Value("inputHash")})
	snapshot := string(draft.Data)
	if _, e = svc.Change(ctx, a, campaign, "vendor", draft.ID, "issue", models.ContractChange{Revision: draft.Revision, PartyID: party, Initials: "CV"}); e == nil {
		t.Fatal("implicit signature accepted")
	}
	issued := change("vendor", draft.ID, "issue", models.ContractChange{Revision: draft.Revision, Initials: "CV", Consent: true})
	if issued.Phase != "issued" || string(issued.Data) != snapshot {
		t.Fatal("issued facts changed")
	}
	if _, e = svc.Change(ctx, a, campaign, "vendor", draft.ID, "cancel", models.ContractChange{Revision: draft.Revision, PartyID: party, Reason: "stale"}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale version accepted", e)
	}
	// Editing preparation creates no change to the issued agreement.
	note = change("note", note.ID, "update", models.ContractChange{Revision: note.Revision, Fields: map[string]string{"title": "Posting instruction", "note": "Changed after issuing", "noteType": "1"}})
	detail, e := svc.Detail(ctx, a, campaign, "vendor", issued.ID, false)
	if e != nil || string(detail.Detail.Data) != snapshot || detail.Detail.Notes[0]["note"] == "Changed after issuing" {
		t.Fatal("historical facts were rewritten", e)
	}
	if _, e = db.Exec(`UPDATE contracts.records SET data=data||'{"totalCost":"0"}' WHERE kind='vendor' AND id=$1`, issued.ID); e == nil {
		t.Fatal("database accepted a snapshot rewrite")
	}
	if _, e = svc.List(ctx, models.StaffProfile{Role: "vendor"}, campaign, party, "current", "", 1, false); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor reached staff pricing", e)
	}
	if _, e = svc.Detail(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 0, "vendor", issued.ID, true); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("unrelated membership reached agreement", e)
	}
	// Membership grants exactly this party; signature evidence is append-only.
	var contact int64
	if e = db.QueryRow(`SELECT id FROM crm.contacts WHERE company_id=$1 AND business_status=1 AND NOT is_deleted ORDER BY id LIMIT 1`, party).Scan(&contact); e != nil {
		t.Fatal("source vendor needs active contact", e)
	}
	vendor := models.StaffProfile{Role: "vendor", FirstName: "Vendor", LastName: "Signer"}
	if e = db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) SELECT 'Vendor','Signer','contract-vendor@example.invalid','test-no-login',id FROM roles WHERE name='vendor' RETURNING id,auth_version`).Scan(&vendor.ID, &vendor.AuthVersion); e != nil {
		t.Fatal(e)
	}
	var membership int64
	if e = db.QueryRow(`INSERT INTO portal.memberships(company_id,account_id,login_email,state,created_by) VALUES($1,$2,'contract-vendor@example.invalid','active',$3) RETURNING id`, party, vendor.ID, a.ID).Scan(&membership); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO portal.membership_contacts VALUES($1,$2,$3)`, membership, party, contact); e != nil {
		t.Fatal(e)
	}
	visible, e := svc.Detail(ctx, vendor, 0, "vendor", issued.ID, true)
	if e != nil {
		t.Fatal("authorized vendor view", e)
	}
	if visible.Campaign.Budget != "" || visible.Detail.Value("serialItems") != "" {
		t.Fatal("vendor received internal data")
	}
	signed, e := svc.Change(ctx, vendor, campaign, "vendor", issued.ID, "vendor-sign", models.ContractChange{Revision: issued.Revision, PartyID: party, Initials: "VS", Consent: true, TermsConsent: true})
	if e != nil || signed.Phase != "executed" {
		t.Fatal("vendor signature", e)
	}
	withdrawnPreview, err := svc.Preview(ctx, a, campaign, party, "vendor")
	if err != nil {
		t.Fatal(err)
	}
	withdrawn := change("vendor", 0, "draft", models.ContractChange{Fingerprint: withdrawnPreview.Value("inputHash")})
	withdrawn = change("vendor", withdrawn.ID, "withdraw", models.ContractChange{Revision: withdrawn.Revision, Reason: "Draft was never issued"})
	if _, err = svc.Detail(ctx, vendor, 0, "vendor", withdrawn.ID, true); !errors.Is(err, services.ErrNotFound) {
		t.Fatal("withdrawn draft exposed to vendor", err)
	}

	if _, e = db.Exec(`UPDATE portal.memberships SET state='revoked' WHERE id=$1`, membership); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Detail(ctx, vendor, 0, "vendor", issued.ID, true); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked vendor retained access", e)
	}
	// A second draft must notice a later preparation edit before signature.
	prepared, e = svc.Preview(ctx, a, campaign, party, "vendor")
	if e != nil {
		t.Fatal(e)
	}
	stale := change("vendor", 0, "draft", models.ContractChange{Fingerprint: prepared.Value("inputHash")})
	custom = change("line", custom.ID, "delete", models.ContractChange{Revision: custom.Revision})
	if _, e = svc.Change(ctx, a, campaign, "vendor", stale.ID, "issue", models.ContractChange{Revision: stale.Revision, PartyID: party, Initials: "CV", Consent: true}); e == nil {
		t.Fatal("stale preparation issued")
	}
	change("vendor", stale.ID, "withdraw", models.ContractChange{Revision: stale.Revision, Reason: "Source changed"})
	custom = change("line", custom.ID, "restore", models.ContractChange{Revision: custom.Revision})
	prepared, e = svc.Preview(ctx, a, campaign, party, "vendor")
	if e != nil {
		t.Fatal(e)
	}
	next := change("vendor", 0, "draft", models.ContractChange{Fingerprint: prepared.Value("inputHash")})
	next = change("vendor", next.ID, "issue", models.ContractChange{Revision: next.Revision, Initials: "CV", Consent: true})
	detail, e = svc.Detail(ctx, a, campaign, "vendor", issued.ID, false)
	if e != nil || detail.Detail.Phase != "superseded" {
		t.Fatal("old version not archived", e)
	}
	next = change("vendor", next.ID, "cancel", models.ContractChange{Revision: next.Revision, Reason: "Customer cancellation notice received"})
	if next.Phase != "draft" || next.Value("isCancelation") != "1" || next.Value("totalCost") != "0" {
		t.Fatal("cancellation agreement not prepared")
	}
	prior, err := svc.Detail(ctx, a, campaign, "vendor", next.Int("cancellationOf"), false)
	if err != nil || prior.Detail.Phase != "cancelled" || prior.Detail.Value("totalCost") != next.Value("originalTotalCost") {
		t.Fatal("cancellation rewrote old charges", err)
	}
	next = change("vendor", next.ID, "issue", models.ContractChange{Revision: next.Revision, Initials: "CV", Consent: true})
	if next.Phase != "issued" || next.Value("totalCost") != "0" {
		t.Fatal("cancellation agreement not issued")
	}
	// Client/agency agreements use the client-side amounts and real external
	// signature evidence; no client login or impersonated client signature exists.
	campaignList, err := svc.List(ctx, a, campaign, 0, "current", "", 1, false)
	if err != nil {
		t.Fatal(err)
	}
	client := campaignList.Campaign.ClientID
	agency, err := svc.Preview(ctx, a, campaign, client, "agency")
	if err != nil || len(agency.Warnings) > 0 || !strings.Contains(agency.Value("termsAndConditions"), "Relationship of Parties") {
		t.Fatal("agency preparation", agency.Warnings, err)
	}
	agencyDraft := change("agency", 0, "draft", models.ContractChange{PartyID: client, Fingerprint: agency.Value("inputHash")})
	agencyDraft = change("agency", agencyDraft.ID, "issue", models.ContractChange{Revision: agencyDraft.Revision, PartyID: client, Initials: "CV", Consent: true})
	proof, err := svc.AddAsset(ctx, a, campaign, models.FlightAsset{Name: "signed-evidence.pdf", MIME: "application/pdf", StorageKey: "native/" + strings.Repeat("b", 64), Digest: strings.Repeat("b", 64), Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	agencyDraft = change("agency", agencyDraft.ID, "external-sign", models.ContractChange{Revision: agencyDraft.Revision, PartyID: client, Reason: "Jane Client signed externally on 2026-12-08; uploaded signed proof", Fields: map[string]string{"assetId": strconv.FormatInt(proof.ID, 10)}})
	if agencyDraft.Phase != "executed" {
		t.Fatal("external signature missing")
	}
	if _, err = svc.Detail(ctx, vendor, 0, "agency", agencyDraft.ID, true); !errors.Is(err, services.ErrForbidden) {
		t.Fatal("agency contract exposed to vendor", err)
	}

	report := map[string]any{"source_counts": counts, "field_differences": 0, "deletion_differences": 0, "decoded_insertion_orders": decoded, "retained_undecodable_insertion_orders": bad, "recovered_using_original_bytes": recovered, "without_line_snapshots": withoutSnapshot, "original_php_financial_lines_compared": checked, "campaign": campaign, "party": party, "tested": "preparation, exact credits, immutable drafts, explicit signature, stale edits, revisions, cancellation, private access, source facts"}
	out, _ := json.MarshalIndent(report, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_CONTRACT_EVIDENCE_FILE"), out, 0600); e != nil {
		t.Fatal(e)
	}
}
