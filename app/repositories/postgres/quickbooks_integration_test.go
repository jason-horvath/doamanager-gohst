package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"gohst/app/finance"
	"gohst/app/integrationconfig"
	qb "gohst/app/integrations/quickbooks"
	"gohst/app/models"
	"gohst/app/services"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func verifyQuickBooks(t *testing.T, db *sql.DB, a models.StaffProfile, financial *services.FinancialService) {
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx := context.Background()
	key := os.Getenv("APP_SETTINGS_ENCRYPTION_KEY")
	if key == "" {
		key = base64.StdEncoding.EncodeToString(make([]byte, 32))
	}
	vault, e := integrationconfig.LoadVault(key, "", false)
	must(e)
	settings := services.NewIntegrationSettingsService(NewIntegrationSettings(db), vault, nil, true)
	page, e := settings.Page(ctx, a)
	must(e)
	_, e = settings.Save(ctx, a, integrationconfig.Command{RequestKey: "qbo-fixture-configuration", Revision: page.Revision, Values: map[string]string{"quickbooks_client_id": "fixture-client", "quickbooks_environment": "sandbox", "quickbooks_redirect_uri": "http://localhost:62389/integrations/quickbooks/callback"}, Secrets: map[string]string{"quickbooks_client_secret": "fixture-secret"}})
	must(e)
	var refreshes, payment, queries atomic.Int64
	payment.Store(75)
	var providerFailure atomic.Bool
	var mutation atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			r.ParseForm()
			if r.Form.Get("grant_type") == "refresh_token" {
				refreshes.Add(1)
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "fixture-access-private", "refresh_token": "fixture-refresh-private", "expires_in": 3600, "x_refresh_token_expires_in": 8640000})
		case "/revoke":
			w.Write([]byte(`{}`))
		case "/v3/company/999/companyinfo/999":
			w.Write([]byte(`{"CompanyInfo":{"CompanyName":"Fixture QuickBooks Company"}}`))
		case "/v3/company/999/query":
			queries.Add(1)
			if providerFailure.Load() {
				http.Error(w, "fixture unavailable", 503)
				return
			}
			if r.Method != "GET" {
				mutation.Store(true)
			}
			q := r.URL.Query().Get("query")
			kind := ""
			for _, v := range []string{"Invoice", "BillPayment", "Payment", "Bill", "CreditMemo", "VendorCredit"} {
				if strings.HasPrefix(q, "select * from "+v+" ") {
					kind = v
					break
				}
			}
			records := []any{}
			switch kind {
			case "Invoice":
				records = append(records, map[string]any{"Id": "9001", "DocNumber": "QB-FIXTURE", "TotalAmt": 100, "Balance": 100 - payment.Load(), "CurrencyRef": map[string]any{"value": "USD"}, "TxnDate": "2026-12-01"})
			case "Payment":
				records = append(records, map[string]any{"Id": "9002", "TxnDate": "2026-12-10", "CurrencyRef": map[string]any{"value": "USD"}, "Line": []any{map[string]any{"Amount": payment.Load(), "LinkedTxn": []any{map[string]any{"TxnType": "Invoice", "TxnId": "9001"}}}}})
			}
			json.NewEncoder(w).Encode(map[string]any{"QueryResponse": map[string]any{kind: records}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := qb.NewClient()
	client.TokenURL = server.URL + "/token"
	client.RevokeURL = server.URL + "/revoke"
	client.APIURL = server.URL
	repo := NewQuickBooks(db)
	svc := services.NewQuickBooksService(repo, settings, vault, client, financial, "http://localhost:62389")
	auth, cookie, e := svc.Connect(ctx, a)
	must(e)
	u, e := url.Parse(auth)
	must(e)
	state := u.Query().Get("state")
	if state == "" || strings.Contains(auth, "fixture-secret") {
		t.Fatal("Unsafe OAuth redirect")
	}
	if e = svc.Callback(ctx, state, "wrong-cookie", "fixture-code", "999"); e == nil {
		t.Fatal("OAuth callback accepted wrong browser binding")
	}
	must(svc.Callback(ctx, state, cookie, "fixture-code", "999"))
	if e = svc.Callback(ctx, state, cookie, "fixture-code", "999"); e == nil {
		t.Fatal("OAuth state replay accepted")
	}
	status, e := svc.Page(ctx, a, 2)
	must(e)
	serialized, _ := json.Marshal(status)
	if strings.Contains(string(serialized), "fixture-access-private") || strings.Contains(string(serialized), "fixture-refresh-private") || strings.Contains(string(serialized), "secret_cipher") {
		t.Fatal("Tokens exposed")
	}
	if status.Connection.Namespace() != "qbo:sandbox:999" || status.Connection.Company == "" {
		t.Fatal("Company/environment was not verified")
	}
	_, e = repo.Mutate(ctx, a, func(c *qb.Connection) error { c.Expires = time.Now().Add(-time.Minute); return nil })
	must(e)
	job, e := svc.Request(ctx, a, 2, "qbo-read-capture-fixture", qb.Criteria{Invoices: []string{"9001"}, From: "2026-01-01", Until: time.Now().UTC().Format("2006-01-02"), Complete: true})
	must(e)
	same, e := svc.Request(ctx, a, 2, "qbo-read-capture-fixture", job.Criteria)
	must(e)
	if same.ID != job.ID {
		t.Fatal("Duplicate live read request")
	}
	must(svc.ProcessOne(ctx))
	status, e = svc.Page(ctx, a, 2)
	must(e)
	if len(status.Jobs) == 0 || status.Jobs[0].State != "ready" || status.Jobs[0].StatementID == 0 {
		t.Fatal("Live capture did not produce a review draft", status.Jobs)
	}
	if refreshes.Load() != 1 {
		t.Fatal("Token refresh count", refreshes.Load())
	}
	if mutation.Load() {
		t.Fatal("Provider financial write occurred")
	}
	draft, e := financial.Statement(ctx, a, 2, status.Jobs[0].StatementID)
	must(e)
	if draft.SourceKind != "quickbooks" || draft.State != "draft" || len(draft.Rows) != 2 {
		t.Fatal("Provider evidence bypassed review", draft)
	}
	must(financial.Command(ctx, a, 2, finance.Command{Action: "confirm", StatementID: draft.ID, Revision: draft.Revision, Fingerprint: draft.Fingerprint, Reason: "Verified live fixture provider responses", Reviewed: true}))
	working, e := financial.Page(ctx, a, 2, finance.Query{Key: finance.Key("qbo:sandbox:999", "invoice", "9001")})
	must(e)
	if working.Detail.Status != "reconciled" || *working.Detail.Calculated != "25.00" {
		t.Fatal("Live invoice/payment reconciliation", working.Detail)
	}

	// A second capture of the same scope stays unapplied until reviewed and then
	// supersedes its predecessor without adding the same payment twice.
	payment.Store(80)
	second, err := svc.Request(ctx, a, 2, "qbo-second-capture-fixture", job.Criteria)
	must(err)
	must(svc.ProcessOne(ctx))
	status, e = svc.Page(ctx, a, 2)
	must(e)
	var secondStatement int64
	for _, j := range status.Jobs {
		if j.ID == second.ID {
			secondStatement = j.StatementID
		}
	}
	next, err := financial.Statement(ctx, a, 2, secondStatement)
	must(err)
	before, err := financial.Page(ctx, a, 2, finance.Query{Key: finance.Key("qbo:sandbox:999", "invoice", "9001")})
	must(err)
	if *before.Detail.Calculated != "25.00" {
		t.Fatal("Unreviewed capture changed financial results")
	}
	must(financial.Command(ctx, a, 2, finance.Command{Action: "confirm", StatementID: next.ID, Revision: next.Revision, Fingerprint: next.Fingerprint, Reason: "Reviewed replacement capture of the identical scope", Reviewed: true}))
	after, err := financial.Page(ctx, a, 2, finance.Query{Key: finance.Key("qbo:sandbox:999", "invoice", "9001")})
	must(err)
	if after.Detail.Status != "reconciled" || *after.Detail.Calculated != "20.00" || after.Detail.Paid != "80.00" {
		t.Fatal("Replacement capture duplicated old payments", after.Detail)
	}
	old, err := financial.Statement(ctx, a, 2, draft.ID)
	must(err)
	if !old.Deleted {
		t.Fatal("Superseded capture remains in the working reconciliation")
	}
	var countBefore, countAfter int
	must(db.QueryRow(`SELECT count(*) FROM financial.statement_batches`).Scan(&countBefore))
	providerFailure.Store(true)
	failed, err := svc.Request(ctx, a, 2, "qbo-failed-capture-fixture", job.Criteria)
	must(err)
	if svc.ProcessOne(ctx) == nil {
		t.Fatal("Provider failure accepted as complete capture")
	}
	must(db.QueryRow(`SELECT count(*) FROM financial.statement_batches`).Scan(&countAfter))
	if countBefore != countAfter {
		t.Fatal("Partial provider failure created a financial draft")
	}
	status, e = svc.Page(ctx, a, 2)
	must(e)
	for _, j := range status.Jobs {
		if j.ID == failed.ID && (j.State != "failed" || j.StatementID != 0) {
			t.Fatal("Failed job not retained safely", j)
		}
	}
	providerFailure.Store(false)
	cancelled, err := svc.Request(ctx, a, 2, "qbo-cancel-capture-fixture", job.Criteria)
	must(err)
	must(svc.Cancel(ctx, a, 2, cancelled.ID))
	queriesBefore := queries.Load()
	must(svc.ProcessOne(ctx))
	if queries.Load() != queriesBefore {
		t.Fatal("Cancelled job contacted provider")
	}
	status, e = svc.Page(ctx, a, 0)
	must(e)
	must(svc.Manage(ctx, a, status.Connection.Revision, "alias", "Verified historical company identity for fixture", true))
	mapped, e := financial.Page(ctx, a, 1, finance.Query{})
	must(e)
	if len(mapped.Items) == 0 || mapped.Items[0].Namespace != "qbo:sandbox:999" {
		t.Fatal("Explicit namespace mapping not applied")
	}
	status, e = svc.Page(ctx, a, 0)
	must(e)
	must(svc.Manage(ctx, a, status.Connection.Revision, "alias", "Keep fixture legacy and live namespaces separate", false))
	status, e = svc.Page(ctx, a, 0)
	must(e)
	must(svc.Manage(ctx, a, status.Connection.Revision, "disconnect", "Disconnect fixture without touching provider financial records", false))
	var leaked bool
	must(db.QueryRow(`SELECT EXISTS(SELECT 1 FROM record_audit.events WHERE after_state::text LIKE '%fixture-access-private%' OR after_state::text LIKE '%fixture-refresh-private%' OR after_state::text LIKE '%fixture-secret%')`).Scan(&leaked))
	if leaked {
		t.Fatal("OAuth secret leaked into audit")
	}
	t.Log("QuickBooks verified with local HTTP fixture: browser-bound one-use OAuth, verified realm/environment, encrypted token privacy, refresh rotation, safe read-only capture, idempotent request, reviewed draft, exact invoice/payment allocation, explicit legacy mapping and disconnect")
}
