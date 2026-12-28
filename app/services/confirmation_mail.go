package services

import (
	"context"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"log/slog"
	"time"
)

type ConfirmationMailGateway interface {
	Resolve(context.Context) (maildelivery.Config, error)
	Send(context.Context, maildelivery.Config, maildelivery.Message, func(context.Context) error) maildelivery.Outcome
}
type ConfirmationMailRepository interface {
	Page(context.Context, models.StaffProfile, int64, maildelivery.Query, int64, int) (maildelivery.Page, error)
	Command(context.Context, models.StaffProfile, int64, maildelivery.Command, maildelivery.Config) (maildelivery.Response, error)
	Claim(context.Context) (maildelivery.Notice, error)
	Begin(context.Context, maildelivery.Notice, maildelivery.Config) error
	Body(context.Context, maildelivery.Notice, maildelivery.Config) error
	Finish(context.Context, maildelivery.Notice, maildelivery.Outcome) error
}
type MailDeliveryService struct {
	coordination MailCoordinationRepository
	attachments  *MailAttachmentsService
	repo         ConfirmationMailRepository
	gateway      ConfirmationMailGateway
}

type ConfirmationMailService = MailDeliveryService

func NewMailDeliveryService(r ConfirmationMailRepository, g ConfirmationMailGateway) *MailDeliveryService {
	return &MailDeliveryService{repo: r, gateway: g}
}

func NewConfirmationMailService(r ConfirmationMailRepository, g ConfirmationMailGateway) *MailDeliveryService {
	return &MailDeliveryService{repo: r, gateway: g}
}
func (s *MailDeliveryService) Page(ctx context.Context, a models.StaffProfile, c int64, q maildelivery.Query, id int64, h int) (maildelivery.Page, error) {
	if !canBrowse(a) {
		return maildelivery.Page{}, ErrForbidden
	}
	if c <= 0 || id < 0 {
		return maildelivery.Page{}, ErrNotFound
	}
	if q.ProviderPage == 0 {
		q.ProviderPage = 1
	}
	if q.ProviderPage < 1 || q.ProviderPage > 100000 {
		return maildelivery.Page{}, ErrInvalidFilter
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if h == 0 {
		h = 1
	}
	if q.Page < 1 || q.Page > 100000 || h < 1 || h > 100000 || q.Vendor < 0 || !maildelivery.Text(q.Search, 160) {
		return maildelivery.Page{}, ErrInvalidFilter
	}
	if q.State == "" {
		q.State = "all"
	}
	if q.Kind == "" {
		q.Kind = "all"
	}
	if !oneOf(q.State, "all", "prepared", "queued", "scheduled", "checking", "sending", "accepted", "failed", "blocked", "uncertain", "cancelled", "closed") || !oneOf(q.Kind, "all", "hold", "reconfirm", "rfp", "staff_copy") {
		return maildelivery.Page{}, ErrInvalidFilter
	}
	p, e := s.repo.Page(ctx, a, c, q, id, h)
	if e != nil {
		return p, notFound(e)
	}
	p.Config, e = s.gateway.Resolve(ctx)
	if e != nil {
		return p, e
	}
	if p.Detail != nil && p.Detail.Message == nil && p.Config.Ready {
		m, err := maildelivery.Render(*p.Detail, p.Config)
		if err == nil {
			p.Detail.Content = contentPointer(m)
			p.Detail.Content.Attachments = p.Detail.Attachments
		} else {
			p.Detail.Diagnostics = append(p.Detail.Diagnostics, err.Error())
		}
	}
	return p, nil
}
func contentPointer(m maildelivery.Message) *maildelivery.Content { v := m.Content(); return &v }
func (s *MailDeliveryService) Command(ctx context.Context, a models.StaffProfile, c int64, cmd maildelivery.Command) (maildelivery.Response, error) {
	if !canBrowse(a) {
		return maildelivery.Response{}, ErrForbidden
	}
	if c <= 0 {
		return maildelivery.Response{}, ErrNotFound
	}
	if cmd.Action != "send" && cmd.Action != "retry" && cmd.Action != "schedule" {
		cmd.ScheduleAt = ""
		cmd.RetryLimit = 0
	}
	if e := maildelivery.Validate(cmd); e != nil {
		return maildelivery.Response{}, rfpProblem(e.Error())
	}
	config, e := s.gateway.Resolve(ctx)
	if e != nil {
		return maildelivery.Response{}, e
	}
	if s.attachments != nil && config.Ready && (cmd.Action == "send" || cmd.Action == "retry") {
		ids := []int64{}
		for _, t := range cmd.Targets {
			ids = append(ids, t.ID)
		}
		cmd.Prepared, e = s.attachments.Capture(ctx, a, c, ids, config)
		if e != nil {
			return maildelivery.Response{}, e
		}
	}
	return s.repo.Command(ctx, a, c, cmd, config)
}
func (s *MailDeliveryService) Message(ctx context.Context, a models.StaffProfile, c, id int64) (maildelivery.Message, error) {
	p, e := s.Page(ctx, a, c, maildelivery.Query{}, id, 1)
	if e != nil {
		return maildelivery.Message{}, e
	}
	if p.Detail.Message == nil {
		return maildelivery.Message{}, ErrNotFound
	}
	return *p.Detail.Message, nil
}
func (s *MailDeliveryService) ProcessOne(ctx context.Context) error {
	n, e := s.repo.Claim(ctx)
	if e != nil || n.ID == 0 {
		return e
	}
	work, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	config, e := s.gateway.Resolve(work)
	if e != nil || !config.Ready {
		return s.repo.Finish(ctx, n, maildelivery.Outcome{State: "blocked", Code: "settings_unavailable", Stage: "preflight", Message: "Mail settings are disabled or unavailable. Review before reauthorizing."})
	}
	if e = s.repo.Begin(work, n, config); e != nil {
		return s.repo.Finish(ctx, n, maildelivery.Outcome{State: "blocked", Code: "preflight_changed", Stage: "preflight", Message: "Current task, contact, authorization or mail configuration changed. Review before reauthorizing."})
	}
	result := s.gateway.Send(work, config, *n.Message, func(ctx context.Context) error { return s.repo.Body(ctx, n, config) })
	// Persist an observed SMTP outcome even if shutdown cancelled the network context.
	finish, cancelFinish := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelFinish()
	return s.repo.Finish(finish, n, result)
}
func (s *MailDeliveryService) Run(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if e := s.ProcessOne(ctx); e != nil {
				slog.Warn("Confirmation mail worker requires review", "error", e)
			}
		}
	}
}
