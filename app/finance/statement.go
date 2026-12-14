package finance

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var NamespacePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:_.-]{2,79}$`)
var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
var StatementColumns = []string{"record_type", "external_id", "document_kind", "document_id", "campaign_id", "currency", "amount", "balance", "transaction_date", "due_date", "number", "reference"}

func ParseStatement(body []byte, campaign int64, namespace, observed string) ([]Observation, error) {
	if !utf8.Valid(body) || len(body) == 0 || len(body) > MaxStatementBytes || !NamespacePattern.MatchString(namespace) || Day(observed) != observed {
		return nil, fmt.Errorf("Choose a valid ledger namespace, statement date and CSV file up to 4 MB.")
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(body, []byte{239, 187, 191})))
	r.ReuseRecord = true
	headers, e := r.Read()
	if e != nil {
		return nil, fmt.Errorf("The CSV header could not be read.")
	}
	columns := map[string]int{}
	allowed := map[string]bool{}
	for _, h := range StatementColumns {
		allowed[h] = true
	}
	for i, h := range headers {
		h = strings.TrimSpace(h)
		if !allowed[h] || columns[h] != 0 {
			return nil, fmt.Errorf("Unknown or duplicate CSV column %q.", h)
		}
		columns[h] = i + 1
	}
	for _, key := range []string{"record_type", "external_id", "currency", "amount"} {
		if columns[key] == 0 {
			return nil, fmt.Errorf("CSV requires %s.", key)
		}
	}
	out := []Observation{}
	seen := map[string]bool{}
	for line := 2; ; line++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("CSV row %d has invalid columns.", line)
		}
		if len(out) >= MaxStatementRows {
			return nil, fmt.Errorf("Use no more than 5,000 statement rows.")
		}
		get := func(key string) string {
			if i := columns[key]; i > 0 {
				return strings.TrimSpace(row[i-1])
			}
			return ""
		}
		kind := get("record_type")
		if kind != "invoice" && kind != "bill" && kind != "payment" && kind != "credit" {
			return nil, fmt.Errorf("Row %d: choose invoice, bill, payment or credit.", line)
		}
		id := get("external_id")
		if id == "" || len(id) > 150 || strings.ContainsAny(id, "\r\n\x00") {
			return nil, fmt.Errorf("Row %d: provide a stable external/application ID up to 150 characters.", line)
		}
		if raw := get("campaign_id"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n != campaign {
				return nil, fmt.Errorf("Row %d belongs to another campaign.", line)
			}
		}
		currency := get("currency")
		if !currencyPattern.MatchString(currency) {
			return nil, fmt.Errorf("Row %d: use an explicit three-letter currency.", line)
		}
		amount := Amount(get("amount"))
		if amount == nil {
			return nil, fmt.Errorf("Row %d: enter a valid exact amount; missing amounts cannot become zero.", line)
		}
		balance := Amount(get("balance"))
		if get("balance") != "" && balance == nil {
			return nil, fmt.Errorf("Row %d: invalid balance.", line)
		}
		date, due := get("transaction_date"), get("due_date")
		if date == "" || Day(date) != date || due != "" && Day(due) != due {
			return nil, fmt.Errorf("Row %d: use valid ISO transaction/due dates.", line)
		}
		if date > observed {
			return nil, fmt.Errorf("Row %d occurs after the statement date.", line)
		}
		targetKind := get("document_kind")
		if targetKind == "" {
			targetKind = "invoice"
		}
		if targetKind != "invoice" && targetKind != "bill" {
			return nil, fmt.Errorf("Row %d: invalid target document kind.", line)
		}
		target := get("document_id")
		if len(target) > 150 {
			return nil, fmt.Errorf("Row %d: target ID too long.", line)
		}
		if kind == "invoice" || kind == "bill" {
			targetKind = kind
			target = ""
		}
		key := Key(namespace, kind, id+":"+targetKind+":"+target)
		if seen[key] {
			return nil, fmt.Errorf("Row %d repeats an application/document identity. Combine a split application or provide distinct external application IDs.", line)
		}
		seen[key] = true
		details, _ := json.Marshal(map[string]any{"reference": Safe(get("reference"), 500), "csv_row": line})
		out = append(out, Observation{ItemKey: key, CampaignID: campaign, SourceCampaignID: campaign, Namespace: namespace, Kind: kind, ExternalID: id, TargetKind: targetKind, TargetID: target, Status: "confirmed", Currency: currency, Amount: amount, Balance: balance, Number: Safe(get("number"), 100), Date: date, Due: due, Observed: observed, Details: details})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("The statement contains no data rows.")
	}
	return out, nil
}
