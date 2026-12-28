package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"gohst/app/models"
	"io"
	"strconv"
	"strings"
)

type FinancialRepository interface {
	Source(context.Context, models.StaffProfile, int64) ([]byte, error)
	Access(context.Context, models.StaffProfile, int64) error
	Input(context.Context, models.StaffProfile, int64, string) (finance.Input, error)
	Draft(context.Context, models.StaffProfile, int64, finance.Statement, models.FlightAsset) (finance.Statement, error)
	Statement(context.Context, models.StaffProfile, int64, int64) (finance.Statement, error)
	Command(context.Context, models.StaffProfile, int64, finance.Command) error
}
type FinancialService struct {
	repo  FinancialRepository
	files DocumentFiles
}

func NewFinancialService(r FinancialRepository, f DocumentFiles) *FinancialService {
	return &FinancialService{r, f}
}
func financialProblem(message string) error {
	return &ValidationError{Fields: map[string]string{"_form": message}}
}
func normalizeFinancial(q finance.Query) (finance.Query, error) {
	if q.Page == 0 {
		q.Page = 1
	}
	if q.State == "" {
		q.State = "all"
	}
	if q.Kind == "" {
		q.Kind = "all"
	}
	q.Search = strings.TrimSpace(q.Search)
	if q.Page < 1 || q.Page > 10000 || len(q.Search) > 150 || strings.ContainsRune(q.Search, 0) || !oneOf(q.Kind, "all", "invoice", "bill") || !oneOf(q.State, "all", "needs_review", "reconciled", "incomplete_history", "balance_variance", "identity_conflict", "unassigned", "balance_not_aligned", "overapplied", "unknown_currency", "unknown_amount", "missing_balance", "movement_conflict") || q.Currency != "" && (len(q.Currency) != 3 || strings.ToUpper(q.Currency) != q.Currency) || q.Fingerprint != "" && !billingHashPatternService(q.Fingerprint) || q.Key != "" && !billingHashPatternService(q.Key) {
		return q, ErrInvalidFilter
	}
	return q, nil
}
func billingHashPatternService(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, e := hex.DecodeString(s)
	return e == nil
}
func (s *FinancialService) Page(ctx context.Context, a models.StaffProfile, c int64, q finance.Query) (finance.Report, error) {
	if !canBrowse(a) {
		return finance.Report{}, ErrForbidden
	}
	if c < 0 {
		return finance.Report{}, ErrNotFound
	}
	q, e := normalizeFinancial(q)
	if e != nil {
		return finance.Report{}, e
	}
	in, e := s.repo.Input(ctx, a, c, q.Key)
	if e != nil {
		return finance.Report{}, notFound(e)
	}
	out := finance.Reconcile(in, q)
	if q.Fingerprint != "" && q.Fingerprint != out.Fingerprint {
		return out, ErrConflict
	}
	if q.Key != "" && out.Detail == nil {
		return out, ErrNotFound
	}
	return out, nil
}
func (s *FinancialService) Preview(ctx context.Context, a models.StaffProfile, c int64, name string, body io.Reader, namespace, observed, key string, complete bool) (finance.Statement, error) {
	var out finance.Statement
	if !canBrowse(a) {
		return out, ErrForbidden
	}
	if c <= 0 || !noteRequestKey.MatchString(key) {
		return out, ErrInvalidFilter
	}
	if e := s.repo.Access(ctx, a, c); e != nil {
		return out, notFound(e)
	}
	raw, e := io.ReadAll(io.LimitReader(body, finance.MaxStatementBytes+1))
	if e != nil {
		return out, e
	}
	namespace = strings.TrimSpace(namespace)
	rows, e := finance.ParseStatement(raw, c, namespace, observed)
	if e != nil {
		return out, financialProblem(e.Error())
	}
	if s.files == nil {
		return out, financialProblem("Statement evidence storage is unavailable.")
	}
	hash := sha256.Sum256(raw)
	out = finance.Statement{CampaignID: c, Namespace: namespace, Observed: observed, Complete: complete, Rows: rows, FileDigest: hex.EncodeToString(hash[:]), RequestKey: key}
	file, e := s.files.Put(ctx, name, bytes.NewReader(raw))
	if e != nil {
		return out, financialProblem(e.Error())
	}
	if file.Digest != out.FileDigest {
		return out, ErrConflict
	}
	return s.repo.Draft(ctx, a, c, out, file)
}
func (s *FinancialService) Statement(ctx context.Context, a models.StaffProfile, c, id int64) (finance.Statement, error) {
	if !canBrowse(a) {
		return finance.Statement{}, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return finance.Statement{}, ErrNotFound
	}
	v, e := s.repo.Statement(ctx, a, c, id)
	return v, notFound(e)
}
func (s *FinancialService) Command(ctx context.Context, a models.StaffProfile, c int64, v finance.Command) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	v.Reason = strings.TrimSpace(v.Reason)
	if c <= 0 || v.Revision < 0 || len(v.Reason) < 3 || len(v.Reason) > 1000 || !oneOf(v.Action, "confirm", "cancel", "exclude", "restore", "review") {
		return ErrInvalidFilter
	}
	if v.Action == "confirm" && !v.Reviewed {
		return financialProblem("Confirm that you reviewed every validated statement row before applying evidence.")
	}
	if v.Action == "review" {
		if !billingHashPatternService(v.Key) || !billingHashPatternService(v.Fingerprint) || !oneOf(v.State, "accepted", "disputed", "follow_up") {
			return ErrInvalidFilter
		}
	} else if v.StatementID <= 0 || v.Revision <= 0 || !billingHashPatternService(v.Fingerprint) {
		return ErrInvalidFilter
	}
	return notFound(s.repo.Command(ctx, a, c, v))
}
func (s *FinancialService) CSV(ctx context.Context, a models.StaffProfile, c int64, q finance.Query, expected string) ([]byte, error) {
	if !billingHashPatternService(expected) {
		return nil, ErrInvalidFilter
	}
	q.Fingerprint = expected
	q.Page = 1
	report, e := s.Page(ctx, a, c, q)
	if e != nil {
		return nil, e
	}
	out := report
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"namespace", "kind", "provider_id", "number", "currency", "document_amount", "reported_balance", "supplied_payments", "supplied_credits", "calculated_balance", "difference", "observed_on", "complete_through", "status", "source_snapshot", "evidence_fingerprint"})
	for _, d := range out.Matching {
		money := func(s *string) string {
			if s == nil {
				return "Unknown"
			}
			return *s
		}
		w.Write([]string{billingCSVText(d.Namespace), d.Kind, billingCSVText(d.ExternalID), billingCSVText(d.Number), d.Currency, money(d.Amount), money(d.Reported), d.Paid, d.Credits, money(d.Calculated), money(d.Difference), d.Observed, d.Coverage, d.Status, strconv.FormatInt(out.SnapshotID, 10), d.Fingerprint})
	}
	w.Flush()
	return b.Bytes(), w.Error()
}
func StatementTemplate(c int64) []byte {
	return []byte(strings.Join(finance.StatementColumns, ",") + "\ninvoice,PROVIDER-INVOICE-ID,invoice,," + fmt.Sprint(c) + ",USD,100.00,25.00,2026-12-01,2026-12-31,INV-EXAMPLE,Replace this example with your actual invoice\npayment,UNIQUE-APPLICATION-ID,invoice,PROVIDER-INVOICE-ID," + fmt.Sprint(c) + ",USD,75.00,,2026-12-10,,,Replace this example with actual applied payment evidence\n")
}

