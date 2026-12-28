package services

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"gohst/app/billingprep"
	"gohst/app/models"
	"strconv"
	"strings"
	"unicode/utf8"
)

type BillingPreparationRepository interface {
	Input(context.Context, models.StaffProfile, int64) (billingprep.Input, error)
	Command(context.Context, models.StaffProfile, int64, billingprep.Command) error
	Source(context.Context, models.StaffProfile, int64, int64) ([]byte, error)
}
type BillingPreparationService struct{ repo BillingPreparationRepository }

func NewBillingPreparationService(r BillingPreparationRepository) *BillingPreparationService {
	return &BillingPreparationService{r}
}
func (s *BillingPreparationService) Page(ctx context.Context, a models.StaffProfile, c int64, q billingprep.Query) (billingprep.Report, error) {
	if !canBrowse(a) {
		return billingprep.Report{}, ErrForbidden
	}
	if c <= 0 {
		return billingprep.Report{}, ErrNotFound
	}
	if _, e := billingprep.ValidateQuery(q); e != nil {
		return billingprep.Report{}, ErrInvalidFilter
	}
	in, e := s.repo.Input(ctx, a, c)
	if e != nil {
		return billingprep.Report{}, notFound(e)
	}
	v, e := billingprep.Build(in, q)
	if e != nil {
		return v, financialProblem(e.Error())
	}
	return v, nil
}
func (s *BillingPreparationService) Command(ctx context.Context, a models.StaffProfile, c int64, cmd billingprep.Command) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if c <= 0 || !billingHashPatternService(cmd.Fingerprint) || len(cmd.Reason) < 3 || len(cmd.Reason) > 1000 || !utf8.ValidString(cmd.Reason) {
		return ErrInvalidFilter
	}
	validText := func(v string, max int) bool {
		return len(v) <= max && utf8.ValidString(v) && !strings.ContainsRune(v, 0)
	}
	if !oneOf(cmd.Action, "profile", "cells", "copy_below") || len(cmd.Edits) > 1000 || !validText(cmd.Value, 1000) {
		return ErrInvalidFilter
	}
	if _, e := billingprep.ValidateQuery(cmd.Query); e != nil {
		return ErrInvalidFilter
	}
	for _, v := range cmd.Edits {
		if !billingHashPatternService(v.RowKey) || v.Type <= 0 || !validText(v.Value, 1000) || !oneOf(v.Action, "", "value", "source", "restore") {
			return ErrInvalidFilter
		}
	}
	if cmd.Action == "profile" {
		p := cmd.Profile
		if p == nil || !oneOf(p.Mode, "inherit", "custom") || !oneOf(p.UnitPreference, "DOA_UNIT_ID", "VENDOR_UNIT_ID") || !validText(p.Template, 8000) || len(p.Columns) > 50 || p.ParentID < 0 || p.Revision < 0 {
			return ErrInvalidFilter
		}
		for _, id := range p.Columns {
			if id < 0 {
				return ErrInvalidFilter
			}
		}
		raw, _ := json.Marshal(p.Columns)
		required, issues := billingprep.Required(p.Template, raw)
		if len(required) > 50 {
			return ErrInvalidFilter
		}
		if p.Mode == "custom" && len(issues) > 0 {
			return financialProblem(strings.Join(issues, " "))
		}
	}
	if cmd.Action == "copy_below" && (!billingHashPatternService(cmd.Anchor) || cmd.Type <= 0) {
		return ErrInvalidFilter
	}
	return notFound(s.repo.Command(ctx, a, c, cmd))
}
func (s *BillingPreparationService) CSV(ctx context.Context, a models.StaffProfile, c int64, q billingprep.Query, fp string) ([]byte, error) {
	if !billingHashPatternService(fp) {
		return nil, ErrInvalidFilter
	}
	report, e := s.Page(ctx, a, c, q)
	if e != nil {
		return nil, e
	}
	if fp != report.Fingerprint {
		return nil, ErrConflict
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	header := []string{"Artifact", "Input fingerprint", "Row key", "Source assignment", "Charge type", "Billing date", "Unit identifier", "Vendor unit", "DOA board", "Amount USD", "Memo preview", "Missing codes", "Review issues"}
	for _, col := range report.Columns {
		header = append(header, fmt.Sprintf("%s (#%d)", col.Label, col.ID))
	}
	w.Write(header)
	for _, v := range billingprep.Matching(report.All, report.Query) {
		amount := ""
		if v.Amount != nil {
			amount = *v.Amount
		}
		row := []string{"Preparation only - not an issued invoice", fp, v.Key, v.LegacyAssignment, v.Kind, v.Date, billingCSVText(v.Identifier), billingCSVText(v.Unit), strconv.FormatInt(v.BoardID, 10), amount, billingCSVText(v.Memo), strconv.Itoa(v.Missing), billingCSVText(strings.Join(append(append([]string{}, report.Issues...), v.Issues...), "; "))}
		for _, cell := range v.Cells {
			row = append(row, billingCSVText(cell.Value))
		}
		w.Write(row)
	}
	w.Flush()
	return b.Bytes(), w.Error()
}
func (s *BillingPreparationService) Source(ctx context.Context, a models.StaffProfile, c, id int64) ([]byte, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return nil, ErrNotFound
	}
	raw, e := s.repo.Source(ctx, a, c, id)
	return raw, notFound(e)
}
