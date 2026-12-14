package quickbooks

import (
	"context"
	"encoding/json"
	"gohst/app/issuance"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestIssuanceTransportClassificationDoesNotRetry(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		body, state string
		numbering   bool
	}{
		{"validation", 400, `{"Fault":{"type":"ValidationFault","Error":[{"code":"2020"}]}}`, "rejected", true},
		{"duplicate_number", 400, `{"Fault":{"type":"ValidationFault","Error":[{"code":"6140"}]}}`, "uncertain", true},
		{"duplicate_request", 400, `{"Fault":{"type":"ValidationFault","Error":[{"code":"600"}]}}`, "uncertain", true},
		{"throttle", 429, `{"Fault":{"type":"SystemFault"}}`, "uncertain", true},
		{"server_error", 500, `{"Fault":{"type":"SystemFault"}}`, "uncertain", true},
		{"json_array", 200, `[]`, "uncertain", true},
		{"json_null", 200, `null`, "uncertain", true},
		{"malformed", 200, `<html>Unexpected response</html>`, "uncertain", true},
		{"identity_mismatch", 200, `{"Invoice":{"Id":"123","DocNumber":"OTHER"}}`, "uncertain", true},
		{"redirect", 302, `{}`, "uncertain", true},
		{"numbering_changed", 200, `{}`, "blocked", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, redirects atomic.Int64
			const body = `{"DocNumber":"I-1","PrivateNote":"frozen-marker","TxnDate":"2027-01-01","DueDate":"2027-01-01","CustomerRef":{"value":"10"},"CurrencyRef":{"value":"USD"},"Line":[]}`
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirect-target" {
					redirects.Add(1)
					w.WriteHeader(200)
					return
				}
				if r.Method == "GET" {
					if r.URL.Path == "/v3/company/999/companyinfo/999" {
						io.WriteString(w, `{"CompanyInfo":{"Country":"US"}}`)
					} else if tc.numbering {
						io.WriteString(w, `{"Preferences":{"CurrencyPrefs":{"HomeCurrency":{"value":"USD"}},"SalesFormsPrefs":{"CustomTxnNumbers":true}}}`)
					} else {
						io.WriteString(w, `{"Preferences":{"CurrencyPrefs":{"HomeCurrency":{"value":"USD"}},"SalesFormsPrefs":{"CustomTxnNumbers":false}}}`)
					}
					return
				}
				posts.Add(1)
				raw, _ := io.ReadAll(r.Body)
				if string(raw) != body || r.URL.Query().Get("requestid") != "fixture-stable-key" {
					t.Error("Frozen request identity/body changed")
				}
				if tc.status == 302 {
					w.Header().Set("Location", "/redirect-target")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client := NewClient()
			client.APIURL = server.URL
			out := client.CreateIssuance(context.Background(), Connection{Realm: "999", Environment: "sandbox"}, "fixture-token", issuance.Document{Kind: "invoice", Number: "I-1", RequestID: "fixture-stable-key", Payload: []byte(body)})
			if len(out.Body) > 0 {
				var retained map[string]any
				if json.Unmarshal(out.Body, &retained) != nil || retained == nil {
					t.Fatal("Non-object provider data escaped safe failure metadata")
				}
			}
			if out.State != tc.state {
				t.Fatalf("State %s; want %s", out.State, tc.state)
			}
			want := int64(1)
			if !tc.numbering {
				want = 0
			}
			if posts.Load() != want || redirects.Load() != 0 {
				t.Fatal("Unexpected retry/redirect/unguarded POST", posts.Load(), redirects.Load())
			}
		})
	}
}
