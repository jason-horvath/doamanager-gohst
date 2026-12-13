package migration_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/contracts"
	"gohst/app/grid"
	"gohst/app/models"
	"gohst/app/repositories/postgres"
	"gohst/app/services"
	"gohst/app/storage"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestRealCampaignGrid(t *testing.T) {
	if os.Getenv("DOA_ALLOW_GRID_MUTATIONS") != "1" {
		t.Skip("run scripts/verify_campaign_grid.py")
	}
	db, e := sql.Open("postgres", os.Getenv("DOA_TEST_DATABASE_DSN"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var name string
	if e = db.QueryRow(`SELECT current_database()`).Scan(&name); e != nil || !strings.HasPrefix(name, "doamanager_slice_test_") {
		t.Fatal("disposable database only", e)
	}
	t.Chdir("../..")
	ctx := context.Background()
	a := models.StaffProfile{Role: "admin"}
	if e = db.QueryRow(`SELECT id,auth_version FROM users WHERE email='media-verification@example.invalid'`).Scan(&a.ID, &a.AuthVersion); e != nil {
		t.Fatal(e)
	}
	repo := postgres.NewCampaignGrid(db)
	files, e := storage.NewFlightLocal(os.Getenv("GRID_ASSET_ROOT"), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer files.Close()
	svc := services.NewCampaignGridService(repo, &storage.GridWorkbook{}, &storage.GridLocal{FlightLocal: files})
	const c int64 = 29624
	var before string
	if e = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY source_table,source_id)) FROM legacy.records`).Scan(&before); e != nil {
		t.Fatal(e)
	}
	// Compare every base projection column against independently executed source SQL.
	raw, e := os.ReadFile(os.Getenv("DOA_GRID_EXPECTED"))
	if e != nil {
		t.Fatal(e)
	}
	expected := map[string][]map[string]any{}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if e = decoder.Decode(&expected); e != nil {
		t.Fatal(e)
	}
	matched := map[string]int{}
	for _, fixture := range []struct {
		kind, sqlKind string
		campaign      int64
	}{{"proposal_media", "proposal_media", c}, {"proposal_spreadsheet", "proposal_spreadsheet", c}, {"availability_28536", "proposal_spreadsheet", 28536}} {
		kind := fixture.kind
		// Saved layout is independently editable; base projection parity is verified separately.
		q := grid.SourceSQL(fixture.sqlKind)
		readTx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = readTx.ExecContext(ctx, `SET LOCAL jit=off;SET LOCAL join_collapse_limit=1`); e != nil {
			t.Fatal(e)
		}
		rows, e := readTx.QueryContext(ctx, q, fixture.campaign)
		if e != nil {
			t.Fatal(kind, e)
		}
		headers, _ := rows.Columns()
		columnTypes, _ := rows.ColumnTypes()
		numericColumns := map[string]bool{}
		for i, ct := range columnTypes {
			typ := ct.DatabaseTypeName()
			numericColumns[headers[i]] = typ == "NUMERIC" || typ == "INT8" || typ == "INT4" || typ == "FLOAT8" || typ == "FLOAT4"
		}
		actual := []map[string]string{}
		for rows.Next() {
			v := make([]sql.NullString, len(headers))
			ptr := make([]any, len(v))
			for i := range v {
				ptr[i] = &v[i]
			}
			if e = rows.Scan(ptr...); e != nil {
				t.Fatal(e)
			}
			r := map[string]string{}
			for i, h := range headers {
				r[h] = v[i].String
			}
			actual = append(actual, r)
		}
		e = rows.Err()
		rows.Close()
		readTx.Rollback()
		if e != nil {
			t.Fatal(e)
		}
		if len(actual) != len(expected[kind]) {
			t.Fatalf("%s row count differs: %d vs %d", kind, len(actual), len(expected[kind]))
		}

		// Database collations can order vendor unit strings differently. Reconcile
		// complete row multisets by board identity, retaining duplicate occurrences.
		same := func(h string, want any, got string) bool {
			text := ""
			if want != nil {
				text = fmt.Sprint(want)
			}
			if got == text {
				return true
			}
			numeric := grid.FieldType(grid.Canonical(h))
			_, sourceNumber := want.(json.Number)
			if numeric == "text" && !sourceNumber && !numericColumns[h] || strings.Contains(strings.ToLower(h), "unit") {
				return false
			}
			left, right := strings.Split(got, "\n"), strings.Split(text, "\n")
			if len(left) != len(right) {
				return false
			}
			for i := range left {
				a1, e1 := contracts.Decimal(left[i])
				b1, e2 := contracts.Decimal(right[i])
				if e1 != nil || e2 != nil {
					return false
				}
				if a1.Cmp(b1) != 0 {
					return false
				}

			}
			return true
		}
		used := make([]bool, len(actual))
		for n, want := range expected[kind] {
			board := fmt.Sprint(want["Billboard ID"])
			chosen := -1
			firstDifference := "missing board identity"
			for candidate, got := range actual {
				if used[candidate] || got["Billboard ID"] != board {
					continue
				}
				equal := true
				for h, v := range want {
					if !same(h, v, got[h]) {
						equal = false
						firstDifference = h
						break
					}
				}
				if equal {
					chosen = candidate
					break
				}
			}
			if chosen < 0 {
				t.Fatalf("%s source occurrence %d differs: %s", kind, n, firstDifference)
			}
			used[chosen] = true
			matched[kind] += len(want)
		}

	}
	source, e := repo.Source(ctx, a, c, "proposal_media", 0)
	if e != nil {
		t.Fatal(e)
	}
	if len(source.Sheets[0].Rows) != len(expected["proposal_media"]) {
		t.Fatal("selected source differs")
	}
	allInventory, e := repo.Source(ctx, a, c, "inventory", 0)
	if e != nil {
		t.Fatal("eligible inventory source", e)
	}
	if len(allInventory.Sheets[0].Rows) == 0 {
		t.Fatal("eligible inventory empty")
	}
	idColumn := 0
	for i, h := range allInventory.Sheets[0].Headers {
		if h == "Billboard ID" {
			idColumn = i
		}
	}
	unitID, _ := strconv.ParseInt(allInventory.Sheets[0].Rows[0][idColumn], 10, 64)
	var vendorID int64
	if e = db.QueryRow(`SELECT company_id FROM readmodel.inventory i JOIN legacy.current_snapshot cs ON cs.snapshot_id=i.snapshot_id WHERE i.id=$1`, unitID).Scan(&vendorID); e != nil {
		t.Fatal(e)
	}
	vendorInventory, e := repo.Source(ctx, a, c, "vendor_inventory", vendorID)
	if e != nil || len(vendorInventory.Sheets[0].Rows) == 0 || len(vendorInventory.Sheets[0].Rows) > len(allInventory.Sheets[0].Rows) {
		t.Fatal("vendor inventory scope", e)
	}
	other := models.StaffProfile{Role: "admin"}
	if e = db.QueryRow(`INSERT INTO users(firstname,lastname,email,password_hash,role_id) VALUES('Other','Staff','grid-other@example.invalid','unused-test-hash',(SELECT id FROM roles WHERE name='admin')) RETURNING id,auth_version`).Scan(&other.ID, &other.AuthVersion); e != nil {
		t.Fatal(e)
	}
	template, e := os.ReadFile(os.Getenv("DOA_GRID_TEMPLATE"))
	if e != nil {
		t.Fatal(e)
	}
	uploaded := []byte("Unit Number,Rate,Zip,Read\n0001,\"($1,234.56)\",00123,Right hand read\n0002,0,01234,LHR\n")
	run, e := svc.Capture(ctx, a, c, "grid-real-capture-verification-0001", "upload", 0, "source.csv", uploaded, "template.xlsx", template)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Page(ctx, other, c, run.ID, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross-user capture visible", e)
	}
	again, e := svc.Capture(ctx, a, c, "grid-real-capture-verification-0001", "upload", 0, "source.csv", uploaded, "template.xlsx", template)
	if e != nil || again.ID != run.ID {
		t.Fatal("capture receipt", e)
	}
	if _, e = svc.Page(ctx, models.StaffProfile{ID: a.ID, Role: "vendor", AuthVersion: a.AuthVersion}, c, run.ID, 1); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("vendor accessed staff grid", e)
	}
	if _, e = svc.Page(ctx, a, 29631, run.ID, 1); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("cross campaign access", e)
	}
	d, e := svc.Page(ctx, a, c, run.ID, 1)
	if e != nil {
		t.Fatal(e)
	}
	settings := d.Run.Settings
	for i := range settings.Aliases {
		settings.Aliases[i].Approved = true
	}
	cmd := models.GridCommand{Action: "save", Revision: run.Revision, RequestKey: "grid-real-save-verification-0001", Settings: settings}
	if _, e = svc.Apply(ctx, a, c, run.ID, cmd); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.Apply(ctx, a, c, run.ID, cmd); e != nil {
		t.Fatal("save receipt", e)
	}
	cmd.RequestKey = "grid-real-stale-verification-0001"
	if _, e = svc.Apply(ctx, a, c, run.ID, cmd); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale revision accepted", e)
	}
	d, e = svc.Page(ctx, a, c, run.ID, 1)
	if e != nil {
		t.Fatal(e)
	}
	if d.After[0][0] != "0001" || d.After[0][1] != "-1234.56" || d.After[0][2] != "00123" {
		t.Fatal("reviewed identifiers/money changed")
	}
	cmd = models.GridCommand{Action: "save-template", Revision: d.Run.Revision, RequestKey: "grid-real-template-verification-0001", Settings: d.Run.Settings, Name: "Reviewed source template"}
	tid, e := svc.Apply(ctx, a, c, run.ID, cmd)
	if e != nil {
		t.Fatal(e)
	}
	cmd = models.GridCommand{Action: "use-template", Revision: d.Run.Revision, RequestKey: "grid-real-use-template-verification-0001", Settings: d.Run.Settings, TemplateID: tid}
	if _, e = svc.Apply(ctx, a, c, run.ID, cmd); e != nil {
		t.Fatal(e)
	}
	d, e = svc.Page(ctx, a, c, run.ID, 1)
	if e != nil {
		t.Fatal(e)
	}
	cmd = models.GridCommand{Action: "export", Revision: d.Run.Revision, RequestKey: "grid-real-export-verification-0001", Settings: d.Run.Settings}
	jid, e := svc.Apply(ctx, a, c, run.ID, cmd)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.ProcessOne(ctx); e != nil {
		t.Fatal(e)
	}
	j, e := svc.Job(ctx, a, c, run.ID, jid)
	if e != nil || j.State != "ready" || j.Processed != j.Total {
		t.Fatal("export not ready", j.State, e)
	}
	_, f, _, e := svc.Download(ctx, a, c, run.ID, jid)
	if e != nil {
		t.Fatal(e)
	}
	bytes, e := io.ReadAll(f)
	f.Close()
	if e != nil || len(bytes) < 100 || string(bytes[:2]) != "PK" {
		t.Fatal("invalid XLSX", e)
	}
	// Ready history and sources cannot be silently rewritten, even through SQL.
	if _, e = db.Exec(`UPDATE grid.jobs SET error='rewrite' WHERE id=$1`, jid); e == nil {
		t.Fatal("terminal artifact changed")
	}
	if _, e = db.Exec(`UPDATE grid.runs SET source_digest='rewrite' WHERE id=$1`, run.ID); e == nil {
		t.Fatal("captured source changed")
	}
	cmd.RequestKey = "grid-real-cancel-verification-0001"
	cancelID, e := svc.Apply(ctx, a, c, run.ID, cmd)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.Cancel(ctx, a, c, run.ID, cancelID); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = svc.Download(ctx, a, c, run.ID, cancelID); !errors.Is(e, services.ErrConflict) {
		t.Fatal("cancelled output visible", e)
	}
	// Concurrent request receipts create one job; separate actor-wide active limit is enforced.
	cmd.RequestKey = "grid-real-race-verification-0001"
	var wg sync.WaitGroup
	ids := make(chan int64, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); id, e := svc.Apply(ctx, a, c, run.ID, cmd); ids <- id; errs <- e }()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	first := int64(0)
	for id := range ids {
		if first != 0 && id != first {
			t.Fatal("duplicate export job")
		}
		first = id
	}
	if e = svc.Cancel(ctx, a, c, run.ID, first); e != nil {
		t.Fatal(e)
	}
	// Expired-worker takeover rejects the old attempt, and an audit failure
	// rolls back ready status together with its artifact metadata.
	cmd.RequestKey = "grid-expired-worker-verification-0001"
	leaseID, e := svc.Apply(ctx, a, c, run.ID, cmd)
	if e != nil {
		t.Fatal(e)
	}
	oldWorker, e := repo.Claim(ctx)
	if e != nil || oldWorker.ID != leaseID {
		t.Fatal("worker claim", e)
	}
	if _, e = db.Exec(`UPDATE grid.jobs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, leaseID); e != nil {
		t.Fatal(e)
	}
	newWorker, e := repo.Claim(ctx)
	if e != nil || newWorker.ID != leaseID || newWorker.Attempts <= oldWorker.Attempts {
		t.Fatal("expired worker not recovered", e)
	}
	artifact := j.Asset
	artifact.StorageKey = "native/" + artifact.Digest
	if e = repo.Finish(ctx, oldWorker, artifact, ""); !errors.Is(e, services.ErrConflict) {
		t.Fatal("stale worker finalized output", e)
	}
	if _, e = db.Exec(`CREATE FUNCTION grid.qa_reject_ready() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='export-ready' THEN RAISE EXCEPTION 'verification audit failure';END IF;RETURN NEW;END $$;CREATE TRIGGER qa_reject_ready BEFORE INSERT ON grid.events FOR EACH ROW EXECUTE FUNCTION grid.qa_reject_ready()`); e != nil {
		t.Fatal(e)
	}
	if e = repo.Finish(ctx, newWorker, artifact, ""); e == nil {
		t.Fatal("ready state survived failed audit")
	}
	state, e := svc.Job(ctx, a, c, run.ID, leaseID)
	if e != nil || state.State != "running" {
		t.Fatal("artifact/audit transaction split", e)
	}
	if _, e = db.Exec(`DROP TRIGGER qa_reject_ready ON grid.events;DROP FUNCTION grid.qa_reject_ready()`); e != nil {
		t.Fatal(e)
	}
	if e = repo.Finish(ctx, newWorker, artifact, ""); e != nil {
		t.Fatal(e)
	}
	location := filepath.Join(os.Getenv("GRID_ASSET_ROOT"), artifact.Digest)
	originalBytes, e := os.ReadFile(location)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(location, []byte("changed artifact bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	_, opened, _, downloadErr := svc.Download(ctx, a, c, run.ID, jid)
	if opened != nil {
		opened.Close()
	}
	if e = os.WriteFile(location, originalBytes, 0600); e != nil {
		t.Fatal(e)
	}
	if downloadErr == nil {
		t.Fatal("checksum mismatch was downloadable")
	}
	// Current account version, rather than a stale role claim, controls every action.
	stale := a
	stale.AuthVersion++
	if _, e = svc.Page(ctx, stale, c, run.ID, 1); e == nil {
		t.Fatal("stale account accepted")
	}
	fields := []grid.LayoutField{{Key: "unitNumber", Label: "Vendor unit", Order: 1}, {Key: "zip", Label: "Postal code", Order: 2}}
	if e = svc.SaveLayout(ctx, a, c, 0, "grid-layout-real-verification-0001", fields); e != nil {
		t.Fatal(e)
	}
	if e = svc.SaveLayout(ctx, a, c, 0, "grid-layout-real-verification-0001", fields); e != nil {
		t.Fatal("layout receipt", e)
	}
	d, e = svc.Page(ctx, a, c, 0, 1)
	if e != nil || d.LayoutRevision != 1 || len(d.Layout) != 2 {
		t.Fatal("layout not retained", e)
	}
	if e = svc.SaveLayout(ctx, a, 28536, 0, "grid-layout-available-verification-0001", fields); e != nil {
		t.Fatal(e)
	}
	availability, e := repo.Source(ctx, a, 28536, "proposal_spreadsheet", 0)
	if e != nil || len(availability.Sheets[0].Rows) != len(expected["availability_28536"]) || availability.Sheets[0].Headers[0] != "Vendor unit" {
		t.Fatal("campaign spreadsheet lost availability or custom layout", e)
	}
	var after string
	if e = db.QueryRow(`SELECT md5(string_agg(data::text,'' ORDER BY source_table,source_id)) FROM legacy.records`).Scan(&after); e != nil || before != after {
		t.Fatal("source business evidence changed", e)
	}
	var native int
	if e = db.QueryRow(`SELECT (SELECT count(*) FROM campaign_media.entries)+(SELECT count(*) FROM inventory.records)`).Scan(&native); e != nil || native != 0 {
		t.Fatal("grid changed business data", e)
	}
	report := map[string]any{"source_columns_compared": matched, "selected_media_rows": len(source.Sheets[0].Rows), "source_preserved": before == after, "native_business_writes": native, "capture_and_command_receipts": true, "stale_and_cross_campaign": true, "workbook_and_checksum": true, "templates": true, "cancel_and_terminal_immutability": true, "concurrent_receipts": true, "campaign_fields": true, "eligible_inventory_rows": len(allInventory.Sheets[0].Rows), "vendor_inventory_rows": len(vendorInventory.Sheets[0].Rows), "worker_lease_recovery": true, "audit_rollback": true, "corrupt_artifact_denied": true}
	raw, _ = json.MarshalIndent(report, "", "  ")
	if e = os.WriteFile(os.Getenv("DOA_GRID_EVIDENCE_FILE"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
