package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"gohst/app/richtext"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrConflict = errors.New("record changed; reload before saving")
var ErrDeleted = errors.New("restore the deleted record before editing")

type ValidationError struct{ Fields map[string]string }

func (e *ValidationError) Error() string { return "Check the highlighted fields." }

type CRMTransaction interface {
	PublishActivity(context.Context, models.ActivityDraft) error
	CompanyForUpdate(context.Context, int64) (models.Company, error)
	ContactForUpdate(context.Context, int64) (models.Contact, error)
	StateExists(context.Context, int64) (bool, error)
	SaveCompany(context.Context, models.Company, int64, int64) (models.Company, error)
	SaveContact(context.Context, models.Contact, int64, int64) (models.Contact, error)
	AppendAudit(context.Context, string, int64, int64, string, int64, json.RawMessage, json.RawMessage) error
}
type CRMRepository interface {
	InTransaction(context.Context, func(context.Context, CRMTransaction) error) error
	States(context.Context) ([]models.StateOption, error)
	History(context.Context, string, int64, int) (models.AuditHistory, error)
}
type CRMService struct {
	repository CRMRepository
	now        func() time.Time
}

func NewCRMService(repository CRMRepository) *CRMService {
	return &CRMService{repository: repository, now: time.Now}
}
func (s *CRMService) States(ctx context.Context, actor models.StaffProfile) ([]models.StateOption, error) {
	if !canBrowse(actor) {
		return nil, ErrForbidden
	}
	return s.repository.States(ctx)
}
func (s *CRMService) History(ctx context.Context, actor models.StaffProfile, kind string, id int64, page int) (models.AuditHistory, error) {
	if !canBrowse(actor) {
		return models.AuditHistory{}, ErrForbidden
	}
	if (kind != "company" && kind != "contact") || id <= 0 {
		return models.AuditHistory{}, ErrNotFound
	}
	if page < 1 || page > 1000000 {
		return models.AuditHistory{}, ErrInvalidFilter
	}
	return s.repository.History(ctx, kind, id, page)
}
func changedText(fields map[string]string, key string, target *string, value *string, max int, required bool) {
	if value == nil || *value == *target {
		return
	}
	text := strings.TrimSpace(*value)
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > max || strings.ContainsRune(text, '\x00') || (required && text == "") {
		fields[key] = "Enter a valid value within the allowed length."
		return
	}
	*target = text
}
func validateEmail(fields map[string]string, email, previous string, list bool) {
	if email == previous || email == "" {
		return
	}
	if strings.ContainsAny(email, "\r\n") {
		fields["email"] = "Enter a valid email address."
		return
	}
	if list {
		if _, err := mail.ParseAddressList(email); err != nil {
			fields["email"] = "Enter valid email addresses, separated by commas."
		}
		return
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email {
		fields["email"] = "Enter a valid email address."
	}
}
func validateState(ctx context.Context, tx CRMTransaction, fields map[string]string, id int64, old int64) error {
	if id == old || id == 0 {
		return nil
	}
	exists, err := tx.StateExists(ctx, id)
	if err != nil {
		return err
	}
	if id < 0 || !exists {
		fields["state_id"] = "Choose a valid state or leave it unspecified."
	}
	return nil
}
func (s *CRMService) companyChange(ctx context.Context, actor models.StaffProfile, id, revision int64, action string, mutate func(context.Context, CRMTransaction, *models.Company) error) (models.Company, error) {
	var result models.Company
	if !canBrowse(actor) {
		return result, ErrForbidden
	}
	if id <= 0 {
		return result, ErrNotFound
	}
	if revision <= 0 {
		return result, ErrConflict
	}
	err := s.repository.InTransaction(recordaudit.WithAccount(ctx, actor), func(ctx context.Context, tx CRMTransaction) error {
		current, err := tx.CompanyForUpdate(ctx, id)
		if err != nil {
			return notFound(err)
		}
		if current.Revision != revision {
			return ErrConflict
		}
		next := current
		if err = mutate(ctx, tx, &next); err != nil {
			return err
		}
		if next == current {
			result = current
			return nil
		}
		next.Revision = current.Revision + 1
		updated := s.now().UTC()
		next.UpdatedAt = &updated
		saved, err := tx.SaveCompany(ctx, next, current.Revision, actor.ID)
		if err != nil {
			return err
		}
		before, err := json.Marshal(current)
		if err != nil {
			return err
		}
		after, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		if err = tx.AppendAudit(ctx, "company", id, saved.Revision, action, actor.ID, before, after); err != nil {
			return err
		}
		eventType := "company_updated"
		if action == "deleted" {
			eventType = "company_deleted"
		}
		if action == "restored" {
			eventType = "company_restored"
		}
		if err = tx.PublishActivity(ctx, models.ActivityDraft{OperationKey: fmt.Sprintf("crm:company:%d:%d", id, saved.Revision), EventType: eventType, Category: "sales", SubjectType: "company", SubjectID: id, ActorID: actor.ID, Title: strings.ReplaceAll(eventType, "_", " "), Summary: saved.Name, Metadata: map[string]any{"companyName": saved.Name, "companyTypeLabel": models.CompanyType(saved.TypeID)}}); err != nil {
			return err
		}
		result = saved
		return nil
	})
	return result, err
}
func (s *CRMService) contactChange(ctx context.Context, actor models.StaffProfile, id, revision int64, action string, mutate func(context.Context, CRMTransaction, *models.Contact) error) (models.Contact, error) {
	var result models.Contact
	if !canBrowse(actor) {
		return result, ErrForbidden
	}
	if id <= 0 {
		return result, ErrNotFound
	}
	if revision <= 0 {
		return result, ErrConflict
	}
	err := s.repository.InTransaction(recordaudit.WithAccount(ctx, actor), func(ctx context.Context, tx CRMTransaction) error {
		current, err := tx.ContactForUpdate(ctx, id)
		if err != nil {
			return notFound(err)
		}
		if current.Revision != revision {
			return ErrConflict
		}
		next := current
		if err = mutate(ctx, tx, &next); err != nil {
			return err
		}
		if next == current {
			result = current
			return nil
		}
		next.Revision = current.Revision + 1
		updated := s.now().UTC()
		next.UpdatedAt = &updated
		saved, err := tx.SaveContact(ctx, next, current.Revision, actor.ID)
		if err != nil {
			return err
		}
		before, err := json.Marshal(current)
		if err != nil {
			return err
		}
		after, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		if err = tx.AppendAudit(ctx, "contact", id, saved.Revision, action, actor.ID, before, after); err != nil {
			return err
		}
		eventType := "contact_updated"
		if action == "deleted" {
			eventType = "contact_deleted"
		}
		if action == "restored" {
			eventType = "contact_restored"
		}
		if err = tx.PublishActivity(ctx, models.ActivityDraft{OperationKey: fmt.Sprintf("crm:contact:%d:%d", id, saved.Revision), EventType: eventType, Category: "sales", SubjectType: "contact", SubjectID: id, ActorID: actor.ID, Title: strings.ReplaceAll(eventType, "_", " "), Summary: saved.Name(), Metadata: map[string]any{"contactName": saved.Name()}}); err != nil {
			return err
		}
		result = saved
		return nil
	})
	return result, err
}
func (s *CRMService) UpdateCompany(ctx context.Context, actor models.StaffProfile, id int64, c models.CompanyChanges) (models.Company, error) {
	return s.companyChange(ctx, actor, id, c.Revision, "profile_updated", func(ctx context.Context, tx CRMTransaction, next *models.Company) error {
		if next.IsDeleted {
			return ErrDeleted
		}
		oldEmail, oldState := next.Email, next.StateID
		fields := map[string]string{}
		changedText(fields, "name", &next.Name, c.Name, 200, true)
		changedText(fields, "email", &next.Email, c.Email, 1000, false)
		changedText(fields, "phone", &next.Phone, c.Phone, 80, false)
		changedText(fields, "address", &next.Address, c.Address, 300, false)
		changedText(fields, "address2", &next.Address2, c.Address2, 300, false)
		changedText(fields, "city", &next.City, c.City, 128, false)
		changedText(fields, "postal_code", &next.PostalCode, c.PostalCode, 32, false)
		oldNote := next.InternalNote
		changedText(fields, "internal_note", &next.InternalNote, c.InternalNote, 16000, false)
		if next.InternalNote != oldNote {
			next.InternalNote = richtext.CleanHTML(next.InternalNote)
		}
		if c.StateID != nil {
			next.StateID = *c.StateID
		}

		oldBillingEmail, oldBillingState := next.BillingEmail, next.BillingStateID
		changedText(fields, "billing_address", &next.BillingAddress, c.BillingAddress, 300, false)
		changedText(fields, "billing_city", &next.BillingCity, c.BillingCity, 128, false)
		changedText(fields, "billing_postal_code", &next.BillingPostalCode, c.BillingPostalCode, 32, false)
		changedText(fields, "billing_email", &next.BillingEmail, c.BillingEmail, 1000, false)
		changedText(fields, "billing_phone", &next.BillingPhone, c.BillingPhone, 80, false)
		if c.BillingStateID != nil {
			next.BillingStateID = *c.BillingStateID
		}
		billingErrors := map[string]string{}
		validateEmail(billingErrors, next.BillingEmail, oldBillingEmail, true)
		if err := validateState(ctx, tx, billingErrors, next.BillingStateID, oldBillingState); err != nil {
			return err
		}
		for key, value := range billingErrors {
			fields["billing_"+key] = value
		}
		validateEmail(fields, next.Email, oldEmail, true)
		if err := validateState(ctx, tx, fields, next.StateID, oldState); err != nil {
			return err
		}
		if len(fields) > 0 {
			return &ValidationError{fields}
		}
		return nil
	})
}
func (s *CRMService) UpdateContact(ctx context.Context, actor models.StaffProfile, id int64, c models.ContactChanges) (models.Contact, error) {
	return s.contactChange(ctx, actor, id, c.Revision, "profile_updated", func(ctx context.Context, tx CRMTransaction, next *models.Contact) error {
		if next.IsDeleted {
			return ErrDeleted
		}
		oldEmail, oldState := next.Email, next.StateID
		fields := map[string]string{}
		changedText(fields, "responsibility_text", &next.ResponsibilityText, c.ResponsibilityText, 4000, false)
		for _, change := range []struct {
			value  *bool
			target *bool
		}{
			{c.Availability, &next.Responsibilities.Availability}, {c.Production, &next.Responsibilities.Production}, {c.Contracts, &next.Responsibilities.Contracts}, {c.Billing, &next.Responsibilities.Billing}, {c.POP, &next.Responsibilities.POP}, {c.Programmatic, &next.Responsibilities.Programmatic},
		} {
			if change.value != nil {
				*change.target = *change.value
			}
		}
		namesChanged := c.FirstName != nil && *c.FirstName != next.FirstName || c.LastName != nil && *c.LastName != next.LastName
		changedText(fields, "first_name", &next.FirstName, c.FirstName, 100, false)
		changedText(fields, "last_name", &next.LastName, c.LastName, 100, false)
		changedText(fields, "title", &next.Title, c.Title, 200, false)
		changedText(fields, "email", &next.Email, c.Email, 254, false)
		changedText(fields, "office_phone", &next.OfficePhone, c.OfficePhone, 80, false)
		changedText(fields, "mobile_phone", &next.MobilePhone, c.MobilePhone, 80, false)
		changedText(fields, "home_phone", &next.HomePhone, c.HomePhone, 80, false)
		changedText(fields, "fax_phone", &next.FaxPhone, c.FaxPhone, 80, false)
		changedText(fields, "address", &next.Address, c.Address, 300, false)
		changedText(fields, "address2", &next.Address2, c.Address2, 300, false)
		changedText(fields, "city", &next.City, c.City, 128, false)
		changedText(fields, "postal_code", &next.PostalCode, c.PostalCode, 32, false)
		oldNote := next.InternalNote
		changedText(fields, "internal_note", &next.InternalNote, c.InternalNote, 16000, false)
		if next.InternalNote != oldNote {
			next.InternalNote = richtext.CleanHTML(next.InternalNote)
		}
		if namesChanged && strings.TrimSpace(next.FirstName+next.LastName) == "" {
			fields["first_name"] = "Enter at least a first or last name."
		}
		if c.StateID != nil {
			next.StateID = *c.StateID
		}
		validateEmail(fields, next.Email, oldEmail, false)
		if err := validateState(ctx, tx, fields, next.StateID, oldState); err != nil {
			return err
		}
		if len(fields) > 0 {
			return &ValidationError{fields}
		}
		return nil
	})
}
func (s *CRMService) SetCompanyDeleted(ctx context.Context, actor models.StaffProfile, id, revision int64, deleted bool) (models.Company, error) {
	action := "restored"
	if deleted {
		action = "deleted"
	}
	return s.companyChange(ctx, actor, id, revision, action, func(_ context.Context, _ CRMTransaction, next *models.Company) error {
		if next.IsDeleted == deleted {
			return nil
		}
		next.IsDeleted = deleted
		if deleted {
			now := s.now().UTC()
			next.DeletedAt = &now
		} else {
			next.DeletedAt = nil
		}
		return nil
	})
}
func (s *CRMService) SetContactDeleted(ctx context.Context, actor models.StaffProfile, id, revision int64, deleted bool) (models.Contact, error) {
	action := "restored"
	if deleted {
		action = "deleted"
	}
	return s.contactChange(ctx, actor, id, revision, action, func(_ context.Context, _ CRMTransaction, next *models.Contact) error {
		if next.IsDeleted == deleted {
			return nil
		}
		next.IsDeleted = deleted
		if deleted {
			now := s.now().UTC()
			next.DeletedAt = &now
		} else {
			next.DeletedAt = nil
		}
		return nil
	})
}
