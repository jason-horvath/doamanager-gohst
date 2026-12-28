package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/finance"
	"gohst/app/integrationconfig"
	qb "gohst/app/integrations/quickbooks"
	"gohst/app/models"
	"gohst/app/recordaudit"
	"net/url"
	"sort"
	"strings"
	"time"
)

type QuickBooksRepository interface {
	Page(context.Context, models.StaffProfile, int64) (qb.Connection, []qb.Job, error)
	Begin(context.Context, models.StaffProfile, qb.Ticket) error
	Consume(context.Context, string, string) (qb.Ticket, models.StaffProfile, error)
	Mutate(context.Context, models.StaffProfile, func(*qb.Connection) error) (qb.Connection, error)
	Enqueue(context.Context, models.StaffProfile, int64, string, qb.Criteria, qb.Connection) (qb.Job, error)
	Claim(context.Context) (qb.Job, error)
	Alive(context.Context, qb.Job) error
	Finish(context.Context, qb.Job, int64, string) error
	Cancel(context.Context, models.StaffProfile, int64, int64) error
}
type QuickBooksService struct {
	repo      QuickBooksRepository
	settings  *IntegrationSettingsService
	vault     *integrationconfig.Vault
	client    *qb.Client
	financial *FinancialService
	appURL    string
}

