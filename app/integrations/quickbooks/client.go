package quickbooks

import (
	"context"
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

const AuthorizationURL = "https://appcenter.intuit.com/connect/oauth2"

var IDPattern = regexp.MustCompile(`^[1-9][0-9]{0,24}$`)

type Client struct {
	HTTP                        *http.Client
	TokenURL, RevokeURL, APIURL string
}

func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}, TokenURL: "https://oauth.platform.intuit.com/oauth2/v1/tokens/bearer", RevokeURL: "https://developer.api.intuit.com/v2/oauth2/tokens/revoke"}
}
func (c *Client) Exchange(ctx context.Context, config Config, values url.Values) (Tokens, error) {
	var t Tokens
	request, e := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenURL, strings.NewReader(values.Encode()))
	if e != nil {
		return t, fmt.Errorf("QuickBooks token request could not be prepared")
	}
	request.SetBasicAuth(config.ClientID, config.ClientSecret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, e := c.HTTP.Do(request)
	if e != nil {
		return t, fmt.Errorf("QuickBooks authorization transport failed; reconnect before retrying")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return t, fmt.Errorf("QuickBooks authorization rejected (HTTP %d); reconnect or check app settings", response.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, 65537))
	if e != nil || len(raw) > 65536 || json.Unmarshal(raw, &t) != nil || t.Access == "" || t.Refresh == "" || t.Expires <= 0 || t.RefreshExpires <= 0 {
		return t, fmt.Errorf("QuickBooks returned invalid token metadata")
	}
	return t, nil
}
func (c *Client) Revoke(ctx context.Context, config Config, token string) error {
	raw, _ := json.Marshal(map[string]string{"token": token})
	r, e := http.NewRequestWithContext(ctx, http.MethodPost, c.RevokeURL, strings.NewReader(string(raw)))
	if e != nil {
		return e
	}
	r.SetBasicAuth(config.ClientID, config.ClientSecret)
	r.Header.Set("Content-Type", "application/json")
	resp, e := c.HTTP.Do(r)
	if e != nil {
		return fmt.Errorf("Provider revocation could not be verified")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("Provider revocation could not be verified")
	}
	return nil
}
func (c *Client) apiBase(environment string) string {
	if c.APIURL != "" {
		return strings.TrimRight(c.APIURL, "/")
	}
	if environment == "sandbox" {
		return "https://sandbox-quickbooks.api.intuit.com"
	}
	return "https://quickbooks.api.intuit.com"
}
func (c *Client) get(ctx context.Context, connection Connection, token, path string) ([]byte, error) {
	if !IDPattern.MatchString(connection.Realm) {
		return nil, fmt.Errorf("Invalid QuickBooks company identity")
	}
	r, e := http.NewRequestWithContext(ctx, http.MethodGet, c.apiBase(connection.Environment)+"/v3/company/"+connection.Realm+path, nil)
	if e != nil {
		return nil, e
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Accept", "application/json")
	resp, e := c.HTTP.Do(r)
	if e != nil {
		return nil, fmt.Errorf("QuickBooks read could not complete; no partial capture was applied")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("QuickBooks read rejected (HTTP %d); no partial capture was applied", resp.StatusCode)
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 16<<20+1))
	if e != nil || len(raw) > 16<<20 {
		return nil, fmt.Errorf("QuickBooks response exceeds the capture bound")
	}
	return raw, nil
}
func (c *Client) Company(ctx context.Context, connection Connection, token string) (string, error) {
	raw, e := c.get(ctx, connection, token, "/companyinfo/"+connection.Realm)
	if e != nil {
		return "", e
	}
	var body struct {
		Info struct {
			Name string `json:"CompanyName"`
		} `json:"CompanyInfo"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Info.Name == "" {
		return "", fmt.Errorf("QuickBooks company could not be verified")
	}
	return finance.Safe(body.Info.Name, 200), nil
}
func object(v any) map[string]any { x, _ := v.(map[string]any); return x }
func array(v any) []any           { x, _ := v.([]any); return x }
func decode(raw []byte) (map[string]any, error) {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	var m map[string]any
	e := d.Decode(&m)
	return m, e
}
func currency(m map[string]any) string { return finance.Text(object(m["CurrencyRef"])["value"]) }
func targetSet(criteria Criteria) map[string]bool {
	out := map[string]bool{}
	for _, id := range criteria.Invoices {
		out["Invoice:"+id] = true
	}
	for _, id := range criteria.Bills {
		out["Bill:"+id] = true
	}
	return out
}

// Retain only selected documents and their explicitly linked applications.
func (c *Client) Capture(ctx context.Context, connection Connection, token string, criteria Criteria, alive func() error) (Capture, error) {
	out := Capture{Rows: []finance.Observation{}, Observed: time.Now().UTC().Format("2006-01-02")}
	selected := targetSet(criteria)
	type piece struct {
		Entity       string            `json:"entity"`
		Query        string            `json:"query"`
		ProviderTime string            `json:"provider_time"`
		Records      []json.RawMessage `json:"records"`
		Other        int               `json:"unrelated_records_not_captured"`
	}
	pieces := []piece{}
	found := map[string]bool{}
	namespace := connection.Namespace()
	count := 0
	for _, kind := range []string{"Invoice", "Bill", "Payment", "BillPayment", "CreditMemo", "VendorCredit"} {
		ids := criteria.Invoices
		if kind == "Bill" {
			ids = criteria.Bills
		}
		if (kind == "Invoice" || kind == "Bill") && len(ids) == 0 {
			continue
		}
		for page := 0; page < 20; page++ {
			if e := alive(); e != nil {
				return out, e
			}
			query := "select * from " + kind
			if kind == "Invoice" || kind == "Bill" {
				quoted := []string{}
				for _, id := range ids {
					if !IDPattern.MatchString(id) {
						return out, fmt.Errorf("Invalid provider document ID")
					}
					quoted = append(quoted, "'"+id+"'")
				}
				query += " where Id in (" + strings.Join(quoted, ",") + ")"
			} else {
				query += " where TxnDate >= '" + criteria.From + "' and TxnDate <= '" + criteria.Until + "'"
			}
			query += fmt.Sprintf(" startposition %d maxresults 1000", page*1000+1)
			raw, e := c.get(ctx, connection, token, "/query?query="+url.QueryEscape(query))
			if e != nil {
				return out, e
			}
			body, e := decode(raw)
			if e != nil || body["Fault"] != nil {
				return out, fmt.Errorf("QuickBooks returned an invalid/faulted query response")
			}
			records := array(object(body["QueryResponse"])[kind])
			p := piece{Entity: kind, Query: query, ProviderTime: finance.Text(body["time"]), Records: []json.RawMessage{}}
			for _, record := range records {
				m := object(record)
				id := finance.Text(m["Id"])
				if !IDPattern.MatchString(id) {
					return out, fmt.Errorf("Provider response lacks a stable transaction identity")
				}
				related := selected[kind+":"+id]
				if kind != "Invoice" && kind != "Bill" {
					for _, line := range array(m["Line"]) {
						for _, linked := range array(object(line)["LinkedTxn"]) {
							l := object(linked)
							if selected[finance.Text(l["TxnType"])+":"+finance.Text(l["TxnId"])] {
								related = true
							}
						}
					}
					for _, linked := range array(m["LinkedTxn"]) {
						l := object(linked)
						if selected[finance.Text(l["TxnType"])+":"+finance.Text(l["TxnId"])] {
							related = true
						}
					}
				}
				if !related {
					p.Other++
					continue
				}
				serialized, _ := json.Marshal(m)
				p.Records = append(p.Records, serialized)
				found[kind+":"+id] = true
				if kind == "Invoice" || kind == "Bill" {
					observedKind := strings.ToLower(kind)
					out.Rows = append(out.Rows, finance.Observation{ItemKey: finance.Key(namespace, observedKind, id), Namespace: namespace, Kind: observedKind, ExternalID: id, TargetKind: observedKind, Status: "confirmed", Number: finance.Safe(finance.Text(m["DocNumber"]), 100), Currency: currency(m), Amount: finance.Amount(m["TotalAmt"]), Balance: finance.Amount(m["Balance"]), Date: finance.Day(finance.Text(m["TxnDate"])), Due: finance.Day(finance.Text(m["DueDate"])), Observed: out.Observed, Details: json.RawMessage(`{"source":"live QuickBooks document capture"}`)})
				} else {
					out.Rows = append(out.Rows, paymentRows(m, kind, namespace, out.Observed, selected)...)
				}
				count++
				if len(out.Rows) > finance.MaxStatementRows || count > 5000 {
					return out, fmt.Errorf("Capture exceeds 5,000 related records; narrow the document/date scope")
				}
			}
			pieces = append(pieces, p)
			if len(records) < 1000 {
				break
			}
			if page == 19 {
				return out, fmt.Errorf("More than 20,000 provider records match a transaction type; narrow dates before capturing")
			}
		}
	}
	for key := range selected {
		if !found[key] {
			parts := strings.SplitN(key, ":", 2)
			out.Rows = append(out.Rows, finance.Observation{ItemKey: "missing:" + key, Kind: strings.ToLower(parts[0]), Namespace: namespace, TargetKind: strings.ToLower(parts[0]), Status: "missing_provider_document", ExternalID: parts[1], Number: parts[1], Observed: out.Observed, Problem: "Selected document was not returned by this connected company. Earlier evidence is retained; absence is not a deletion or zero balance.", Details: json.RawMessage(`{}`)})
		}
	}
	payload := map[string]any{"source": "QuickBooks read-only capture", "realm_id": connection.Realm, "environment": connection.Environment, "scope": criteria, "captured_at": time.Now().UTC(), "responses": pieces}
	raw, e := json.Marshal(payload)
	if e != nil || len(raw) > 16<<20 {
		return out, fmt.Errorf("Related provider evidence exceeds 16 MB; narrow the capture scope")
	}
	out.Body = raw
	return out, nil
}
func paymentRows(m map[string]any, kind, namespace, observed string, selected map[string]bool) []finance.Observation {
	id := finance.Text(m["Id"])
	baseKind := "payment"
	if kind == "CreditMemo" || kind == "VendorCredit" {
		baseKind = "credit"
	}
	out := []finance.Observation{}
	totals := map[string]*big.Rat{}
	uncertain := map[string]bool{}
	anyCreditLink := false
	for _, line := range array(m["Line"]) {
		l := object(line)
		targets := []string{}
		links := map[string]bool{}
		creditLinked := false
		for _, link := range array(l["LinkedTxn"]) {
			v := object(link)
			typ, tid := finance.Text(v["TxnType"]), finance.Text(v["TxnId"])
			if !links[typ+":"+tid] && selected[typ+":"+tid] {
				targets = append(targets, typ+":"+tid)
			}
			links[typ+":"+tid] = true
			if typ == "CreditMemo" || typ == "VendorCredit" {
				creditLinked = true
				anyCreditLink = true
			}
		}
		value := finance.Amount(l["Amount"])
		if len(targets) != 1 || len(links) != 1 || creditLinked || baseKind == "credit" {
			for _, target := range targets {
				uncertain[target] = true
			}
			continue
		}
		var n *big.Rat
		ok := false
		if value != nil {
			n, ok = finance.Number(*value)
		}
		if !ok {
			uncertain[targets[0]] = true
			continue
		}
		if totals[targets[0]] == nil {
			totals[targets[0]] = new(big.Rat)
		}
		totals[targets[0]].Add(totals[targets[0]], n)
	}
	// Credits on another line can reduce actual cash even when an invoice line
	// appears individually unambiguous. Keep the entire transaction unresolved.
	if anyCreditLink {
		for key := range totals {
			uncertain[key] = true
		}
	}
	keys := []string{}
	for key := range totals {
		keys = append(keys, key)
	}
	for key := range uncertain {
		if totals[key] == nil {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, target := range keys {
		parts := strings.SplitN(target, ":", 2)
		v := finance.Observation{ItemKey: finance.Key(namespace, baseKind, kind+":"+id+":"+target), Namespace: namespace, Kind: baseKind, ExternalID: kind + ":" + id + ":" + target, TargetKind: strings.ToLower(parts[0]), TargetID: parts[1], Status: "confirmed", Currency: currency(m), Date: finance.Day(finance.Text(m["TxnDate"])), Observed: observed, Details: json.RawMessage(`{"source":"explicit provider line application"}`)}
		if uncertain[target] {
			v.Status = "unresolved_application"
			v.Problem = "Multiple document/credit links or an unknown line amount prevent an exact application. No allocation was guessed."
		} else {
			amount := finance.Exact(totals[target])
			v.Amount = &amount
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		targetKind := "invoice"
		if kind == "BillPayment" || kind == "VendorCredit" {
			targetKind = "bill"
		}
		out = append(out, finance.Observation{ItemKey: finance.Key(namespace, baseKind, kind+":"+id), Namespace: namespace, Kind: baseKind, ExternalID: kind + ":" + id, TargetKind: targetKind, Status: "unresolved_application", Currency: currency(m), Amount: finance.Amount(m["TotalAmt"]), Date: finance.Day(finance.Text(m["TxnDate"])), Observed: observed, Problem: "Provider entity retained without an exact supported document application; total was not treated as applied cash or credit.", Details: json.RawMessage(`{}`)})
	}
	return out
}
