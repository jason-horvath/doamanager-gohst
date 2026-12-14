package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/billingprep"
	"gohst/app/finance"
	"gohst/app/integrationconfig"
	qb "gohst/app/integrations/quickbooks"
	"gohst/app/issuance"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIssuance(t *testing.T) {
	dsn := os.Getenv("DOA_ISSUANCE_TEST_DSN")
	if dsn == "" {
		t.Skip("run scripts/verify_issuance.py")
	}
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var database string
	must(db.QueryRow(`SELECT current_database()`).Scan(&database))
	if !strings.HasPrefix(database, "doamanager_slice_test_") {
		t.Fatal("Disposable database required")
	}
	a := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='billing@example.invalid'`).Scan(&a.ID, &a.AuthVersion))
	ctx := recordaudit.WithAccount(context.Background(), a)
	execSQL := func(q string, args ...any) {
		t.Helper()
		tx, e := beginTrackedTx(ctx, db, nil, a, "IssuanceFixture")
		must(e)
		defer tx.Rollback()
		_, e = tx.ExecContext(ctx, q, args...)
		must(e)
		must(tx.Commit())
	}
	execSQL(`INSERT INTO crm.companies(id,name,type_id,email,phone,business_status,legacy_row_status,is_deleted)VALUES(5,'Fixture Advertiser',1,'','',1,1,false);UPDATE readmodel.campaigns SET client_id=5 WHERE id=1;UPDATE flights.records SET data=data||'{"vendorPeriodCost":"8.00","vendorSpots":"1","vendorInstallCost":"2.00","vendorProductionCost":"3.00"}'::jsonb WHERE kind='assignment';UPDATE contracts.records SET data=data||'{"periodCost":"2.50"}'::jsonb WHERE kind='line'`)
	execSQL(`INSERT INTO legacy.records(snapshot_id,source_table,source_id,data)SELECT snapshot_id,'lu_advertisingtype',1,'{"isDigital":"1"}'::jsonb FROM legacy.current_snapshot;UPDATE legacy.records SET data=data||'{"typeId":1}'::jsonb WHERE source_table='billboard' AND source_id=1`)
	prep := services.NewBillingPreparationService(NewBillingPreparation(db))
	fillCodes := func() {
		t.Helper()
		p, e := prep.Page(ctx, a, 1, billingprep.Query{})
		must(e)
		edits := []billingprep.Edit{}
		for _, r := range p.All {
			for _, c := range r.Cells {
				if c.Value != "ISSUE-CODE" || c.Conflict {
					edits = append(edits, billingprep.Edit{RowKey: r.Key, Type: c.Type, Value: "ISSUE-CODE"})
				}
			}
		}
		if len(edits) > 0 {
			must(prep.Command(ctx, a, 1, billingprep.Command{Action: "cells", Fingerprint: p.Fingerprint, Edits: edits, Reason: "Verify all current invoice codes before issuance fixture"}))
		}
	}
	fillCodes()
	key := os.Getenv("APP_SETTINGS_ENCRYPTION_KEY")
	if key == "" {
		key = base64.StdEncoding.EncodeToString(make([]byte, 32))
	}
	vault, e := integrationconfig.LoadVault(key, "", false)
	must(e)
	settings := services.NewIntegrationSettingsService(NewIntegrationSettings(db), vault, nil, true)
	sp, e := settings.Page(ctx, a)
	must(e)
	_, e = settings.Save(ctx, a, integrationconfig.Command{RequestKey: "issuance-fixture-settings-0001", Revision: sp.Revision, Values: map[string]string{"quickbooks_client_id": "fixture-client", "quickbooks_environment": "sandbox", "quickbooks_redirect_uri": "http://localhost:62389/integrations/quickbooks/callback"}, Secrets: map[string]string{"quickbooks_client_secret": "fixture-client-secret"}})
	must(e)
	const access = "fixture-issuance-access"
	const refresh = "fixture-issuance-refresh"
	cipher, e := vault.Seal(map[string]string{"access_token": access, "refresh_token": refresh, "realm_id": "999", "environment": "sandbox"})
	must(e)
	signature := vault.Fingerprint([]string{"fixture-client", "fixture-client-secret", "sandbox", "http://localhost:62389/integrations/quickbooks/callback"})
	qrepo := NewQuickBooks(db)
	_, e = qrepo.Mutate(ctx, a, func(c *qb.Connection) error {
		*c = qb.Connection{Realm: "999", Environment: "sandbox", Company: "Issuance Fixture Company", ConfigFingerprint: signature, Cipher: cipher, KeyID: vault.ID(), Expires: time.Now().Add(time.Hour), RefreshExpires: time.Now().AddDate(0, 1, 0), Revision: c.Revision}
		return nil
	})
	must(e)
	type providerFixture struct {
		sync.Mutex
		documents map[string]map[string]any
		requests  map[string]string
		responses map[string]map[string]any
		modes     map[string]string
		posts     int
		gets      int
		inactive  bool
		next      int64
	}
	f := &providerFixture{documents: map[string]map[string]any{}, requests: map[string]string{}, responses: map[string]map[string]any{}, modes: map[string]string{}, next: 1000}
	quoted := regexp.MustCompile(`'([^']*)'`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.Lock()
		defer f.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+access {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" {
			f.gets++
			switch r.URL.Path {
			case "/v3/company/999/companyinfo/999":
				w.Write([]byte(`{"CompanyInfo":{"CompanyName":"Issuance Fixture Company","Country":"US"}}`))
				return
			case "/v3/company/999/preferences":
				w.Write([]byte(`{"Preferences":{"CurrencyPrefs":{"HomeCurrency":{"value":"USD"}},"SalesFormsPrefs":{"CustomTxnNumbers":true,"CustomField":[{"CustomField":[{"Name":"SalesFormsPrefs.UseSalesCustom1","BooleanValue":true},{"Name":"SalesFormsPrefs.SalesCustomName1","StringValue":"Advertiser"},{"Name":"SalesFormsPrefs.UseSalesCustom2","BooleanValue":true},{"Name":"SalesFormsPrefs.SalesCustomName2","StringValue":"Flight dates"}]}]},"VendorAndPurchasePrefs":{"POCustomField":[{"CustomField":[{"Name":"PurchasePrefs.UsePurchaseCustom3","BooleanValue":true},{"Name":"PurchasePrefs.PurchaseCustomName3","StringValue":"Invoice refs"}]}]}}}`))
				return
			case "/v3/company/999/query":
				query := r.URL.Query().Get("query")
				parts := strings.Fields(query)
				if len(parts) < 4 {
					http.Error(w, "bad query", 400)
					return
				}
				kind := parts[3]
				records := []any{}
				matches := quoted.FindAllStringSubmatch(query, -1)
				if strings.Contains(query, "DocNumber") {
					for _, m := range matches {
						if entity := f.documents[strings.ToLower(kind)+":"+m[1]]; entity != nil {
							records = append(records, entity)
						}
					}
				} else {
					for _, m := range matches {
						record := map[string]any{"Id": m[1], "Active": true, "DisplayName": "Fixture mapped party", "Name": "Fixture reference", "CurrencyRef": map[string]string{"value": "USD"}}
						if kind == "Item" {
							record["Type"] = "Service"
							if f.inactive {
								record["Active"] = false
							}
						}
						if kind == "Account" {
							record["AccountType"] = "Expense"
						}
						records = append(records, record)
					}
				}
				json.NewEncoder(w).Encode(map[string]any{"QueryResponse": map[string]any{kind: records}})
				return
			default:
				for _, kind := range []string{"invoice", "bill"} {
					prefix := "/v3/company/999/" + kind + "/"
					if strings.HasPrefix(r.URL.Path, prefix) {
						id := strings.TrimPrefix(r.URL.Path, prefix)
						for key, entity := range f.documents {
							if strings.HasPrefix(key, kind+":") && finance.Text(entity["Id"]) == id {
								label := "Invoice"
								if kind == "bill" {
									label = "Bill"
								}
								json.NewEncoder(w).Encode(map[string]any{label: entity})
								return
							}
						}
					}
				}
				http.NotFound(w, r)
				return
			}
		}
		kind := strings.TrimPrefix(r.URL.Path, "/v3/company/999/")
		if r.Method != "POST" || (kind != "invoice" && kind != "bill") {
			http.Error(w, "Unexpected write", 400)
			return
		}
		f.posts++
		raw := json.RawMessage{}
		decoder := json.NewDecoder(r.Body)
		if decoder.Decode(&raw) != nil {
			http.Error(w, "bad payload", 400)
			return
		}
		requestID := r.URL.Query().Get("requestid")
		if requestID == "" || len(requestID) > 50 {
			t.Error("Missing/invalid stable request ID")
		}
		if prior, ok := f.requests[requestID]; ok && prior != string(raw) {
			t.Error("A replay changed its frozen body")
		}
		f.requests[requestID] = string(raw)
		payload, e := issuance.Decode(raw)
		if e != nil {
			http.Error(w, "bad payload", 400)
			return
		}
		number := finance.Text(payload["DocNumber"])
		mode := f.modes[number]
		if mode == "reject" {
			w.WriteHeader(400)
			w.Write([]byte(`{"Fault":{"type":"ValidationFault","Error":[{"code":"2020","Detail":"Fixture validation rejection"}]}}`))
			return
		}
		if mode == "empty_timeout" {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		entity := f.responses[requestID]
		if entity == nil {
			entity = payload
			f.next++
			entity["Id"] = fmt.Sprint(f.next)
			entity["SyncToken"] = "0"
			total := new(big.Rat)
			for _, line := range issuance.Array(entity["Line"]) {
				amount := finance.Amount(issuance.Object(line)["Amount"])
				if amount != nil {
					n, _ := finance.Number(*amount)
					total.Add(total, n)
				}
			}
			entity["TotalAmt"] = json.Number(finance.Exact(total))
			entity["Balance"] = json.Number(finance.Exact(total))
			f.responses[requestID] = entity
			f.documents[kind+":"+number] = entity
		}
		if mode == "lose_response" {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		label := "Invoice"
		if kind == "bill" {
			label = "Bill"
		}
		json.NewEncoder(w).Encode(map[string]any{label: entity})
	}))
	defer server.Close()
	client := qb.NewClient()
	client.APIURL = server.URL
	financial := services.NewFinancialService(NewFinancial(db), nil)
	qsvc := services.NewQuickBooksService(qrepo, settings, vault, client, financial, "http://localhost:62389")
	svc := services.NewIssuanceService(NewIssuance(db), services.NewQuickBooksIssuanceGateway(qsvc))
	get := func() issuance.Preview { t.Helper(); v, e := svc.Page(ctx, a, 1, issuance.Query{}); must(e); return v }
	packet := func(id int64) issuance.Batch { t.Helper(); b, e := svc.Batch(ctx, a, 1, id); must(e); return b }
	doc := func(id int64) issuance.Document { t.Helper(); d, e := svc.Document(ctx, a, 1, id); must(e); return d }
	act := func(b int64, cmd issuance.Command) error {
		t.Helper()
		cmd.Revision = packet(b).Revision
		if cmd.Reason == "" {
			cmd.Reason = "Reviewed issuance fixture action"
		}
		return svc.Command(ctx, a, 1, b, cmd)
	}
	p := get()
	m := p.Mapping
	m.Customer = "600"
	m.Vendors = map[int64]string{1: "701"}
	m.StaticItem = "501"
	m.DigitalItem = "502"
	m.GenericItem = "503"
	m.InstallItem = "504"
	m.ProductionItem = "505"
	m.MediaAccount = "601"
	m.ProductionAccount = "602"
	m.InvoicePrefix = "QI-"
	m.BillPrefix = "QB-"
	m.InvoiceStart = 100
	m.BillStart = 200
	m.AdvertiserField = "1"
	m.FlightField = "2"
	_, e = svc.Prepare(ctx, a, 1, issuance.Command{Action: "mapping", Fingerprint: p.Fingerprint, Mapping: &m, Reason: "Explicitly map fixture company parties/items/accounts"})
	must(e)
	draft := func(kind, key string) (int64, issuance.Command) {
		t.Helper()
		p := get()
		cmd := issuance.Command{Action: "draft", Fingerprint: p.Fingerprint, RequestKey: key, AllMatching: true, Query: issuance.Query{Kind: kind}, Reason: "Freeze exact fixture invoice and bill groups"}
		id, e := svc.Prepare(ctx, a, 1, cmd)
		must(e)
		return id, cmd
	}
	for _, g := range get().All {
		if g.Kind == "invoice" {
			for _, l := range g.Lines {
				if l.RecordKind == "assignment" && l.ChargeType == "MEDIA_COST" && l.Reference != "502" {
					t.Fatal("Digital sales item did not use advertising-type catalog", l.Reference)
				}
			}
		}
	}
	// Identical mapping saves retain their revision and do not create misleading edits.
	p = get()
	m = p.Mapping
	_, e = svc.Prepare(ctx, a, 1, issuance.Command{Action: "mapping", Fingerprint: p.Fingerprint, Mapping: &m, Reason: "Confirm unchanged mapping is a no-op"})
	must(e)
	if get().Mapping.Revision != m.Revision {
		t.Fatal("No-op mapping changed revision")
	}
	// Meaningful edits advance versions independently of the shared audit stamp.
	p = get()
	m = p.Mapping
	m.Email = "fixture-billing@example.invalid"
	_, e = svc.Prepare(ctx, a, 1, issuance.Command{Action: "mapping", Fingerprint: p.Fingerprint, Mapping: &m, Reason: "Verify meaningful mapping revision advances"})
	must(e)
	if get().Mapping.Revision != m.Revision+1 {
		t.Fatal("Mapping version did not advance")
	}
	// Both contenders start with the same unreserved source fingerprint.
	p = get()
	type draftResult struct {
		id  int64
		err error
	}
	results := make(chan draftResult, 2)
	for _, key := range []string{"issuance-concurrent-draft-a-0001", "issuance-concurrent-draft-b-0001"} {
		go func(key string) {
			id, e := svc.Prepare(ctx, a, 1, issuance.Command{Action: "draft", Fingerprint: p.Fingerprint, RequestKey: key, AllMatching: true, Reason: "Concurrent reservation contender"})
			results <- draftResult{id, e}
		}(key)
	}
	var first int64
	conflicts := 0
	for i := 0; i < 2; i++ {
		v := <-results
		if v.err == nil {
			if first != 0 {
				t.Fatal("Two concurrent overlapping drafts succeeded")
			}
			first = v.id
		} else if errors.Is(v.err, services.ErrConflict) {
			conflicts++
		} else {
			must(v.err)
		}
	}
	if first == 0 || conflicts != 1 {
		t.Fatal("Concurrent reservation did not produce one winner", first, conflicts)
	}
	f.Lock()
	f.inactive = true
	f.Unlock()
	must(act(first, issuance.Command{Action: "verify"}))
	if packet(first).Check == nil || packet(first).Check.Passed {
		t.Fatal("Inactive mapped item passed verification")
	}
	if e = act(first, issuance.Command{Action: "approve", Reviewed: true}); e == nil {
		t.Fatal("Approval accepted failed provider verification")
	}
	f.Lock()
	f.inactive = false
	f.Unlock()
	must(act(first, issuance.Command{Action: "verify"}))
	var rateRevision int64
	must(db.QueryRow(`SELECT revision FROM flights.records WHERE kind='assignment' AND id=10`).Scan(&rateRevision))
	flights := services.NewFlightService(NewFlights(db))
	_, e = flights.Change(ctx, a, 1, "assignment", 10, "updated", models.FlightChange{Revision: rateRevision, Fields: map[string]string{"periodCost": "100.02"}})
	must(e)
	if e = act(first, issuance.Command{Action: "approve", Reviewed: true}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale price approval accepted", e)
	}
	must(act(first, issuance.Command{Action: "cancel"}))
	batch, receipt := draft("all", "issuance-main-reviewed-draft-0002")
	same, e := svc.Prepare(ctx, a, 1, receipt)
	must(e)
	if same != batch {
		t.Fatal("Draft receipt duplicated numbering")
	}
	if _, e = svc.Prepare(ctx, a, 1, issuance.Command{Action: "draft", Fingerprint: receipt.Fingerprint, RequestKey: "issuance-conflicting-reservation-0002", AllMatching: true, Reason: "Overlapping fixture reservation"}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Overlapping reservation accepted", e)
	}
	b := packet(batch)
	if len(b.Documents) != 4 {
		t.Fatal("Expected two invoice and two vendor-bill groups", len(b.Documents))
	}
	for _, d := range b.Documents {
		full := doc(d.ID)
		if finance.Hash(full.Payload) != full.Digest {
			t.Fatal("Frozen request bytes and digest disagree")
		}
	}
	must(act(batch, issuance.Command{Action: "verify"}))
	if !packet(batch).Check.Passed {
		t.Fatal(packet(batch).Check.Issues)
	}
	if e = act(batch, issuance.Command{Action: "approve"}); e == nil {
		t.Fatal("Approval without review accepted")
	}
	must(act(batch, issuance.Command{Action: "approve", Reviewed: true}))
	if packet(batch).Revision <= b.Revision {
		t.Fatal("Approval did not advance packet revision")
	}
	b = packet(batch)
	for _, d := range b.Documents {
		if d.Revision <= 1 {
			t.Fatal("Queueing did not advance document revision")
		}
	}
	invoices, bills := []issuance.Document{}, []issuance.Document{}
	for _, d := range b.Documents {
		if d.Kind == "invoice" {
			invoices = append(invoices, d)
		} else {
			bills = append(bills, d)
		}
	}
	f.Lock()
	f.modes[invoices[0].Number] = "lose_response"
	f.modes[bills[1].Number] = "reject"
	f.Unlock()
	must(svc.ProcessOne(ctx))
	if doc(invoices[0].ID).State != "uncertain" {
		t.Fatal("Lost response was retried or marked accepted")
	}
	must(svc.ProcessOne(ctx))
	if doc(invoices[1].ID).State != "accepted" {
		t.Fatal("Independent invoice did not succeed")
	}
	must(svc.ProcessOne(ctx))
	if doc(bills[1].ID).State != "rejected" || doc(bills[0].ID).State != "queued" {
		t.Fatal("Partial bill rejection or invoice dependency lost")
	}
	f.Lock()
	beforePosts := f.posts
	f.Unlock()
	must(svc.ProcessOne(ctx))
	f.Lock()
	if f.posts != beforePosts {
		t.Fatal("Held bill or uncertain request reposted automatically")
	}
	f.Unlock()
	lost := doc(invoices[0].ID)
	must(act(batch, issuance.Command{Action: "recover", DocumentID: lost.ID, DocumentRevision: lost.Revision}))
	if doc(lost.ID).State != "accepted" {
		t.Fatal("Exact read-only recovery failed")
	}
	must(svc.ProcessOne(ctx))
	if doc(bills[0].ID).State != "accepted" {
		t.Fatal("Recovered invoice did not release its dependent bill")
	}
	rejected := doc(bills[1].ID)
	must(act(batch, issuance.Command{Action: "cancel", DocumentID: rejected.ID, DocumentRevision: rejected.Revision}))
	replacement, _ := draft("bill", "issuance-replacement-bill-draft-0003")
	must(act(replacement, issuance.Command{Action: "verify"}))
	must(act(replacement, issuance.Command{Action: "approve", Reviewed: true}))
	must(svc.ProcessOne(ctx))
	for _, d := range packet(replacement).Documents {
		if d.State != "accepted" {
			t.Fatal("Rejected bill could not be independently rebuilt", d.State)
		}
	}
	fp := get()
	if fp.GroupCount != 0 {
		t.Fatal("Accepted components appeared as new candidates", fp.GroupCount)
	}
	reconciled, e := financial.Page(ctx, a, 1, finance.Query{})
	must(e)
	if reconciled.DocumentCount != 4 {
		t.Fatal("Native provider acceptance did not reach financial reconciliation", reconciled.DocumentCount)
	}
	var dateRevision int64
	must(db.QueryRow(`SELECT revision FROM flights.records WHERE kind='flight' AND id=1`).Scan(&dateRevision))
	shifted, e := flights.Change(ctx, a, 1, "flight", 1, "updated", models.FlightChange{Revision: dateRevision, Fields: map[string]string{"startDate": "2027-01-02", "endDate": "2027-02-05"}})
	must(e)
	if get().GroupCount != 0 {
		t.Fatal("Changing dates reissued already claimed installment ordinals")
	}
	_, e = flights.Change(ctx, a, 1, "flight", 1, "updated", models.FlightChange{Revision: shifted.Revision, Fields: map[string]string{"startDate": "2027-01-01", "endDate": "2027-02-04"}})
	must(e)
	execSQL(`INSERT INTO flights.records(kind,id,campaign_id,flight_id,creative_id,data)VALUES('assignment',999,1,1,5,'{"billboardId":1,"periodCost":"7.77","clientSpots":"1","installCost":"0","productionCost":"0","vendorPeriodCost":"4.44","vendorSpots":"1","vendorInstallCost":"0","vendorProductionCost":"0"}')`)
	fillCodes()
	p = get()
	var replayKey string
	for _, g := range p.All {
		if g.Kind == "invoice" {
			replayKey = g.Key
			break
		}
	}
	replayBatch, e := svc.Prepare(ctx, a, 1, issuance.Command{Action: "draft", Fingerprint: p.Fingerprint, RequestKey: "issuance-exact-replay-draft-0004", Selection: []string{replayKey}, Reason: "Freeze one exact replay fixture"})
	must(e)
	must(act(replayBatch, issuance.Command{Action: "verify"}))
	must(act(replayBatch, issuance.Command{Action: "approve", Reviewed: true}))
	replayDoc := packet(replayBatch).Documents[0]
	f.Lock()
	f.modes[replayDoc.Number] = "empty_timeout"
	f.Unlock()
	must(svc.ProcessOne(ctx))
	replayDoc = doc(replayDoc.ID)
	if replayDoc.State != "uncertain" {
		t.Fatal("Ambiguous empty timeout was not retained")
	}
	if e = act(replayBatch, issuance.Command{Action: "cancel", DocumentID: replayDoc.ID, DocumentRevision: replayDoc.Revision}); e == nil {
		t.Fatal("Uncertain billing claim released")
	}
	if e = act(replayBatch, issuance.Command{Action: "resume", Reviewed: true, DocumentID: replayDoc.ID, DocumentRevision: replayDoc.Revision}); e == nil {
		t.Fatal("Replay accepted without a fresh empty lookup")
	}
	must(act(replayBatch, issuance.Command{Action: "recover", DocumentID: replayDoc.ID, DocumentRevision: replayDoc.Revision}))
	must(act(replayBatch, issuance.Command{Action: "verify"}))
	replayDoc = doc(replayDoc.ID)
	f.Lock()
	f.modes[replayDoc.Number] = "normal"
	f.Unlock()
	must(act(replayBatch, issuance.Command{Action: "resume", Reviewed: true, DocumentID: replayDoc.ID, DocumentRevision: replayDoc.Revision}))
	must(svc.ProcessOne(ctx))
	if doc(replayDoc.ID).State != "accepted" || doc(replayDoc.ID).RequestID != replayDoc.RequestID {
		t.Fatal("Exact replay lost original request identity")
	}
	if e = act(replayBatch, issuance.Command{Action: "resume", Reviewed: true, DocumentID: replayDoc.ID, DocumentRevision: doc(replayDoc.ID).Revision}); e == nil {
		t.Fatal("Accepted request could be posted again")
	}
	// Leave a recoverable uncertain document for browser inspection; no queued writes.
	p = get()
	var uncertainKey string
	for _, g := range p.All {
		if g.Kind == "invoice" {
			uncertainKey = g.Key
			break
		}
	}
	uncertainBatch, e := svc.Prepare(ctx, a, 1, issuance.Command{Action: "draft", Fingerprint: p.Fingerprint, RequestKey: "issuance-uncertain-ui-draft-0005", Selection: []string{uncertainKey}, Reason: "Retain uncertainty for UI fixture"})
	must(e)
	must(act(uncertainBatch, issuance.Command{Action: "verify"}))
	must(act(uncertainBatch, issuance.Command{Action: "approve", Reviewed: true}))
	uncertainDoc := packet(uncertainBatch).Documents[0]
	f.Lock()
	f.modes[uncertainDoc.Number] = "empty_timeout"
	f.Unlock()
	must(svc.ProcessOne(ctx))
	uncertainDoc = doc(uncertainDoc.ID)
	wrong := doc(invoices[0].ID)
	must(act(uncertainBatch, issuance.Command{Action: "recover", DocumentID: uncertainDoc.ID, DocumentRevision: uncertainDoc.Revision, ProviderID: wrong.ProviderID}))
	if doc(uncertainDoc.ID).State != "uncertain" {
		t.Fatal("A different provider transaction was adopted")
	}
	// Simulate process death after the durable dispatch intent. Lease expiry must
	// retain uncertainty without issuing a fresh provider POST.
	execSQL(`UPDATE financial.issuance_documents SET state='sending',lease_token='expired-fixture-lease',lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, uncertainDoc.ID)
	f.Lock()
	crashPosts := f.posts
	f.Unlock()
	must(svc.ProcessOne(ctx))
	if doc(uncertainDoc.ID).State != "uncertain" {
		t.Fatal("Expired dispatch lease was requeued")
	}
	f.Lock()
	if f.posts != crashPosts {
		t.Error("Expired dispatch was automatically reposted")
	}
	f.Unlock()
	// Response bytes are fetched separately and cannot cross a document/campaign.
	accepted := doc(invoices[0].ID)
	foundBody := false
	for _, attempt := range accepted.Attempts {
		if attempt.BodyBytes > 2 {
			raw, e := svc.Attempt(ctx, a, 1, accepted.ID, attempt.ID)
			must(e)
			if len(raw) != attempt.BodyBytes || !json.Valid(raw) {
				t.Fatal("Lazy response changed its original JSON bytes")
			}
			if _, e = svc.Attempt(ctx, a, 1, uncertainDoc.ID, attempt.ID); e == nil {
				t.Fatal("Response escaped its parent document")
			}
			foundBody = true
			break
		}
	}
	if !foundBody {
		t.Fatal("Accepted recovery has no separately retrievable provider evidence")
	}
	// Revocation after approval must stop all provider traffic, including lookups.
	revokeBatch, _ := draft("bill", "issuance-revoked-user-draft-0006")
	must(act(revokeBatch, issuance.Command{Action: "verify"}))
	must(act(revokeBatch, issuance.Command{Action: "approve", Reviewed: true}))
	execSQL(`UPDATE users SET auth_version=auth_version+1 WHERE id=$1`, a.ID)
	f.Lock()
	traffic := f.gets + f.posts
	f.Unlock()
	must(svc.ProcessOne(ctx))
	f.Lock()
	if f.gets+f.posts != traffic {
		t.Fatal("Revoked actor caused provider traffic")
	}
	f.Unlock()
	must(db.QueryRow(`SELECT auth_version FROM users WHERE id=$1`, a.ID).Scan(&a.AuthVersion))
	ctx = recordaudit.WithAccount(context.Background(), a)
	for _, d := range packet(revokeBatch).Documents {
		must(act(revokeBatch, issuance.Command{Action: "cancel", DocumentID: d.ID, DocumentRevision: d.Revision}))
	}
	if _, e = db.Exec(`UPDATE financial.issuance_documents SET payload='{}' WHERE id=$1`, invoices[0].ID); e == nil {
		t.Fatal("Accepted/frozen payload could be overwritten")
	}
	if _, e = db.Exec(`UPDATE financial.issuance_attempts SET payload='{}' WHERE document_id=$1`, invoices[0].ID); e == nil {
		t.Fatal("Transport evidence could be overwritten")
	}
	var queued int
	must(db.QueryRow(`SELECT count(*) FROM financial.issuance_documents WHERE state IN('queued','checking','sending')`).Scan(&queued))
	if queued != 0 {
		t.Fatal("Fixture left a write queued for the browser", queued)
	}
	var leaked bool
	must(db.QueryRow(`SELECT EXISTS(SELECT 1 FROM record_audit.events WHERE after_state::text LIKE '%fixture-issuance-access%' OR after_state::text LIKE '%fixture-issuance-refresh%' OR after_state::text LIKE '%fixture-client-secret%')`).Scan(&leaked))
	if leaked {
		t.Fatal("Credentials leaked into audit")
	}
	t.Log("Issuance verified with local provider: frozen bytes/mappings, source/stale/duplicate guards, numbering, active references/custom fields, explicit approval, partial invoices/bills, dependent holds, lost-response recovery, exact replay, wrong-record rejection, cancellation/replacement, date-edit claims, financial reconciliation, revoked actor and immutable audit evidence")
}