func (s *FinancialService) Source(ctx context.Context, a models.StaffProfile, id int64) ([]byte, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if id <= 0 {
		return nil, ErrNotFound
	}
	b, e := s.repo.Source(ctx, a, id)
	return b, notFound(e)
}

// Read-only provider captures use the same document-backed review/confirm path.
func (s *FinancialService) PreviewCapture(ctx context.Context, a models.StaffProfile, c int64, rows []finance.Observation, raw []byte, namespace, observed, key string, complete bool, scope json.RawMessage) (finance.Statement, error) {
	v := finance.Statement{}
	if !canBrowse(a) {
		return v, ErrForbidden
	}
	if c <= 0 || !noteRequestKey.MatchString(key) || !finance.NamespacePattern.MatchString(namespace) || finance.Day(observed) != observed || len(raw) == 0 || len(raw) > 16<<20 || len(rows) == 0 || len(rows) > finance.MaxStatementRows {
		return v, ErrInvalidFilter
	}
	if e := s.repo.Access(ctx, a, c); e != nil {
		return v, e
	}
	hash := sha256.Sum256(raw)
	for i := range rows {
		rows[i].CampaignID = c
		rows[i].SourceCampaignID = c
		rows[i].Namespace = namespace
		if rows[i].TargetKind == "" {
			rows[i].TargetKind = "invoice"
		}
	}
	file, e := s.files.Put(ctx, "quickbooks-capture.json", bytes.NewReader(raw))
	if e != nil {
		return v, e
	}
	v = finance.Statement{CampaignID: c, Namespace: namespace, Observed: observed, Complete: complete, Rows: rows, FileDigest: hex.EncodeToString(hash[:]), RequestKey: key, SourceKind: "quickbooks", ScopeHash: finance.Hash(scope), CaptureScope: scope}
	return s.repo.Draft(ctx, a, c, v, file)
}