func NewQuickBooksService(r QuickBooksRepository, s *IntegrationSettingsService, v *integrationconfig.Vault, c *qb.Client, f *FinancialService, appURL string) *QuickBooksService {
	return &QuickBooksService{r, s, v, c, f, strings.TrimRight(appURL, "/")}
}
func (s *QuickBooksService) config(ctx context.Context) (qb.Config, error) {
	v, e := s.settings.Effective(ctx, []string{"quickbooks_client_id", "quickbooks_client_secret", "quickbooks_environment", "quickbooks_redirect_uri"})
	if e != nil {
		return qb.Config{}, e
	}
	c := qb.Config{ClientID: v["quickbooks_client_id"], ClientSecret: v["quickbooks_client_secret"], Environment: v["quickbooks_environment"], Redirect: v["quickbooks_redirect_uri"]}
	if c.Redirect == "" {
		c.Redirect = s.appURL + "/integrations/quickbooks/callback"
	}
	c.Fingerprint = s.vault.Fingerprint([]string{c.ClientID, c.ClientSecret, c.Environment, c.Redirect})
	return c, nil
}
func validQBConfig(c qb.Config) bool {
	u, e := url.Parse(c.Redirect)
	return e == nil && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && (u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) && c.ClientID != "" && c.ClientSecret != "" && (c.Environment == "production" || c.Environment == "sandbox")
}
func (s *QuickBooksService) Page(ctx context.Context, a models.StaffProfile, c int64) (qb.Page, error) {
	out := qb.Page{CanManage: a.Role == "admin", CampaignID: c, EncryptionReady: s.vault.Ready()}
	if !canBrowse(a) || c < 0 {
		return out, ErrForbidden
	}
	config, e := s.config(ctx)
	if e != nil {
		return out, e
	}
	out.Redirect = config.Redirect
	out.Configured = validQBConfig(config) && s.vault.Ready()
	out.Connection, out.Jobs, e = s.repo.Page(ctx, a, c)
	if e != nil {
		return out, e
	}
	out.NeedsReconnect = out.Connection.Revision > 0 && !out.Connection.Deleted && out.Connection.ConfigFingerprint != config.Fingerprint
	return out, nil
}
func randomQB() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}
func (s *QuickBooksService) Connect(ctx context.Context, a models.StaffProfile) (string, string, error) {
	if a.Role != "admin" {
		return "", "", ErrForbidden
	}
	config, e := s.config(ctx)
	if e != nil {
		return "", "", e
	}
	if !validQBConfig(config) || !s.vault.Ready() {
		return "", "", financialProblem("Save valid QuickBooks app credentials/environment and callback URI before connecting.")
	}
	state, cookie := randomQB(), randomQB()
	if state == "" || cookie == "" {
		return "", "", ErrConflict
	}
	ticket := qb.Ticket{StateHash: finance.Hash(state), CookieHash: finance.Hash(cookie), ActorID: a.ID, AuthVersion: a.AuthVersion, Fingerprint: config.Fingerprint, Redirect: config.Redirect, Environment: config.Environment, Expires: time.Now().UTC().Add(10 * time.Minute)}
	if e = s.repo.Begin(ctx, a, ticket); e != nil {
		return "", "", e
	}
	q := url.Values{"client_id": {config.ClientID}, "redirect_uri": {config.Redirect}, "response_type": {"code"}, "scope": {"com.intuit.quickbooks.accounting"}, "state": {state}}
	return qb.AuthorizationURL + "?" + q.Encode(), cookie, nil
}
func (s *QuickBooksService) Callback(ctx context.Context, state, cookie, code, realm string) error {
	if len(state) != 64 || len(cookie) != 64 || code == "" || len(code) > 4096 || !qb.IDPattern.MatchString(realm) {
		return ErrInvalidFilter
	}
	ticket, a, e := s.repo.Consume(ctx, finance.Hash(state), finance.Hash(cookie))
	if e != nil {
		return e
	}
	config, e := s.config(ctx)
	if e != nil {
		return e
	}
	if config.Fingerprint != ticket.Fingerprint || config.Redirect != ticket.Redirect || config.Environment != ticket.Environment {
		return ErrConflict
	}
	tokens, e := s.client.Exchange(ctx, config, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {config.Redirect}})
	if e != nil {
		return e
	}
	connection := qb.Connection{Realm: realm, Environment: config.Environment, ConfigFingerprint: config.Fingerprint}
	company, e := s.client.Company(ctx, connection, tokens.Access)
	if e != nil {
		return e
	}
	connection.Company = company
	connection.Expires = time.Now().UTC().Add(time.Duration(tokens.Expires) * time.Second)
	connection.RefreshExpires = time.Now().UTC().Add(time.Duration(tokens.RefreshExpires) * time.Second)
	connection.Cipher, e = s.vault.Seal(map[string]string{"access_token": tokens.Access, "refresh_token": tokens.Refresh, "realm_id": realm, "environment": config.Environment})
	if e != nil {
		return e
	}
	connection.KeyID = s.vault.ID()
	_, e = s.repo.Mutate(ctx, a, func(old *qb.Connection) error { connection.Revision = old.Revision; *old = connection; return nil })
	return e
}
func (s *QuickBooksService) Manage(ctx context.Context, a models.StaffProfile, revision int64, action, reason string, alias bool) error {
	if a.Role != "admin" {
		return ErrForbidden
	}
	reason = strings.TrimSpace(reason)
	if revision <= 0 || len(reason) < 3 || len(reason) > 1000 || !oneOf(action, "disconnect", "alias") {
		return ErrInvalidFilter
	}
	config, e := s.config(ctx)
	if e != nil {
		return e
	}
	_, e = s.repo.Mutate(ctx, a, func(c *qb.Connection) error {
		if c.Revision != revision || c.Deleted {
			return ErrConflict
		}
		if action == "alias" {
			c.Alias = alias
			c.Reason = reason
			return nil
		}
		values, err := s.vault.Open(c.Cipher, c.KeyID)
		if err != nil {
			return err
		}
		revoke := s.client.Revoke(ctx, config, values["refresh_token"])
		c.Deleted = true
		c.Alias = false
		c.Cipher = []byte{}
		c.Reason = reason
		if revoke != nil {
			c.Reason += "; disconnected locally, provider revocation could not be verified"
		}
		return nil
	})
	return e
}
func (s *QuickBooksService) access(ctx context.Context, a models.StaffProfile, expected qb.Connection) (string, error) {
	config, e := s.config(ctx)
	if e != nil {
		return "", e
	}
	token := ""
	_, e = s.repo.Mutate(ctx, a, func(c *qb.Connection) error {
		if c.Deleted || c.Realm != expected.Realm || c.Environment != expected.Environment || c.ConfigFingerprint != config.Fingerprint {
			return financialProblem("QuickBooks connection changed. Reconnect before capturing.")
		}
		values, e := s.vault.Open(c.Cipher, c.KeyID)
		if e != nil {
			return e
		}
		if values["realm_id"] != c.Realm || values["environment"] != c.Environment {
			return ErrConflict
		}
		if !c.Expires.After(time.Now().Add(time.Minute)) {
			if !c.RefreshExpires.After(time.Now()) {
				return financialProblem("QuickBooks authorization expired. Reconnect the company.")
			}
			t, e := s.client.Exchange(ctx, config, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {values["refresh_token"]}})
			if e != nil {
				return e
			}
			values["access_token"], values["refresh_token"] = t.Access, t.Refresh
			c.Expires = time.Now().UTC().Add(time.Duration(t.Expires) * time.Second)
			c.RefreshExpires = time.Now().UTC().Add(time.Duration(t.RefreshExpires) * time.Second)
			c.Cipher, e = s.vault.Seal(values)
			if e != nil {
				return e
			}
			c.KeyID = s.vault.ID()
		}
		token = values["access_token"]
		return nil
	})
	return token, e
}
func (s *QuickBooksService) Request(ctx context.Context, a models.StaffProfile, c int64, key string, criteria qb.Criteria) (qb.Job, error) {
	if !canBrowse(a) {
		return qb.Job{}, ErrForbidden
	}
	if c <= 0 || !noteRequestKey.MatchString(key) || finance.Day(criteria.From) != criteria.From || finance.Day(criteria.Until) != criteria.Until || criteria.From > criteria.Until || criteria.Until > time.Now().UTC().Format("2006-01-02") {
		return qb.Job{}, ErrInvalidFilter
	}
	if criteria.Complete && criteria.Until != time.Now().UTC().Format("2006-01-02") {
		return qb.Job{}, financialProblem("Complete-history live captures must include transactions through the current UTC capture date; an older window cannot explain today's provider balance.")
	}
	for _, ids := range []*[]string{&criteria.Invoices, &criteria.Bills} {
		unique := map[string]bool{}
		out := []string{}
		for _, id := range *ids {
			id = strings.TrimSpace(id)
			if !qb.IDPattern.MatchString(id) {
				return qb.Job{}, financialProblem("Use exact numeric QuickBooks provider IDs, not invoice numbers.")
			}
			if !unique[id] {
				unique[id] = true
				out = append(out, id)
			}
		}
		if len(out) > 100 {
			return qb.Job{}, financialProblem("Capture at most 100 invoice IDs and 100 bill IDs at a time.")
		}
		sort.Strings(out)
		*ids = out
	}
	page, e := s.Page(ctx, a, c)
	if e != nil {
		return qb.Job{}, e
	}
	if !page.Configured || page.NeedsReconnect || page.Connection.Revision == 0 || page.Connection.Deleted {
		return qb.Job{}, financialProblem("Connect QuickBooks before requesting a live reconciliation capture.")
	}
	return s.repo.Enqueue(ctx, a, c, key, criteria, page.Connection)
}
func (s *QuickBooksService) Cancel(ctx context.Context, a models.StaffProfile, c, id int64) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if c <= 0 || id <= 0 {
		return ErrInvalidFilter
	}
	return s.repo.Cancel(ctx, a, c, id)
}
func (s *QuickBooksService) ProcessOne(ctx context.Context) error {
	job, e := s.repo.Claim(ctx)
	if e != nil || job.ID == 0 {
		return e
	}
	work, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	a := models.StaffProfile{ID: job.ActorID, AuthVersion: job.AuthVersion, Role: "admin"}
	work = recordaudit.WithAccount(work, a)
	fail := func(err error) error { _ = s.repo.Finish(ctx, job, 0, finance.Safe(err.Error(), 400)); return err }
	if e = s.repo.Alive(work, job); e != nil {
		return fail(e)
	}
	connection := qb.Connection{Realm: job.Realm, Environment: job.Environment, ConfigFingerprint: job.Fingerprint}
	token, e := s.access(work, a, connection)
	if e != nil {
		return fail(e)
	}
	capture, e := s.client.Capture(work, connection, token, job.Criteria, func() error { return s.repo.Alive(work, job) })
	if e != nil {
		return fail(e)
	}
	if e = s.repo.Alive(work, job); e != nil {
		return fail(e)
	}
	scope, _ := json.Marshal(job.Criteria)
	draft, e := s.financial.PreviewCapture(work, a, job.CampaignID, capture.Rows, capture.Body, connection.Namespace(), capture.Observed, fmt.Sprintf("quickbooks-capture-job-%016d", job.ID), job.Criteria.Complete, scope)
	if e != nil {
		return fail(e)
	}
	return s.repo.Finish(ctx, job, draft.ID, "")
}
func (s *QuickBooksService) Run(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.ProcessOne(ctx)
		}
	}
}
