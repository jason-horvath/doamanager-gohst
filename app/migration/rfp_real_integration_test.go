package migration_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRealRFPWorkflow(t *testing.T) {
	if os.Getenv("DOA_RFP_FIXTURE") == "" {
		t.Skip("disposable real RFP source fixture required")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	ctx := context.Background()
	var name string
	if e = db.QueryRow("SELECT current_database()").Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database required", e)
	}
	id := func(key string) int64 {
		v, e := strconv.ParseInt(os.Getenv("DOA_RFP_"+key), 10, 64)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	campaign, company, unit, contact := id("CAMPAIGN"), id("COMPANY"), id("UNIT"), id("CONTACT")
	accounts, e := services.NewAccountService(postgres.NewAccounts(db))
	if e != nil {
		t.Fatal(e)
	}
	staff, e := accounts.Authenticate(ctx, os.Getenv("DOA_BROWSER_STAFF_EMAIL"), os.Getenv("DOA_BROWSER_STAFF_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	rfps := services.NewRFPService(postgres.NewRFPs(db))
	vendors := services.NewVendorService(postgres.NewVendors(db), accounts, "http://localhost:3030")

	fixture, e := os.Open(os.Getenv("DOA_RFP_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	scan := bufio.NewScanner(fixture)
	scan.Buffer(make([]byte, 65536), 16*1024*1024)
	if !scan.Scan() {
		t.Fatal("missing fixture header")
	}
	var meta struct {
		Expected []int64 `json:"fixture_expected_units"`
	}
	if e = json.Unmarshal(scan.Bytes(), &meta); e != nil {
		t.Fatal(e)
	}
	fixture.Close()
	sort.Slice(meta.Expected, func(i, j int) bool { return meta.Expected[i] < meta.Expected[j] })
	actual := []int64{}
	rows, e := db.Query(`SELECT unit_id FROM rfp.eligible_units((SELECT snapshot_id FROM legacy.current_snapshot),$1,$2,false) ORDER BY unit_id`, campaign, company)
	if e != nil {
		t.Fatal(e)
	}
	for rows.Next() {
		var n int64
		if e = rows.Scan(&n); e != nil {
			t.Fatal(e)
		}
		actual = append(actual, n)
	}
	if e = rows.Err(); e != nil {
		t.Fatal(e)
	}
	rows.Close()
	if !reflect.DeepEqual(actual, meta.Expected) {
		t.Fatalf("legacy eligible-unit set differs: postgres=%d source=%d", len(actual), len(meta.Expected))
	}
	before, e := rfps.Staff(ctx, staff, campaign, company, "", 1)
	if e != nil {
		t.Fatal(e)
	}
	if len(before.Recipients) == 0 {
		t.Fatal("source vendor contacts absent")
	}
	future := time.Now().AddDate(0, 0, 10).Format("2006-01-02") + " 17:00:00"
	vendorDue := time.Now().AddDate(0, 0, 8).Format("2006-01-02") + " 15:00:00"
	if e = rfps.Deadlines(ctx, staff, campaign, models.RFPDeadlines{Revision: before.Deadlines.Revision, VendorDue: vendorDue, ClientDue: future}); e != nil {
		t.Fatal(e)
	}
	if e = rfps.Deadlines(ctx, staff, campaign, models.RFPDeadlines{Revision: before.Deadlines.Revision, VendorDue: vendorDue, ClientDue: future}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale deadlines accepted", e)
	}
	before, e = rfps.Staff(ctx, staff, campaign, company, "", 1)
	if e != nil || !before.CanRequest {
		t.Fatalf("eligible real vendor request blocked: %s %v", before.BlockReason, e)
	}
	var revision int64
	if before.Request != nil {
		revision = before.Request.Revision
		if before.Request.State == "submitted" || before.Request.State == "declined" || before.Request.State == "cancelled" {
			q, e := rfps.Transition(ctx, staff, company, before.Request.ID, models.RFPTransition{Revision: revision, Action: "reopen", Reason: "Isolated real-data verification"})
			if e != nil {
				t.Fatal(e)
			}
			revision = q.Revision
		}
	}
	if _, e = rfps.Create(ctx, staff, campaign, company, models.RFPCreate{Revision: revision, ContactIDs: []int64{id("OTHER_CONTACT")}}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("foreign company recipient accepted", e)
	}
	request, e := rfps.Create(ctx, staff, campaign, company, models.RFPCreate{Revision: revision, ContactIDs: []int64{contact}, Message: "Real-data RFP verification"})
	if e != nil {
		t.Fatal(e)
	}
	batch, e := rfps.PublishBatch(ctx, staff, campaign, models.RFPPublishBatch{Vendors: []models.RFPBatchTarget{{CompanyID: company, Revision: request.Revision}}, Message: "Isolated batch RFP verification"})
	if e != nil || len(batch) != 1 {
		t.Fatal("batch publication failed", e)
	}
	request = batch[0]
	var deliveriesBefore, deliveriesAfter int
	if e = db.QueryRow(`SELECT count(*) FROM rfp.delivery_outbox WHERE request_id=$1`, request.ID).Scan(&deliveriesBefore); e != nil {
		t.Fatal(e)
	}
	if _, e = rfps.PublishBatch(ctx, staff, campaign, models.RFPPublishBatch{Vendors: []models.RFPBatchTarget{{CompanyID: company, Revision: request.Revision}, {CompanyID: 999999999999, Revision: 0}}, Message: "Must roll back entirely"}); e == nil {
		t.Fatal("partially invalid batch accepted")
	}
	current, e := rfps.Staff(ctx, staff, campaign, company, "", 1)
	if e != nil || current.Request == nil || current.Request.Revision != request.Revision {
		t.Fatal("failed batch altered request", e)
	}
	if e = db.QueryRow(`SELECT count(*) FROM rfp.delivery_outbox WHERE request_id=$1`, request.ID).Scan(&deliveriesAfter); e != nil || deliveriesBefore != deliveriesAfter {
		t.Fatal("failed batch queued partial delivery", e)
	}
	// Imported selections and responsibilities survive the explicit availability change.
	var otherRolesBefore, otherRolesAfter int64
	if e = db.QueryRow(`SELECT count(*) FROM rfp.campaign_contacts WHERE campaign_id=$1 AND(production OR contracts OR pop)`, campaign).Scan(&otherRolesBefore); e != nil {
		t.Fatal(e)
	}
	if _, e = rfps.Create(ctx, staff, campaign, company, models.RFPCreate{Revision: revision, ContactIDs: []int64{contact}}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale publish accepted", e)
	}
	var outboxState string
	if e = db.QueryRow(`SELECT state FROM rfp.delivery_outbox WHERE request_id=$1 ORDER BY id DESC LIMIT 1`, request.ID).Scan(&outboxState); e != nil || outboxState != "held" {
		t.Fatal("delivery must not falsely claim sent", e)
	}
	invitation, e := vendors.Issue(ctx, staff, company, models.VendorInviteChanges{ContactID: contact})
	if e != nil {
		t.Fatal(e)
	}
	link, _ := url.Parse(invitation.Link)
	actor, e := vendors.Accept(ctx, models.StaffProfile{}, models.VendorAcceptChanges{Token: link.Query().Get("token"), FirstName: "RFP", LastName: "Vendor verification", Password: os.Getenv("DOA_RFP_VENDOR_PASSWORD"), PasswordConfirmation: os.Getenv("DOA_RFP_VENDOR_PASSWORD")})
	if e != nil {
		t.Fatal(e)
	}
	list, e := rfps.List(ctx, actor, company, 1)
	if e != nil || len(list) == 0 {
		t.Fatal("request missing from vendor portal", e)
	}
	work, e := rfps.Workspace(ctx, actor, company, request.ID, "", 1)
	if e != nil || !work.CanEdit {
		t.Fatalf("workspace not editable %s %v", work.BlockReason, e)
	}
	raw, _ := json.Marshal(work)
	if strings.Contains(string(raw), "client_rate") || strings.Contains(string(raw), "password") || strings.Contains(string(raw), "privateKey") {
		t.Fatal("private data leaked")
	}
	line := models.RFPLine{UnitID: unit, Available: 1, RateType: 3, Rate: "100.00", Production: "12.34", Installation: "56.78", Start: work.Brief.Start, End: work.Brief.End, Notes: "Real source inventory; isolated quote"}
	invalid := line
	invalid.UnitID = id("FOREIGN_UNIT")
	if _, e = rfps.Save(ctx, actor, company, request.ID, models.RFPEdit{Revision: request.Revision, Lines: []models.RFPLine{invalid}}); e == nil {
		t.Fatal("cross-company unit accepted")
	}
	request, e = rfps.Save(ctx, actor, company, request.ID, models.RFPEdit{Revision: request.Revision, Lines: []models.RFPLine{line}, Note: "Buyer note from isolated verification"})
	if e != nil {
		t.Fatal(e)
	}
	unchanged, e := rfps.Save(ctx, actor, company, request.ID, models.RFPEdit{Revision: request.Revision, Lines: []models.RFPLine{line}, Note: request.Note})
	if e != nil || unchanged.Revision != request.Revision {
		t.Fatal("unchanged draft created a spurious revision", e)
	}
	if _, e = rfps.Save(ctx, actor, company, request.ID, models.RFPEdit{Revision: request.Revision - 1, Lines: []models.RFPLine{line}}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale draft accepted", e)
	}
	// Check a closed deadline at the command boundary, not merely a disabled button.
	settings, e := rfps.Staff(ctx, staff, campaign, company, "", 1)
	if e != nil {
		t.Fatal(e)
	}
	if e = rfps.Deadlines(ctx, staff, campaign, models.RFPDeadlines{Revision: settings.Deadlines.Revision, VendorDue: "2000-01-01 12:00:00", ClientDue: "2000-01-02 12:00:00"}); e != nil {
		t.Fatal(e)
	}
	if _, e = rfps.Submit(ctx, actor, company, request.ID, models.RFPSubmit{Revision: request.Revision, Confirmed: true}); e == nil {
		t.Fatal("expired request accepted")
	}
	settings, e = rfps.Staff(ctx, staff, campaign, company, "", 1)
	if e != nil {
		t.Fatal(e)
	}
	if e = rfps.Deadlines(ctx, staff, campaign, models.RFPDeadlines{Revision: settings.Deadlines.Revision, VendorDue: vendorDue, ClientDue: future}); e != nil {
		t.Fatal(e)
	}
	// Concurrent submit must converge, including atomic audit/activity/outbox facts.
	var wg sync.WaitGroup
	result := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := rfps.Submit(ctx, actor, company, request.ID, models.RFPSubmit{Revision: request.Revision, Confirmed: true})
			result <- err
		}()
	}
	wg.Wait()
	close(result)
	success, conflict := 0, 0
	for err := range result {
		if err == nil {
			success++
		} else if errors.Is(err, services.ErrConflict) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("concurrent submission did not converge", success, conflict)
	}
	work, e = rfps.Workspace(ctx, staff, company, request.ID, strconv.FormatInt(unit, 10), 1)
	if e != nil || len(work.Units) != 1 {
		t.Fatal("staff review missing quote", e)
	}
	var typedRate string
	if e = db.QueryRow(`SELECT l.four_week_rate::text FROM rfp.submission_lines l JOIN rfp.submissions s ON s.id=l.submission_id WHERE s.request_id=$1 AND l.unit_id=$2`, request.ID, unit).Scan(&typedRate); e != nil || typedRate != "133.33" {
		t.Fatal("typed quote facts disagree", e)
	}
	if work.Units[0].Line.FourWeekRate != "133.33" {
		t.Fatal("exact rate conversion changed", work.Units[0].Line.FourWeekRate)
	}
	if _, e = rfps.Save(ctx, actor, company, request.ID, models.RFPEdit{Revision: work.Request.Revision, Lines: []models.RFPLine{line}}); e == nil {
		t.Fatal("submitted response editable")
	}
	reopened, e := rfps.Transition(ctx, staff, company, request.ID, models.RFPTransition{Revision: work.Request.Revision, Action: "reopen", Reason: "Review requested in isolated test"})
	if e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(`SELECT count(*) FROM rfp.campaign_contacts WHERE campaign_id=$1 AND(production OR contracts OR pop)`, campaign).Scan(&otherRolesAfter); e != nil || otherRolesBefore != otherRolesAfter {
		t.Fatal("availability edits altered other roles", e)
	}
	// Leave the request open for the browser case. Source histories stay unchanged.
	var nativeSubmissions int
	if e = db.QueryRow(`SELECT count(*) FROM rfp.submissions WHERE request_id=$1`, request.ID).Scan(&nativeSubmissions); e != nil || nativeSubmissions != 1 {
		t.Fatal(e, nativeSubmissions)
	}
	for _, table := range []string{"availability", "vendorResponse", "proposal_contact", "rfp_draft", "proposal_ad_types"} {
		var archived, projected int64
		if e = db.QueryRow(`SELECT count(*) FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE source_table=$1`, table).Scan(&archived); e != nil {
			t.Fatal(e)
		}
		if table == "availability" {
			if e = db.QueryRow(`SELECT count(*) FROM readmodel.rfp_availability a JOIN legacy.current_snapshot s ON s.snapshot_id=a.snapshot_id`).Scan(&projected); e != nil || archived != projected {
				t.Fatal("availability history missing", e)
			}
		}
	}
	var historicalPositive bool
	if e = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM(SELECT DISTINCT ON(a.unit_id) a.available FROM readmodel.rfp_availability a JOIN readmodel.inventory b ON b.snapshot_id=a.snapshot_id AND b.id=a.unit_id AND b.company_id=$2 WHERE a.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND a.campaign_id=$1 AND a.row_status=1 ORDER BY a.unit_id,a.id DESC) x WHERE x.available=1)`, campaign, company).Scan(&historicalPositive); e != nil {
		t.Fatal(e)
	}
	if !historicalPositive {
		ids := []int64{}
		rows, e := db.Query(`SELECT d.unit_id FROM rfp.draft_lines d WHERE d.request_id=$1 AND NOT coalesce((SELECT a.available IN(1,2) FROM readmodel.rfp_availability a WHERE a.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND a.campaign_id=$2 AND a.unit_id=d.unit_id AND a.row_status=1 ORDER BY a.id DESC LIMIT 1),false) ORDER BY d.unit_id`, request.ID, campaign)
		if e != nil {
			t.Fatal(e)
		}
		for rows.Next() {
			var n int64
			if e = rows.Scan(&n); e != nil {
				t.Fatal(e)
			}
			ids = append(ids, n)
		}
		rows.Close()
		for start := 0; start < len(ids); start += 50 {
			end := start + 50
			if end > len(ids) {
				end = len(ids)
			}
			cleared := []models.RFPLine{}
			for _, n := range ids[start:end] {
				cleared = append(cleared, models.RFPLine{UnitID: n, Available: 0, RateType: 4, Start: work.Brief.Start, End: work.Brief.End})
			}
			reopened, e = rfps.Save(ctx, actor, company, request.ID, models.RFPEdit{Revision: reopened.Revision, Lines: cleared})
			if e != nil {
				t.Fatal(e)
			}
		}
		declined, e := rfps.Submit(ctx, actor, company, request.ID, models.RFPSubmit{Revision: reopened.Revision, Decline: true, Reason: "No inventory for this campaign — isolated verification", Confirmed: true})
		if e != nil || declined.State != "declined" {
			t.Fatal("decline did not commit", e)
		}
		reopened, e = rfps.Transition(ctx, staff, company, request.ID, models.RFPTransition{Revision: declined.Revision, Action: "reopen", Reason: "Restore browser verification draft"})
		if e != nil {
			t.Fatal(e)
		}
		reopened, e = rfps.Save(ctx, actor, company, request.ID, models.RFPEdit{Revision: reopened.Revision, Lines: []models.RFPLine{line}, Note: "Buyer note from isolated verification"})
		if e != nil {
			t.Fatal(e)
		}
	} else {
		if _, e = rfps.Submit(ctx, actor, company, request.ID, models.RFPSubmit{Revision: reopened.Revision, Decline: true, Reason: "Contradictory historical quote", Confirmed: true}); e == nil {
			t.Fatal("decline contradicted existing available quote")
		}
	}

	t.Logf("real source campaign/contact/inventory retained; recipients, deadlines, exact rates, scoped drafts, concurrent submit, locked responses and reopen passed (request revision %d)", reopened.Revision)
}
