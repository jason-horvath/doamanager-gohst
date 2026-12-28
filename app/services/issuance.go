package services

import (
	"context"
	"encoding/json"
	"gohst/app/finance"
	"gohst/app/issuance"
	"gohst/app/models"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

type IssuanceGateway interface {
	Current(context.Context, models.StaffProfile) (issuance.Connection, error)
	Verify(context.Context, models.StaffProfile, issuance.Batch) (issuance.Check, error)
	Lookup(context.Context, models.StaffProfile, issuance.Document, string) (issuance.Result, error)
	Create(context.Context, models.StaffProfile, issuance.Document) issuance.Result
}
type IssuanceRepository interface {
	Input(context.Context, models.StaffProfile, int64, issuance.Connection) (issuance.Input, error)
	History(context.Context, models.StaffProfile, int64) ([]issuance.Batch, error)
	SaveMapping(context.Context, models.StaffProfile, int64, issuance.Connection, issuance.Command) error
	Draft(context.Context, models.StaffProfile, int64, issuance.Connection, issuance.Command) (int64, error)
	Batch(context.Context, models.StaffProfile, int64, int64, bool) (issuance.Batch, error)
	Document(context.Context, models.StaffProfile, int64, int64) (issuance.Document, error)
	Attempt(context.Context, models.StaffProfile, int64, int64, int64) (json.RawMessage, error)
	SaveCheck(context.Context, models.StaffProfile, int64, int64, int64, issuance.Connection, issuance.Check) error
	Approve(context.Context, models.StaffProfile, int64, int64, issuance.Connection, issuance.Command) error
	Cancel(context.Context, models.StaffProfile, int64, int64, issuance.Command) error
	QueueAgain(context.Context, models.StaffProfile, int64, int64, issuance.Connection, issuance.Command) error
	RecordLookup(context.Context, models.StaffProfile, int64, issuance.Document, issuance.Result, string) error
	Claim(context.Context) (issuance.Document, error)
	BeginDispatch(context.Context, issuance.Document) error
	Finish(context.Context, issuance.Document, issuance.Result, string) error
}
type IssuanceService struct {
	repo    IssuanceRepository
	gateway IssuanceGateway
}

func NewIssuanceService(r IssuanceRepository, g IssuanceGateway) *IssuanceService {
	return &IssuanceService{r, g}
}
func (s *IssuanceService) Page(ctx context.Context, a models.StaffProfile, c int64, q issuance.Query) (issuance.Preview, error) {
	if !canBrowse(a) {
		return issuance.Preview{}, ErrForbidden
	}
	if c <= 0 {
		return issuance.Preview{}, ErrNotFound
	}
	if _, e := issuance.ValidateQuery(q); e != nil {
		return issuance.Preview{}, ErrInvalidFilter
	}
	co, e := s.gateway.Current(ctx, a)
	if e != nil {
		return issuance.Preview{}, e
	}
	in, e := s.repo.Input(ctx, a, c, co)
	if e != nil {
		return issuance.Preview{}, notFound(e)
	}
	p, e := issuance.Build(in, q)
	if e != nil {
		return p, financialProblem(e.Error())
	}
	p.Batches, e = s.repo.History(ctx, a, c)
	return p, e
}
func validateIssuanceCommand(a models.StaffProfile, c int64, cmd issuance.Command) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if c <= 0 || len(strings.TrimSpace(cmd.Reason)) < 3 || len(cmd.Reason) > 1000 || !utf8.ValidString(cmd.Reason) || strings.ContainsRune(cmd.Reason, 0) {
		return ErrInvalidFilter
	}
	return nil
}
func validateIssuanceMapping(m *issuance.Mapping) error {
	if m == nil || m.Revision < 0 || len(m.Vendors) > 1000 || !issuance.Prefix.MatchString(m.InvoicePrefix) || !issuance.Prefix.MatchString(m.BillPrefix) || m.InvoiceStart < 0 || m.BillStart < 0 || m.InvoiceStart > 999999999 || m.BillStart > 999999999 {
		return ErrInvalidFilter
	}
	if m.AdvertiserField != "" && m.AdvertiserField == m.FlightField {
		return ErrInvalidFilter
	}
	for _, id := range []string{m.AdvertiserField, m.FlightField, m.BillInvoicesField} {
		if id != "" && id != "1" && id != "2" && id != "3" {
			return ErrInvalidFilter
		}
	}
	if len([]rune(m.AdvertiserValue)) > 31 || !utf8.ValidString(m.AdvertiserValue) {
		return ErrInvalidFilter
	}
	for _, v := range []string{m.Customer, m.StaticItem, m.DigitalItem, m.GenericItem, m.InstallItem, m.ProductionItem, m.MediaAccount, m.ProductionAccount, m.Term} {
		if v != "" && !issuance.NumberID.MatchString(v) {
			return ErrInvalidFilter
		}
	}
	for k, v := range m.Vendors {
		if k <= 0 || v != "" && !issuance.NumberID.MatchString(v) {
			return ErrInvalidFilter
		}
	}
	if m.Email != "" {
		v, e := mail.ParseAddress(m.Email)
		if e != nil || v.Address != m.Email || len(m.Email) > 254 {
			return ErrInvalidFilter
		}
	}
	return nil
}
func (s *IssuanceService) Prepare(ctx context.Context, a models.StaffProfile, c int64, cmd issuance.Command) (int64, error) {
	if e := validateIssuanceCommand(a, c, cmd); e != nil {
		return 0, e
	}
	if !billingHashPatternService(cmd.Fingerprint) {
		return 0, ErrInvalidFilter
	}
	co, e := s.gateway.Current(ctx, a)
	if e != nil {
		return 0, e
	}
	if !co.Ready {
		return 0, financialProblem("Connect the intended QuickBooks company before preparing a posting draft.")
	}
	if cmd.Action == "mapping" {
		if e = validateIssuanceMapping(cmd.Mapping); e != nil {
			return 0, e
		}
		if cmd.Mapping.Namespace != co.Namespace() {
			return 0, ErrConflict
		}
		return 0, s.repo.SaveMapping(ctx, a, c, co, cmd)
	}
	if cmd.Action != "draft" || !noteRequestKey.MatchString(cmd.RequestKey) || len(cmd.Selection) > issuance.MaxDocuments || cmd.AllMatching && len(cmd.Selection) > 0 {
		return 0, ErrInvalidFilter
	}
	if _, e = issuance.ValidateQuery(cmd.Query); e != nil {
		return 0, ErrInvalidFilter
	}
	for _, key := range cmd.Selection {
		if !billingHashPatternService(key) {
			return 0, ErrInvalidFilter
		}
	}
	id, e := s.repo.Draft(ctx, a, c, co, cmd)
	return id, notFound(e)
}
func (s *IssuanceService) Batch(ctx context.Context, a models.StaffProfile, c, b int64) (issuance.Batch, error) {
	if !canBrowse(a) {
		return issuance.Batch{}, ErrForbidden
	}
	if c <= 0 || b <= 0 {
		return issuance.Batch{}, ErrNotFound
	}
	packet, e := s.repo.Batch(ctx, a, c, b, false)
	if e != nil {
		return packet, notFound(e)
	}
	co, e := s.gateway.Current(ctx, a)
	if e != nil {
		return packet, e
	}
	in, e := s.repo.Input(ctx, a, c, co)
	if e != nil {
		return packet, e
	}
	p, e := issuance.Build(in, issuance.Query{})
	if e != nil {
		return packet, e
	}
	packet.CurrentChanged = p.InputHash != packet.InputHash
	return packet, nil
}
func (s *IssuanceService) Status(ctx context.Context, a models.StaffProfile, c, b int64) (issuance.Batch, error) {
	if !canBrowse(a) {
		return issuance.Batch{}, ErrForbidden
	}
	if c <= 0 || b <= 0 {
		return issuance.Batch{}, ErrNotFound
	}
	v, e := s.repo.Batch(ctx, a, c, b, false)
	return v, notFound(e)
}
func (s *IssuanceService) Document(ctx context.Context, a models.StaffProfile, c, d int64) (issuance.Document, error) {
	if !canBrowse(a) {
		return issuance.Document{}, ErrForbidden
	}
	if c <= 0 || d <= 0 {
		return issuance.Document{}, ErrNotFound
	}
	v, e := s.repo.Document(ctx, a, c, d)
	return v, notFound(e)
}
func (s *IssuanceService) Attempt(ctx context.Context, a models.StaffProfile, c, d, id int64) (json.RawMessage, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if c <= 0 || d <= 0 || id <= 0 {
		return nil, ErrNotFound
	}
	raw, e := s.repo.Attempt(ctx, a, c, d, id)
	return raw, notFound(e)
}
func (s *IssuanceService) Command(ctx context.Context, a models.StaffProfile, c, b int64, cmd issuance.Command) error {
	if e := validateIssuanceCommand(a, c, cmd); e != nil {
		return e
	}
	if b <= 0 || cmd.Revision <= 0 {
		return ErrInvalidFilter
	}
	switch cmd.Action {
	case "verify", "approve", "cancel", "recover", "resume":
	default:
		return ErrInvalidFilter
	}
	if cmd.Action == "cancel" {
		return notFound(s.repo.Cancel(ctx, a, c, b, cmd))
	}
	co, e := s.gateway.Current(ctx, a)
	if e != nil {
		return e
	}
	packet, e := s.repo.Batch(ctx, a, c, b, cmd.Action == "verify")
	if e != nil {
		return notFound(e)
	}
	if packet.Revision != cmd.Revision || !co.Ready || packet.Connection.Namespace() != co.Namespace() || packet.Connection.Signature != co.Signature {
		return ErrConflict
	}
	if cmd.Action == "verify" {
		verifyCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		check, e := s.gateway.Verify(verifyCtx, a, packet)
		cancel()
		if e != nil {
			check = issuance.Check{Passed: false, Digest: issuance.Digest(packet.Documents), Issues: []string{finance.Safe(e.Error(), 1000)}}
		}
		return s.repo.SaveCheck(ctx, a, c, b, packet.Revision, co, check)
	}
	if cmd.Action == "approve" {
		if !cmd.Reviewed {
			return financialProblem("Review the frozen company, document payloads, totals and recent provider check before approval.")
		}
		return s.repo.Approve(ctx, a, c, b, co, cmd)
	}
	if cmd.DocumentID <= 0 || cmd.DocumentRevision <= 0 {
		return ErrInvalidFilter
	}
	if cmd.Action == "resume" {
		if !cmd.Reviewed {
			return financialProblem("Explicitly review and authorize the remaining exact frozen request before replay/resume.")
		}
		return s.repo.QueueAgain(ctx, a, c, b, co, cmd)
	}
	d, e := s.repo.Document(ctx, a, c, cmd.DocumentID)
	if e != nil {
		return notFound(e)
	}
	if d.BatchID != b || d.Revision != cmd.DocumentRevision || oneOf(d.State, "accepted", "cancelled", "checking", "sending") {
		return ErrConflict
	}
	if cmd.ProviderID != "" && !issuance.NumberID.MatchString(cmd.ProviderID) {
		return ErrInvalidFilter
	}
	result, e := s.gateway.Lookup(ctx, a, d, cmd.ProviderID)
	if e != nil {
		result = issuance.Result{State: "uncertain", Message: finance.Safe(e.Error(), 1000)}
	}
	return s.repo.RecordLookup(ctx, a, c, d, result, cmd.Reason)
}
func (s *IssuanceService) ProcessOne(ctx context.Context) error {
	d, e := s.repo.Claim(ctx)
	if e != nil || d.ID == 0 {
		return e
	}
	work, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	a := models.StaffProfile{ID: d.ActorID, AuthVersion: d.AuthVersion, Role: "admin"}
	// A lookup is always read-only. A found exact document is recovered before
	// another POST; a conflicting number never becomes an overwrite.
	found, e := s.gateway.Lookup(work, a, d, "")
	if e != nil {
		return s.repo.Finish(ctx, d, issuance.Result{State: "blocked", Message: finance.Safe(e.Error(), 1000)}, "preflight")
	}
	if found.State == "accepted" {
		return s.repo.Finish(ctx, d, found, "recovered_before_post")
	}
	if !found.LookupEmpty {
		state := "blocked"
		if d.FirstIntent != nil {
			state = "uncertain"
		}
		found.State = state
		return s.repo.Finish(ctx, d, found, "number_collision")
	}
	if e = s.repo.BeginDispatch(work, d); e != nil {
		return s.repo.Finish(ctx, d, issuance.Result{State: "blocked", Message: finance.Safe(e.Error(), 1000)}, "blocked_before_post")
	}
	result := s.gateway.Create(work, a, d)
	return s.repo.Finish(ctx, d, result, "provider_create")
}
func (s *IssuanceService) Run(ctx context.Context) {
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if e := s.ProcessOne(ctx); e != nil {
				slog.Warn("Issuance worker requires review", "error", e)
			}
		}
	}
}
