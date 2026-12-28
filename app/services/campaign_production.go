package services

import (
	"context"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"gohst/app/production"
	"sort"
	"strings"
	"time"
)

type ProductionRepository interface {
	Page(context.Context, models.StaffProfile, int64) (models.ProductionPage, error)
	Order(context.Context, models.StaffProfile, int64, int64) (models.ProductionOrder, error)
	History(context.Context, models.StaffProfile, int64, int, int) ([]models.ProductionEvent, int, []models.ProductionOrder, int, error)
	Apply(context.Context, models.StaffProfile, int64, models.ProductionCommand) (models.ProductionResult, error)
}
type ProductionGateway interface {
	Ready() bool
	Accepts(int64) bool
	Submit(context.Context, models.ProductionOrder, string) (string, error)
	Updates(context.Context, models.ProductionOrder) (models.ProductionReport, error)
}
type CampaignProductionService struct {
	repo    ProductionRepository
	gateway ProductionGateway
}

func NewCampaignProductionService(r ProductionRepository, g ProductionGateway) *CampaignProductionService {
	return &CampaignProductionService{r, g}
}
func (s *CampaignProductionService) Page(ctx context.Context, a models.StaffProfile, c, order int64, q, state string, page, hp, op int) (models.ProductionPage, error) {
	var d models.ProductionPage
	if !canBrowse(a) {
		return d, ErrForbidden
	}
	if c <= 0 || order < 0 || page < 1 || hp < 1 || op < 1 || page > 1000000 || hp > 1000000 || op > 1000000 || len(q) > 200 || !oneOf(state, "active", "deleted", "all", "ready", "needs-review") {
		return d, ErrInvalidFilter
	}
	d, e := s.repo.Page(ctx, a, c)
	if e != nil {
		return d, notFound(e)
	}
	d.GatewayReady = s.gateway != nil && s.gateway.Ready()
	d.Query = q
	d.State = state
	d.Page = page
	d.HistoryPage = hp
	d.OrdersPage = op
	filtered := []models.ProductionLine{}
	for _, l := range d.Lines {
		if state == "active" && l.Deleted || state == "deleted" && !l.Deleted || state == "ready" && (l.Deleted || len(l.Issues) > 0) || state == "needs-review" && (l.Deleted || l.OrderID > 0 || len(l.Issues) == 0) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(l.Key+" "+l.Number+" "+l.Vendor+" "+l.Type+" "+l.Plan.Design), strings.ToLower(q)) {
			continue
		}
		filtered = append(filtered, l)
	}
	d.Total = len(filtered)
	start := min((page-1)*25, len(filtered))
	d.Lines = filtered[start:min(start+25, len(filtered))]
	d.History, d.HistoryTotal, d.Orders, d.OrdersTotal, e = s.repo.History(ctx, a, c, hp, op)
	if e != nil {
		return d, notFound(e)
	}
	if order > 0 {
		o, err := s.Order(ctx, a, c, order)
		if err != nil {
			return d, err
		}
		d.Order = &o
		d.GatewayReady = d.GatewayReady && s.gateway.Accepts(o.Snapshot.PrinterID)
	}
	return d, nil
}
func (s *CampaignProductionService) Order(ctx context.Context, a models.StaffProfile, c, id int64) (models.ProductionOrder, error) {
	if !canBrowse(a) {
		return models.ProductionOrder{}, ErrForbidden
	}
	o, e := s.repo.Order(ctx, a, c, id)
	return o, notFound(e)
}
func (s *CampaignProductionService) Apply(ctx context.Context, a models.StaffProfile, c int64, cmd models.ProductionCommand) (models.ProductionResult, error) {
	var r models.ProductionResult
	cmd.ProviderID = strings.TrimSpace(cmd.ProviderID)
	if !canBrowse(a) {
		return r, ErrForbidden
	}
	if !noteRequestKey.MatchString(cmd.RequestKey) || len(cmd.Reason) > 2000 || !oneOf(cmd.Action, "save", "shipping", "prepare", "cancel", "acknowledge", "close-unplaced", "report", "submit", "sync") {
		return r, ErrInvalidFilter
	}
	if cmd.AllCurrent && cmd.Action != "shipping" {
		return r, &ValidationError{Fields: map[string]string{"_form": "Campaign-wide selection applies to shipping changes. Select exact placements when preparing an order."}}
	}
	sort.Slice(cmd.Lines, func(i, j int) bool { return cmd.Lines[i].Key < cmd.Lines[j].Key })
	if cmd.Action == "submit" || cmd.Action == "sync" {
		o, e := s.Order(ctx, a, c, cmd.OrderID)
		if e != nil {
			return r, e
		}
		if s.gateway == nil || !s.gateway.Ready() || !s.gateway.Accepts(o.Snapshot.PrinterID) {
			return r, &ValidationError{Fields: map[string]string{"_form": "A verified provider bridge is not configured for this printer. Download the production packet or record a verified external order."}}
		}
		if cmd.Action == "sync" {
			if o.State != "submitted" {
				return r, ErrConflict
			}
			report, e := s.gateway.Updates(ctx, o)
			if e != nil {
				return r, &ValidationError{Fields: map[string]string{"_form": "The printer update could not be retrieved. Existing status was preserved."}}
			}
			cmd.Action = "report"
			cmd.Report = &report
			return s.repo.Apply(ctx, a, c, cmd)
		}
		if !cmd.Confirm {
			return r, &ValidationError{Fields: map[string]string{"_form": "Review and explicitly confirm the frozen production order before submission."}}
		}
		cmd.Action = "submit-start"
		cmd.RequestKey += "-start"
		r, e = s.repo.Apply(ctx, a, c, cmd)
		if e != nil || r.Replayed {
			return r, notFound(e)
		}
		o, e = s.Order(ctx, a, c, cmd.OrderID)
		if e != nil {
			return r, e
		}
		reference, e := s.gateway.Submit(ctx, o, fmt.Sprintf("doa-production-%d-%s", o.ID, o.Digest))
		complete := models.ProductionCommand{Action: "submit-complete", RequestKey: strings.TrimSuffix(cmd.RequestKey, "-start") + "-complete", OrderID: o.ID, Revision: o.Revision, ProviderID: strings.TrimSpace(reference)}
		if e != nil || strings.TrimSpace(reference) == "" {
			complete.Action = "submit-unknown"
			complete.ProviderID = ""
		}
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, finishErr := s.repo.Apply(finishCtx, a, c, complete)
		if finishErr != nil {
			return r, finishErr
		}
		if complete.Action == "submit-unknown" {
			return r, &ValidationError{Fields: map[string]string{"_form": "The printer result is uncertain. Do not resend. Reconcile the external order reference with the printer."}}
		}
		return r, nil
	}
	r, e := s.repo.Apply(ctx, a, c, cmd)
	return r, notFound(e)
}
func (s *CampaignProductionService) Packet(ctx context.Context, a models.StaffProfile, c, id int64) ([]byte, error) {
	o, e := s.Order(ctx, a, c, id)
	if e != nil {
		return nil, e
	}
	if production.Hash(o.CapturedJSON()) != o.Digest {
		return nil, ErrConflict
	}
	return json.MarshalIndent(struct {
		OrderID  int64           `json:"order_id"`
		Digest   string          `json:"digest"`
		Snapshot json.RawMessage `json:"snapshot"`
	}{o.ID, o.Digest, o.CapturedJSON()}, "", "  ")
}
