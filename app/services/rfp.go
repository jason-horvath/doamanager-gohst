package services

import (
	"context"
	"gohst/app/models"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type RFPRepository interface {
	PublishBatch(context.Context, models.StaffProfile, int64, models.RFPPublishBatch) ([]models.RFPRequest, error)
	Staff(context.Context, int64, int64, string, int) (models.RFPStaffPage, error)
	Deadlines(context.Context, models.StaffProfile, int64, models.RFPDeadlines) error
	Create(context.Context, models.StaffProfile, int64, int64, models.RFPCreate) (models.RFPRequest, error)
	List(context.Context, models.StaffProfile, int64, int) ([]models.RFPRequest, error)
	Workspace(context.Context, models.StaffProfile, int64, int64, string, int) (models.RFPWorkspace, error)
	Save(context.Context, models.StaffProfile, int64, int64, models.RFPEdit) (models.RFPRequest, error)
	Submit(context.Context, models.StaffProfile, int64, int64, models.RFPSubmit) (models.RFPRequest, error)
	Transition(context.Context, models.StaffProfile, int64, int64, models.RFPTransition) (models.RFPRequest, error)
}
type RFPService struct{ repository RFPRepository }

func NewRFPService(r RFPRepository) *RFPService { return &RFPService{r} }
func rfpProblem(message string) error {
	return &ValidationError{Fields: map[string]string{"_form": message}}
}
func rfpPage(q string, page int) (string, int, error) {
	q = strings.TrimSpace(q)
	if page == 0 {
		page = 1
	}
	if page < 1 || page > 100000 || len(q) > 200 {
		return q, page, ErrInvalidFilter
	}
	return q, page, nil
}
func (s *RFPService) Staff(ctx context.Context, a models.StaffProfile, c, v int64, q string, page int) (models.RFPStaffPage, error) {
	if !canBrowse(a) {
		return models.RFPStaffPage{}, ErrForbidden
	}
	q, page, err := rfpPage(q, page)
	if err != nil || c <= 0 || v < 0 {
		return models.RFPStaffPage{}, ErrInvalidFilter
	}
	return s.repository.Staff(ctx, c, v, q, page)
}
func (s *RFPService) Create(ctx context.Context, a models.StaffProfile, c, v int64, change models.RFPCreate) (models.RFPRequest, error) {
	if !canBrowse(a) {
		return models.RFPRequest{}, ErrForbidden
	}
	if c <= 0 || v <= 0 || change.Revision < 0 || len(change.ContactIDs) == 0 || len(change.ContactIDs) > 200 {
		return models.RFPRequest{}, rfpProblem("Select at least one active vendor contact.")
	}
	if !rfpText(change.Subject, 250) || strings.ContainsAny(change.Subject, "\r\n") {
		return models.RFPRequest{}, rfpProblem("Use a single-line email subject of at most 250 characters.")
	}
	if strings.Contains(change.Message, "{TEMPLATE_LINK}") {
		return models.RFPRequest{}, rfpProblem("Legacy spreadsheet-template links are not available here. Use {PORTAL_LINK} for the secure RFP response.")
	}
	if !rfpText(change.Message, 10000) {
		return models.RFPRequest{}, rfpProblem("Keep the message under 10,000 characters.")
	}
	seen := map[int64]bool{}
	for _, id := range change.ContactIDs {
		if id <= 0 || seen[id] {
			return models.RFPRequest{}, ErrInvalidFilter
		}
		seen[id] = true
	}
	change.Message = strings.TrimSpace(change.Message)
	return s.repository.Create(ctx, a, c, v, change)
}
func (s *RFPService) List(ctx context.Context, a models.StaffProfile, company int64, page int) ([]models.RFPRequest, error) {
	if !vendorActor(a) {
		return nil, ErrForbidden
	}
	_, page, err := rfpPage("", page)
	if err != nil || company <= 0 {
		return nil, ErrInvalidFilter
	}
	return s.repository.List(ctx, a, company, page)
}
func (s *RFPService) Workspace(ctx context.Context, a models.StaffProfile, company, id int64, q string, page int) (models.RFPWorkspace, error) {
	if !vendorActor(a) && !canBrowse(a) {
		return models.RFPWorkspace{}, ErrForbidden
	}
	q, page, err := rfpPage(q, page)
	if err != nil || company <= 0 || id <= 0 {
		return models.RFPWorkspace{}, ErrInvalidFilter
	}
	return s.repository.Workspace(ctx, a, company, id, q, page)
}
func (s *RFPService) Save(ctx context.Context, a models.StaffProfile, company, id int64, c models.RFPEdit) (models.RFPRequest, error) {
	if !vendorActor(a) {
		return models.RFPRequest{}, ErrForbidden
	}
	if company <= 0 || id <= 0 || c.Revision <= 0 || len(c.Lines) > 50 {
		return models.RFPRequest{}, ErrInvalidFilter
	}
	if !rfpText(c.Note, 10000) {
		return models.RFPRequest{}, rfpProblem("Keep the buyer note under 10,000 characters.")
	}
	c.Lines = append([]models.RFPLine(nil), c.Lines...)
	seen := map[int64]bool{}
	for i := range c.Lines {
		if seen[c.Lines[i].UnitID] || c.Lines[i].UnitID <= 0 {
			return models.RFPRequest{}, ErrInvalidFilter
		}
		seen[c.Lines[i].UnitID] = true
		if err := NormalizeRFPLine(&c.Lines[i], false); err != nil {
			return models.RFPRequest{}, err
		}
	}
	return s.repository.Save(ctx, a, company, id, c)
}
func (s *RFPService) Submit(ctx context.Context, a models.StaffProfile, company, id int64, c models.RFPSubmit) (models.RFPRequest, error) {
	if !vendorActor(a) {
		return models.RFPRequest{}, ErrForbidden
	}
	if company <= 0 || id <= 0 || c.Revision <= 0 {
		return models.RFPRequest{}, ErrInvalidFilter
	}
	c.Reason = strings.TrimSpace(c.Reason)
	if !c.Confirmed {
		return models.RFPRequest{}, rfpProblem("Confirm that you reviewed the brief and your response is accurate before submitting.")
	}
	if !rfpText(c.Reason, 5000) || (c.Decline && c.Reason == "") {
		return models.RFPRequest{}, rfpProblem("Provide a reason when declining an RFP.")
	}
	return s.repository.Submit(ctx, a, company, id, c)
}
func (s *RFPService) Transition(ctx context.Context, a models.StaffProfile, company, id int64, c models.RFPTransition) (models.RFPRequest, error) {
	if !canBrowse(a) {
		return models.RFPRequest{}, ErrForbidden
	}
	c.Reason = strings.TrimSpace(c.Reason)
	if company <= 0 || id <= 0 || c.Revision <= 0 || (c.Action != "reopen" && c.Action != "cancel") || c.Reason == "" || !rfpText(c.Reason, 5000) {
		return models.RFPRequest{}, rfpProblem("Choose reopen or cancel and provide a reason.")
	}
	return s.repository.Transition(ctx, a, company, id, c)
}
func rfpText(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && !strings.ContainsRune(s, 0)
}

var rfpDecimal = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,2})?$`)

func moneyRat(s string) (*big.Rat, error) {
	if s == "" {
		s = "0"
	}
	if !rfpDecimal.MatchString(s) {
		return nil, rfpProblem("Rates and costs must be nonnegative numbers with up to two decimal places.")
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, ErrInvalidFilter
	}
	return r, nil
}

// NormalizeRFPLine keeps the entered amount distinct from its four-week
// equivalent. Rational arithmetic avoids binary float and integer truncation.
func NormalizeRFPLine(l *models.RFPLine, final bool) error {
	if l.Available < 0 || l.Available > 2 || l.Spots < 0 || l.Spots > 10000 || !rfpText(l.Notes, 5000) {
		return rfpProblem("Check availability, spots and the unit note.")
	}
	for _, p := range []*string{&l.Rate, &l.Production, &l.Installation, &l.MarketRate, &l.Discount} {
		*p = strings.TrimSpace(*p)
		if *p == "" && (p == &l.Rate || p == &l.Production || p == &l.Installation) {
			continue
		}
		r, err := moneyRat(*p)
		if err != nil {
			return err
		}
		*p = r.FloatString(2)
	}
	discount, _ := moneyRat(l.Discount)
	if discount.Cmp(big.NewRat(100, 1)) > 0 {
		return rfpProblem("Discount must be between zero and 100 percent.")
	}
	multiplier := big.NewRat(1, 1)
	switch l.RateType {
	case 0:
		if final && l.Available == 1 {
			return rfpProblem("Select the rate period for every available unit.")
		}
	case 1:
		multiplier = big.NewRat(4, 1)
	case 2:
		multiplier = big.NewRat(2, 1)
	case 3:
		multiplier = big.NewRat(4, 3)
	case 4:
	case 11:
		multiplier = big.NewRat(28, 1)
	default:
		return rfpProblem("Choose a one, two, three or four week, or daily rate.")
	}
	rate, _ := moneyRat(l.Rate)
	market, _ := moneyRat(l.MarketRate)
	if market.Sign() > 0 && discount.Sign() > 0 {
		rate.Mul(market, new(big.Rat).Quo(new(big.Rat).Sub(big.NewRat(100, 1), discount), big.NewRat(100, 1)))
		l.Rate = rate.FloatString(2)
		rate, _ = moneyRat(l.Rate)
	}
	l.FourWeekRate = new(big.Rat).Mul(rate, multiplier).FloatString(2)
	if final && l.Available == 1 && rate.Sign() <= 0 {
		return rfpProblem("Every available unit needs a positive rate.")
	}
	if (l.Start == "") != (l.End == "") {
		return rfpProblem("Enter both availability dates.")
	}
	if l.Start != "" {
		start, e1 := time.Parse("2006-01-02", l.Start)
		end, e2 := time.Parse("2006-01-02", l.End)
		if e1 != nil || e2 != nil || end.Before(start) {
			return rfpProblem("Availability dates must be valid and end on or after the start date.")
		}
	}
	return nil
}

func (s *RFPService) Deadlines(ctx context.Context, a models.StaffProfile, campaign int64, c models.RFPDeadlines) error {
	if !canBrowse(a) {
		return ErrForbidden
	}
	if campaign <= 0 || c.Revision < 0 {
		return ErrInvalidFilter
	}
	normalize := func(value string) (string, time.Time, error) {
		for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04:05"} {
			if t, e := time.Parse(layout, value); e == nil {
				return t.Format("2006-01-02 15:04:05"), t, nil
			}
		}
		return "", time.Time{}, ErrInvalidFilter
	}
	vendor, vd, e1 := normalize(c.VendorDue)
	client, cd, e2 := normalize(c.ClientDue)
	if e1 != nil || e2 != nil || cd.Before(vd) {
		return rfpProblem("Enter both deadlines in Eastern time; the client deadline must be on or after the vendor deadline.")
	}
	c.VendorDue = vendor
	c.ClientDue = client
	return s.repository.Deadlines(ctx, a, campaign, c)
}

func (s *RFPService) PublishBatch(ctx context.Context, a models.StaffProfile, campaign int64, c models.RFPPublishBatch) ([]models.RFPRequest, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if campaign <= 0 || len(c.Vendors) == 0 || len(c.Vendors) > 25 || !rfpText(c.Message, 10000) || !rfpText(c.Subject, 250) || strings.ContainsAny(c.Subject, "\r\n") || strings.Contains(c.Message, "{TEMPLATE_LINK}") {
		return nil, rfpProblem("Choose between one and 25 vendors and keep the message under 10,000 characters.")
	}
	seen := map[int64]bool{}
	for _, v := range c.Vendors {
		if v.CompanyID <= 0 || v.Revision < 0 || seen[v.CompanyID] {
			return nil, ErrInvalidFilter
		}
		seen[v.CompanyID] = true
	}
	c.Message = strings.TrimSpace(c.Message)
	return s.repository.PublishBatch(ctx, a, campaign, c)
}
