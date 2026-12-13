package migration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/migration"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"gohst/app/storage"
	"gohst/internal/utils"
	"io"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestRealCampaignDocuments(t *testing.T) {
	if os.Getenv("DOA_ALLOW_DOCUMENT_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_documents.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var dbname string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&dbname); e != nil || !strings.HasPrefix(dbname, "doamanager_slice_test_") {
		t.Fatal("disposable database only", e)
	}
	ctx := context.Background()
	report, e := migration.VerifyDocuments(ctx, db)
	if e != nil || report.FieldDifferences != 0 || report.DeletionDifferences != 0 {
		t.Fatalf("source facts lost: %+v %v", report, e)
	}
	legacy, e := storage.NewActivityLocal(os.Getenv("ACTIVITY_ASSET_ROOT"))
	if e != nil {
		t.Fatal(e)
	}
	defer legacy.Close()
	private, e := storage.NewFlightLocal(os.Getenv("CONTRACT_ASSET_ROOT"), legacy)
	if e != nil {
		t.Fatal(e)
	}
	defer private.Close()
	files := &storage.DocumentLocal{FlightLocal: private}
	svc := services.NewDocumentService(postgres.NewDocuments(db), files)
	actor := models.StaffProfile{Role: "admin", FirstName: "Documents", LastName: "Verification"}
	if e = db.QueryRow(`SELECT id,auth_version FROM users WHERE email='documents-verification@example.invalid'`).Scan(&actor.ID, &actor.AuthVersion); e != nil {
		t.Fatal(e)
	}
	var expected map[string]map[string][]int64
	raw, e := os.ReadFile(os.Getenv("DOA_DOCUMENT_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(raw, &expected); e != nil {
		t.Fatal(e)
	}
	for camp, sets := range expected {
		id, _ := strconv.ParseInt(camp, 10, 64)
		var ids []int64
		for page := 1; ; page++ {
			d, e := svc.List(ctx, actor, id, 0, models.DocumentFilter{Scope: "campaign", Page: page, PageSize: 25, Sort: "oldest"})
			if e != nil {
				t.Fatal(e)
			}
			for _, v := range d.Items {
				ids = append(ids, v.ID)
			}
			if len(d.Items) < 25 {
				break
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		if !reflect.DeepEqual(ids, sets["campaign"]) {
			t.Fatalf("PHP campaign predicate mismatch %s: %v/%v", camp, ids, sets["campaign"])
		}
		included, e := svc.Included(ctx, actor, id)
		if e != nil {
			t.Fatal(e)
		}
		got := []int64{}
		for _, v := range included {
			got = append(got, v.ID)
		}
		sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
		if !reflect.DeepEqual(got, sets["included"]) {
			t.Fatalf("PHP inclusion mismatch %s", camp)
		}
	}
	campaign := int64(29624)
	counter := 0
	key := func() string { counter++; return "document-verification-key-" + strconv.Itoa(counter) + "-0123456789" }
	create := func(title string, payload string) models.CampaignDocument {
		t.Helper()
		d, e := svc.Change(ctx, actor, campaign, 0, 0, "create", models.DocumentChange{Title: title, TypeID: 4, RequestKey: key()}, "original.pdf", strings.NewReader(payload))
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	firstBytes := "%PDF-1.4\nOriginal document evidence\n%%EOF\n"
	secondBytes := "%PDF-1.4\nReplacement evidence retained separately\n%%EOF\n"
	d := create("Detailed workflow original", firstBytes)
	originalFile := d.File.ID
	originalDate := d.Value("datetime")
	// Metadata-only edits preserve the exact file, author and original date.
	c := models.DocumentChange{Revision: d.Revision, RequestKey: key(), Title: "Detailed workflow updated", TypeID: 10, Include: true, Position: 3}
	d, e = svc.Change(ctx, actor, campaign, 0, d.ID, "update", c, "", nil)
	if e != nil || d.File.ID != originalFile || d.Value("datetime") != originalDate {
		t.Fatal("metadata edit changed original file/date", e)
	}
	revision := d.Revision
	c.Revision = revision
	c.RequestKey = key()
	unchanged, e := svc.Change(ctx, actor, campaign, 0, d.ID, "update", c, "", nil)
	if e != nil || unchanged.Revision != revision {
		t.Fatal("no-op created revision", e)
	}
	if _, e = svc.Change(ctx, actor, campaign, 0, d.ID, "update", models.DocumentChange{Revision: 1, RequestKey: key(), Title: "Stale", TypeID: 10}, "", nil); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale edit accepted", e)
	}
	// Cross-owner metadata needs explicit consent; removal must keep independent
	// source deletion, another campaign, and email history unchanged.
	if _, e = db.Exec(`INSERT INTO documents.links(document_id,owner_type,owner_id,is_deleted,source_table,legacy_id) VALUES($1,2,50,false,NULL,NULL),($1,4,77,false,'documentlookup',-77001),($1,2,29624,true,NULL,NULL)`, d.ID); e != nil {
		t.Fatal(e)
	}
	c.Revision = d.Revision
	c.RequestKey = key()
	if _, e = svc.Change(ctx, actor, campaign, 0, d.ID, "update", c, "second.pdf", strings.NewReader(secondBytes)); e == nil {
		t.Fatal("shared overwrite without consent")
	}
	c.SharedConsent = true
	c.RequestKey = key()
	d, e = svc.Change(ctx, actor, campaign, 0, d.ID, "update", c, "second.pdf", strings.NewReader(secondBytes))
	if e != nil || d.File.ID == originalFile {
		t.Fatal("replacement not versioned", e)
	}
	read := func(camp, doc, version int64) string {
		t.Helper()
		_, f, _, e := svc.File(ctx, actor, camp, 0, doc, version)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		b, e := io.ReadAll(f)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	if read(campaign, d.ID, originalFile) != firstBytes || read(campaign, d.ID, 0) != secondBytes {
		t.Fatal("file versions changed")
	}
	if _, _, _, e = svc.File(ctx, actor, 29631, 0, d.ID, 0); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-campaign download", e)
	}
	for _, action := range []string{"remove", "restore"} {
		d, e = svc.Change(ctx, actor, campaign, 0, d.ID, action, models.DocumentChange{Revision: d.Revision, RequestKey: key()}, "", nil)
		if e != nil {
			t.Fatal(e)
		}
		other, e := svc.Detail(ctx, actor, 50, 0, d.ID, 1)
		if e != nil || other.Detail.LinkDeleted {
			t.Fatal("another campaign changed", e)
		}
	}
	var sourceDeleted int
	if e = db.QueryRow(`SELECT count(*) FROM documents.links WHERE document_id=$1 AND owner_type=2 AND owner_id=$2 AND is_deleted`, d.ID, campaign).Scan(&sourceDeleted); e != nil || sourceDeleted != 1 {
		t.Fatal("independent deletion lost", e, sourceDeleted)
	}
	// One optimistic revision admits exactly one writer.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		change := c
		change.Revision = d.Revision
		change.RequestKey = key()
		change.Title = "Concurrent " + strconv.Itoa(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := svc.Change(ctx, actor, campaign, 0, d.ID, "update", change, "", nil)
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else if errors.Is(e, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(e)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("concurrent edits not serialized")
	}
	details, e := svc.Detail(ctx, actor, campaign, 0, d.ID, 1)
	if e != nil {
		t.Fatal(e)
	}
	d = details.Detail
	// Snapshot a real stored file into Contracts. Replacement must not mutate it.
	d, e = svc.Change(ctx, actor, campaign, 0, d.ID, "attach-contract", models.DocumentChange{Revision: d.Revision, RequestKey: key()}, "", nil)
	if e != nil {
		t.Fatal(e)
	}
	var atID int64
	var capturedKey string
	if e = db.QueryRow(`SELECT r.id,a.storage_key FROM contracts.records r JOIN contracts.assets a ON a.id=(r.data->>'assetId')::bigint WHERE r.kind='attachment' AND r.data->>'sourceDocumentId'=$1 ORDER BY r.id DESC LIMIT 1`, strconv.FormatInt(d.ID, 10)).Scan(&atID, &capturedKey); e != nil {
		t.Fatal(e)
	}
	c.Revision = d.Revision
	c.RequestKey = key()
	d, e = svc.Change(ctx, actor, campaign, 0, d.ID, "update", c, "third.pdf", strings.NewReader(firstBytes))
	if e != nil {
		t.Fatal(e)
	}
	f, _, e := files.Open(ctx, capturedKey)
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(f)
	f.Close()
	if e != nil || string(b) != secondBytes {
		t.Fatal("contract copy mutated", e)
	}
	// Included file package is ordered, carries a manifest and retains all bytes.
	zipBytes, e := svc.Package(ctx, actor, campaign)
	if e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if e != nil || len(z.File) != 2 {
		t.Fatal("package contents", e)
	}
	if _, e = db.Exec(`INSERT INTO documents.links(document_id,owner_type,owner_id) VALUES((SELECT id FROM documents.records WHERE legacy_id=518033),2,29624) ON CONFLICT DO NOTHING`); e != nil {
		t.Fatal(e)
	}
	for _, entry := range z.File {
		if entry.Name == "manifest.json" {
			f, e := entry.Open()
			if e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(f)
			f.Close()
			if e != nil {
				t.Fatal(e)
			}
			for _, internal := range []string{"userId", "companyId", "native/", "gType", "storage_key", "includeInProposal"} {
				if bytes.Contains(b, []byte(internal)) {
					t.Fatal("package exposed internal fields", internal)
				}
			}
			if !bytes.Contains(b, []byte("sha256")) {
				t.Fatal("package missing file checksum")
			}
		}
	}
	// Idempotent creation rejects changed payloads for the same request key.
	idem := models.DocumentChange{Title: "Idempotent", RequestKey: key()}
	x, e := svc.Change(ctx, actor, campaign, 0, 0, "create", idem, "same.txt", strings.NewReader("plain evidence"))
	if e != nil {
		t.Fatal(e)
	}
	x2, e := svc.Change(ctx, actor, campaign, 0, 0, "create", idem, "same.txt", strings.NewReader("plain evidence"))
	if e != nil || x.ID != x2.ID {
		t.Fatal("duplicate create", e)
	}
	idem.Title = "Changed"
	if _, e = svc.Change(ctx, actor, campaign, 0, 0, "create", idem, "same.txt", strings.NewReader("plain evidence")); !errors.Is(e, services.ErrConflict) {
		t.Fatal("idempotency collision", e)
	}
	// Multi-file creation is one transaction, including links/audit/receipts.
	batchKey := key()
	batch := []services.DocumentUpload{{Name: "first.txt", Title: "First titled upload", Body: strings.NewReader("First body")}, {Name: "second.csv", Title: "Second titled upload", Body: strings.NewReader("Unit,Rate\nA1,12.50\n")}}
	added, e := svc.UploadBatch(ctx, actor, campaign, 0, models.DocumentChange{RequestKey: batchKey}, batch)
	if e != nil || len(added) != 2 {
		t.Fatal("batch upload", e)
	}
	batch[0].Body = strings.NewReader("First body")
	batch[1].Body = strings.NewReader("Unit,Rate\nA1,12.50\n")
	again, e := svc.UploadBatch(ctx, actor, campaign, 0, models.DocumentChange{RequestKey: batchKey}, batch)
	if e != nil || again[0].ID != added[0].ID || again[1].ID != added[1].ID {
		t.Fatal("batch replay", e)
	}
	var beforeBatch int64
	if e = db.QueryRow(`SELECT count(*) FROM documents.records`).Scan(&beforeBatch); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`ALTER TABLE documents.records ADD CONSTRAINT fixture_document_rejection CHECK(data->>'title'<>'Fail second upload') NOT VALID`); e != nil {
		t.Fatal(e)
	}
	_, batchError := svc.UploadBatch(ctx, actor, campaign, 0, models.DocumentChange{RequestKey: key()}, []services.DocumentUpload{{Name: "one.txt", Title: "Must roll back", Body: strings.NewReader("First body")}, {Name: "two.txt", Title: "Fail second upload", Body: strings.NewReader("Second body")}})
	if _, e = db.Exec(`ALTER TABLE documents.records DROP CONSTRAINT fixture_document_rejection`); e != nil {
		t.Fatal(e)
	}
	var afterBatch int64
	if e = db.QueryRow(`SELECT count(*) FROM documents.records`).Scan(&afterBatch); e != nil || batchError == nil || beforeBatch != afterBatch {
		t.Fatal("batch partially committed", batchError, e)
	}
	// Use an actual active vendor/contact, with an explicit published request.
	var party, contact int64
	if e = db.QueryRow(`SELECT c.id,ct.id FROM crm.companies c JOIN crm.contacts ct ON ct.company_id=c.id WHERE c.type_id=3 AND c.business_status=1 AND NOT c.is_deleted AND ct.business_status=1 AND NOT ct.is_deleted AND ct.email<>'' ORDER BY c.id,ct.id LIMIT 1`).Scan(&party, &contact); e != nil {
		t.Fatal(e)
	}
	vendor := models.StaffProfile{Role: "vendor", FirstName: "Document", LastName: "Vendor"}
	hash, e := utils.HashPassword(os.Getenv("DOA_BROWSER_VENDOR_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) SELECT 'Document','Vendor','documents-vendor@example.invalid',$1,id FROM roles WHERE name='vendor' RETURNING id,auth_version`, string(hash)).Scan(&vendor.ID, &vendor.AuthVersion); e != nil {
		t.Fatal(e)
	}
	var membership int64
	if e = db.QueryRow(`INSERT INTO portal.memberships(company_id,account_id,login_email,state,created_by) VALUES($1,$2,'documents-vendor@example.invalid','active',$3) RETURNING id`, party, vendor.ID, actor.ID).Scan(&membership); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO portal.membership_contacts VALUES($1,$2,$3)`, membership, party, contact); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.List(ctx, vendor, campaign, party, models.DocumentFilter{}); e == nil {
		t.Fatal("unpublished campaign exposed")
	}
	var request int64
	if e = db.QueryRow(`INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,native,created_by) VALUES($1,$2,(SELECT snapshot_id FROM legacy.current_snapshot),'open',true,$3) ON CONFLICT(campaign_id,company_id) DO UPDATE SET native=true,state='open' RETURNING id`, campaign, party, actor.ID).Scan(&request); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO rfp.request_recipients(request_id,company_id,contact_id,email,name) SELECT $1,$2,id,email,first_name||' '||last_name FROM crm.contacts WHERE id=$3 ON CONFLICT DO NOTHING`, request, party, contact); e != nil {
		t.Fatal(e)
	}
	visible, e := svc.List(ctx, vendor, campaign, party, models.DocumentFilter{})
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range visible.Items {
		if v.Data != nil || v.Value("document") != "" || v.Author != "" {
			t.Fatal("internal fields exposed")
		}
	}
	uploaded, e := svc.Change(ctx, vendor, campaign, party, 0, "create", models.DocumentChange{Title: "Vendor supporting proof", Include: true, TypeID: 10, CompanyID: 999, RequestKey: key()}, "support.txt", strings.NewReader("Vendor supporting file"))
	if e != nil {
		t.Fatal(e)
	}
	// Historical unresolved settings can be retained during a metadata-only
	// edit, but cannot be introduced as a new association.
	unresolved := create("Unresolved source-style settings", firstBytes)
	if _, e = db.Exec(`UPDATE documents.records SET data=data||'{"documentTypeId":999999,"companyId":999999999}'::jsonb WHERE id=$1`, unresolved.ID); e != nil {
		t.Fatal(e)
	}
	unresolved, e = svc.Change(ctx, actor, campaign, 0, unresolved.ID, "update", models.DocumentChange{Revision: unresolved.Revision, RequestKey: key(), Title: "Retain unresolved original settings", TypeID: 999999, CompanyID: 999999999}, "", nil)
	if e != nil {
		t.Fatal("unchanged unresolved settings blocked edit", e)
	}
	// Staff can reuse vendor evidence without changing its original link.
	promoted, e := svc.Change(ctx, actor, campaign, 0, uploaded.ID, "link-campaign", models.DocumentChange{Revision: uploaded.Revision, RequestKey: key()}, "", nil)
	if e != nil || promoted.Supporting {
		t.Fatal("vendor evidence promotion failed", e)
	}
	promoted, e = svc.Change(ctx, actor, campaign, 0, uploaded.ID, "remove", models.DocumentChange{Revision: promoted.Revision, RequestKey: key()}, "", nil)
	if e != nil || !promoted.CampaignLinkDeleted || !promoted.Supporting || !promoted.HasCampaignLink {
		t.Fatal("independent vendor/campaign link state lost", e, promoted)
	}
	if _, _, _, e = svc.File(ctx, vendor, campaign, party, uploaded.ID, 0); e != nil {
		t.Fatal("removing campaign link erased vendor provenance", e)
	}
	missingSvc := services.NewDocumentService(postgres.NewDocuments(db), documentDeniedFile{DocumentFiles: files, key: d.File.StorageKey})
	if payload, e := missingSvc.Package(ctx, actor, campaign); e == nil || len(payload) != 0 {
		t.Fatal("unavailable inclusion yielded incomplete ZIP")
	}
	if _, _, _, e = svc.File(ctx, vendor, campaign, party+1, uploaded.ID, 0); e == nil {
		t.Fatal("other company reached upload")
	}
	if _, e = svc.Detail(ctx, vendor, campaign, party, x.ID, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("internal file leaked", e)
	}
	if _, _, _, e = svc.File(ctx, vendor, campaign, party, d.ID, originalFile); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("prior shared version leaked", e)
	}
	if _, e = db.Exec(`UPDATE rfp.requests SET state='declined' WHERE id=$1`, request); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Change(ctx, vendor, campaign, party, 0, "create", models.DocumentChange{Title: "Closed upload", RequestKey: key()}, "closed.txt", strings.NewReader("not allowed")); e == nil {
		t.Fatal("declined upload accepted")
	}
	if _, e = db.Exec(`UPDATE rfp.requests SET state='open' WHERE id=$1`, request); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE portal.memberships SET state='revoked' WHERE id=$1`, membership); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = svc.File(ctx, vendor, campaign, party, uploaded.ID, 0); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("revoked membership reached bytes", e)
	}
	if _, e = db.Exec(`UPDATE portal.memberships SET state='active' WHERE id=$1`, membership); e != nil {
		t.Fatal(e)
	}
	// Agency documents must have a company owner. A matching numeric
	// campaign/board ID is never treated as an agency attachment.
	var agency int64
	if e = db.QueryRow(`SELECT agency_id FROM readmodel.campaigns WHERE snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND id=$1`, campaign).Scan(&agency); e != nil {
		t.Fatal(e)
	}
	agencyDoc := create("Agency included file", firstBytes)
	v := models.DocumentChange{Revision: agencyDoc.Revision, Title: agencyDoc.Name(), TypeID: 4, Include: true, RequestKey: key()}
	agencyDoc, e = svc.Change(ctx, actor, campaign, 0, agencyDoc.ID, "update", v, "", nil)
	if e != nil {
		t.Fatal(e)
	}
	wrongOwner := create("Matching number is another record", firstBytes)
	v.Revision = wrongOwner.Revision
	v.Title = wrongOwner.Name()
	v.RequestKey = key()
	wrongOwner, e = svc.Change(ctx, actor, campaign, 0, wrongOwner.ID, "update", v, "", nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO documents.links(document_id,owner_type,owner_id,source_table,legacy_id) VALUES($1,1,$2,NULL,NULL),($3,3,$2,'documentlookup',-77002)`, agencyDoc.ID, agency, wrongOwner.ID); e != nil {
		t.Fatal(e)
	}
	contractService := services.NewContractService(postgres.NewContracts(db)).WithFiles(private)
	preview, e := contractService.Preview(ctx, actor, campaign, party, "vendor")
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, at := range preview.Attachments {
		if at.Int("sourceDocumentId") == wrongOwner.ID {
			t.Fatal("numeric-owner collision included unrelated document")
		}
		if at.Int("sourceDocumentId") == agencyDoc.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("agency contract attachment omitted")
	}
	oldHash := preview.Value("inputHash")
	v.Revision = agencyDoc.Revision
	v.Title = "Updated agency attachment"
	v.SharedConsent = true
	v.RequestKey = key()
	if _, e = svc.Change(ctx, actor, campaign, 0, agencyDoc.ID, "update", v, "", nil); e != nil {
		t.Fatal(e)
	}
	preview, e = contractService.Preview(ctx, actor, campaign, party, "vendor")
	if e != nil || preview.Value("inputHash") == oldHash {
		t.Fatal("agency-file change failed to invalidate draft", e)
	}
	// Database guards protect retained files/audit, even from accidental SQL edits.
	if _, e = db.Exec(`UPDATE documents.files SET name='rewritten' WHERE id=$1`, originalFile); e == nil {
		t.Fatal("immutable file metadata changed")
	}
	if _, e = db.Exec(`DELETE FROM documents.events WHERE document_id=$1`, d.ID); e == nil {
		t.Fatal("audit removed")
	}
	evidence := map[string]any{"source_counts": report.SourceCounts, "field_differences": report.FieldDifferences, "deletion_differences": report.DeletionDifferences, "retained_orphan_links": report.OrphanLinks, "vendor_id": party, "vendor_document_id": uploaded.ID, "request_id": request, "contract_attachment_id": atID, "php_predicates_compared": 6, "tested": "complete source preservation, original PHP inclusions, edits, shared ownership, replacement/retained bytes, independent deletions, stale/concurrent/idempotent commands, private downloads, contract copy, package and vendor membership/revocation"}
	encoded, _ := json.MarshalIndent(evidence, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_DOCUMENT_EVIDENCE_FILE"), encoded, 0600); e != nil {
		t.Fatal(e)
	}
}

type documentDeniedFile struct {
	services.DocumentFiles
	key string
}

func (f documentDeniedFile) Open(ctx context.Context, key string) (services.ActivityAsset, services.ActivityAssetInfo, error) {
	if key == f.key {
		return nil, services.ActivityAssetInfo{}, os.ErrNotExist
	}
	return f.DocumentFiles.Open(ctx, key)
}
