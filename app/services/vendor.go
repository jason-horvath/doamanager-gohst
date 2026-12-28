package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"gohst/app/models"
	"gohst/internal/utils"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvitationUnavailable = errors.New("invitation unavailable")
var ErrInvitationSignIn = errors.New("sign in to the invited account")

type VendorRepository interface {
	Access(context.Context, int64) (models.VendorAccess, error)
	Issue(context.Context, int64, int64, models.VendorInviteChanges, []byte, time.Time) (models.VendorInvitation, error)
	Inspect(context.Context, []byte) (models.VendorInvitation, error)
	Accept(context.Context, []byte, models.StaffProfile, models.VendorAcceptChanges, string) (models.StaffProfile, error)
	Revoke(context.Context, int64, int64, int64, int64) error
	Companies(context.Context, int64) ([]models.VendorMembership, error)
	Home(context.Context, int64, int64) (models.VendorHome, error)
	Profile(context.Context, int64) (models.VendorProfile, error)
	UpdateProfile(context.Context, models.StaffProfile, models.VendorProfileChanges) (models.VendorProfile, error)
	ChangePassword(context.Context, models.StaffProfile, string) (models.StaffProfile, error)
}
type VendorService struct {
	repository VendorRepository
	accounts   *AccountService
	origin     string
	now        func() time.Time
}

func NewVendorService(repository VendorRepository, accounts *AccountService, origin string) *VendorService {
	return &VendorService{repository, accounts, strings.TrimRight(origin, "/"), time.Now}
}
func (s *VendorService) Access(ctx context.Context, actor models.StaffProfile, company int64) (models.VendorAccess, error) {
	if !canBrowse(actor) {
		return models.VendorAccess{}, ErrForbidden
	}
	if company <= 0 {
		return models.VendorAccess{}, ErrNotFound
	}
	return s.repository.Access(ctx, company)
}
func (s *VendorService) Issue(ctx context.Context, actor models.StaffProfile, company int64, c models.VendorInviteChanges) (models.VendorIssuedInvitation, error) {
	if !canBrowse(actor) {
		return models.VendorIssuedInvitation{}, ErrForbidden
	}
	if company <= 0 || c.ContactID <= 0 || c.Revision < 0 {
		return models.VendorIssuedInvitation{}, ErrInvalidFilter
	}
	origin, err := url.Parse(s.origin)
	if err != nil || origin.Host == "" || origin.User != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.RawQuery != "" || origin.Fragment != "" {
		return models.VendorIssuedInvitation{}, errors.New("invitation origin unavailable")
	}
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return models.VendorIssuedInvitation{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash, _ := invitationHash(token)
	invitation, err := s.repository.Issue(ctx, actor.ID, company, c, hash, s.now().UTC().Add(72*time.Hour))
	if err != nil {
		return models.VendorIssuedInvitation{}, err
	}
	return models.VendorIssuedInvitation{Invitation: invitation, Link: s.origin + "/portal/invitations/accept?token=" + url.QueryEscape(token), EmailSent: false}, nil
}
func invitationHash(token string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, ErrInvitationUnavailable
	}
	sum := sha256.Sum256(raw)
	return sum[:], nil
}
func (s *VendorService) Inspect(ctx context.Context, token string) (models.VendorInvitation, error) {
	hash, err := invitationHash(token)
	if err != nil {
		return models.VendorInvitation{}, err
	}
	p, err := s.repository.Inspect(ctx, hash)
	if err == nil {
		p.Token = token
	}
	return p, err
}
func (s *VendorService) Accept(ctx context.Context, actor models.StaffProfile, c models.VendorAcceptChanges) (models.StaffProfile, error) {
	hash, err := invitationHash(c.Token)
	if err != nil {
		return models.StaffProfile{}, err
	}
	inv, err := s.repository.Inspect(ctx, hash)
	if err != nil {
		return models.StaffProfile{}, err
	}
	if inv.ExistingAccount {
		if actor.ID <= 0 || actor.Role != "vendor" || strings.ToLower(strings.TrimSpace(actor.Email)) != inv.Email {
			return models.StaffProfile{}, ErrInvitationSignIn
		}
	} else if actor.ID != 0 {
		return models.StaffProfile{}, ErrInvitationSignIn
	}
	passwordHash := ""
	if !inv.ExistingAccount {
		c.FirstName = strings.TrimSpace(c.FirstName)
		c.LastName = strings.TrimSpace(c.LastName)
		if !validVendorName(c.FirstName) || !validVendorName(c.LastName) {
			return models.StaffProfile{}, &ValidationError{map[string]string{"_form": "Enter your first and last name (up to 100 characters each)."}}
		}
		if err = vendorPassword(c.Password, c.PasswordConfirmation); err != nil {
			return models.StaffProfile{}, err
		}
		passwordHash, err = utils.HashPassword(c.Password)
		if err != nil {
			return models.StaffProfile{}, err
		}
	}
	return s.repository.Accept(ctx, hash, actor, c, passwordHash)
}
func validVendorName(v string) bool {
	return v != "" && utf8.ValidString(v) && utf8.RuneCountInString(v) <= 100 && !strings.ContainsAny(v, "\x00\r\n")
}
func vendorPassword(value, confirmation string) error {
	if value != confirmation || !utf8.ValidString(value) || utf8.RuneCountInString(value) < 15 || len(value) > 1024 {
		return &ValidationError{map[string]string{"_form": "Use a password of at least 15 characters (up to 1,024 bytes) and matching confirmation."}}
	}
	return nil
}
func (s *VendorService) Revoke(ctx context.Context, actor models.StaffProfile, company, membership, revision int64) error {
	if !canBrowse(actor) {
		return ErrForbidden
	}
	if company <= 0 || membership <= 0 || revision <= 0 {
		return ErrInvalidFilter
	}
	return s.repository.Revoke(ctx, actor.ID, company, membership, revision)
}
func vendorActor(p models.StaffProfile) bool { return p.ID > 0 && p.Role == "vendor" }
func (s *VendorService) Companies(ctx context.Context, actor models.StaffProfile) ([]models.VendorMembership, error) {
	if !vendorActor(actor) {
		return nil, ErrForbidden
	}
	return s.repository.Companies(ctx, actor.ID)
}
func (s *VendorService) Home(ctx context.Context, actor models.StaffProfile, company int64) (models.VendorHome, error) {
	if !vendorActor(actor) {
		return models.VendorHome{}, ErrForbidden
	}
	if company <= 0 {
		return models.VendorHome{}, ErrNotFound
	}
	return s.repository.Home(ctx, actor.ID, company)
}
func (s *VendorService) Profile(ctx context.Context, actor models.StaffProfile) (models.VendorProfile, error) {
	if !vendorActor(actor) {
		return models.VendorProfile{}, ErrForbidden
	}
	return s.repository.Profile(ctx, actor.ID)
}
func (s *VendorService) UpdateProfile(ctx context.Context, actor models.StaffProfile, c models.VendorProfileChanges) (models.VendorProfile, error) {
	if !vendorActor(actor) {
		return models.VendorProfile{}, ErrForbidden
	}
	c.FirstName = strings.TrimSpace(c.FirstName)
	c.LastName = strings.TrimSpace(c.LastName)
	if c.Revision <= 0 {
		return models.VendorProfile{}, ErrConflict
	}
	if !validVendorName(c.FirstName) || !validVendorName(c.LastName) {
		return models.VendorProfile{}, &ValidationError{map[string]string{"_form": "Enter your first and last name (up to 100 characters each)."}}
	}
	return s.repository.UpdateProfile(ctx, actor, c)
}
func (s *VendorService) ChangePassword(ctx context.Context, actor models.StaffProfile, c models.VendorPasswordChanges) (models.StaffProfile, error) {
	if !vendorActor(actor) {
		return models.StaffProfile{}, ErrForbidden
	}
	if err := vendorPassword(c.Password, c.PasswordConfirmation); err != nil {
		return models.StaffProfile{}, err
	}
	if c.CurrentPassword == "" || len(c.CurrentPassword) > 1024 {
		return models.StaffProfile{}, ErrInvalidCredentials
	}
	verified, err := s.accounts.Authenticate(ctx, actor.Email, c.CurrentPassword)
	if err != nil {
		return models.StaffProfile{}, err
	}
	if verified.ID != actor.ID || verified.AuthVersion != actor.AuthVersion {
		return models.StaffProfile{}, ErrAccountInactive
	}
	hash, err := utils.HashPassword(c.Password)
	if err != nil {
		return models.StaffProfile{}, err
	}
	return s.repository.ChangePassword(ctx, actor, hash)
}
