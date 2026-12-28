package services

import (
	"context"
	"gohst/app/models"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type FlightRepository interface {
	History(context.Context, int64, int) (models.FlightHistory, error)
	CoverageSource(context.Context, int64) (models.FlightCoverageSource, error)
	Conflict(context.Context, int64, int64, int64, models.FlightConflictChange) (models.FlightRecord, error)
	List(context.Context, int64, int64, string, string, int) (models.CampaignFlights, error)
	Change(context.Context, int64, string, int64, int64, string, models.FlightChange) (models.FlightRecord, error)
	SyncRates(context.Context, int64, int64, int64, models.FlightRateChange) ([]models.FlightRecord, error)
	Asset(context.Context, int64, int64) (models.FlightAsset, error)
	AddAsset(context.Context, int64, int64, models.FlightAsset) (models.FlightAsset, error)
	LegacyAsset(context.Context, int64, int64, string, int64) (string, error)
}
type FlightService struct{ repository FlightRepository }

func NewFlightService(r FlightRepository) *FlightService { return &FlightService{r} }
func (s *FlightService) List(ctx context.Context, a models.StaffProfile, campaign, flight int64, state, q string, page int) (models.CampaignFlights, error) {
	if !canBrowse(a) {
		return models.CampaignFlights{}, ErrForbidden
	}
	if campaign <= 0 || flight < 0 {
		return models.CampaignFlights{}, ErrNotFound
	}
	if state == "" {
		state = "current"
	}
	if state != "current" && state != "all" && state != "deleted" {
		return models.CampaignFlights{}, ErrInvalidFilter
	}
	if page < 1 || page > 1000000 || len(q) > 200 || strings.ContainsRune(q, 0) {
		return models.CampaignFlights{}, ErrInvalidFilter
	}
	d, e := s.repository.List(ctx, campaign, flight, state, strings.TrimSpace(q), page)
	return d, notFound(e)
}

var flightDecimal = regexp.MustCompile(`^\d{1,12}(\.\d{1,5})?$`)
var flightHex = regexp.MustCompile(`^[a-fA-F0-9]{6}$`)

func ValidateFlightFields(kind string, fields map[string]string) error {
	problems := map[string]string{}
	specs := map[string]models.FlightField{}
	for _, f := range models.FlightFields(kind) {
		specs[f.Key] = f
	}
	for k, v := range fields {
		f, ok := specs[k]
		if !ok {
			problems[k] = "This field is not editable here."
			continue
		}
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			problems[k] = "Enter valid text."
			continue
		}
		switch f.Type {
		case "text", "textarea", "url":
			if utf8.RuneCountInString(v) > f.Max {
				problems[k] = "This value is too long."
			}
			if f.Type == "url" && v != "" {
				u, e := url.Parse(v)
				if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
					problems[k] = "Enter an HTTP or HTTPS URL."
				}
			}
		case "date":
			if v != "" {
				if _, e := parseFlightDate(v); e != nil || len(v) != 10 {
					problems[k] = "Enter a valid date."
				}
			}
		case "datetime-local":
			if v != "" {
				if _, e := time.Parse("2006-01-02T15:04", v); e != nil {
					problems[k] = "Enter a valid date and time."
				}
			}
		case "decimal":
			if v != "" && (!flightDecimal.MatchString(v) || !flightDecimalFits(kind, k, v)) {
				problems[k] = "Enter a nonnegative decimal within this field’s precision."
			}
		case "integer", "group", "connection", "font", "alignment", "overflow":
			if v != "" {
				n, e := strconv.ParseInt(v, 10, 64)
				if e != nil || n < 0 || (f.Max > 0 && n > int64(f.Max)) {
					problems[k] = "Enter a valid nonnegative whole number."
				}
			}
		case "colorhex":
			if v != "" && !flightHex.MatchString(v) {
				problems[k] = "Use six hexadecimal digits."
			}
		case "select":
			valid := false
			for _, o := range f.Options {
				if o.Value == v {
					valid = true
				}
			}
			if !valid {
				problems[k] = "Choose a listed value."
			}
		}
	}
	if len(problems) > 0 {
		return &ValidationError{Fields: problems}
	}
	return nil
}
func (s *FlightService) Change(ctx context.Context, a models.StaffProfile, campaign int64, kind string, id int64, action string, c models.FlightChange) (models.FlightRecord, error) {
	if !canBrowse(a) {
		return models.FlightRecord{}, ErrForbidden
	}
	if campaign <= 0 || id < 0 {
		return models.FlightRecord{}, ErrNotFound
	}
	if len(models.FlightFields(kind)) == 0 {
		return models.FlightRecord{}, ErrInvalidFilter
	}
	if action != "created" && action != "updated" && action != "deleted" && action != "restored" {
		return models.FlightRecord{}, ErrInvalidFilter
	}
	if action == "created" {
		if id != 0 || !noteRequestKey.MatchString(c.RequestKey) {
			return models.FlightRecord{}, &ValidationError{Fields: map[string]string{"_form": "Reload the new form before saving."}}
		}
	} else if id == 0 || c.Revision <= 0 {
		return models.FlightRecord{}, ErrConflict
	}
	// Existing legacy values are validated only when changed, inside the locked
	// transaction. This permits a metadata correction without repairing history.
	if action == "created" {
		if e := ValidateFlightFields(kind, c.Fields); e != nil {
			return models.FlightRecord{}, e
		}
	}
	result, e := s.repository.Change(ctx, campaign, kind, id, a.ID, action, c)
	return result, notFound(e)
}
func (s *FlightService) SyncRates(ctx context.Context, a models.StaffProfile, campaign, flight int64, c models.FlightRateChange) ([]models.FlightRecord, error) {
	if !canBrowse(a) {
		return nil, ErrForbidden
	}
	if campaign <= 0 || flight <= 0 {
		return nil, ErrNotFound
	}
	if len(c.Assignments) == 0 || len(c.Assignments) > 5000 {
		return nil, &ValidationError{Fields: map[string]string{"_form": "Choose between one and 5,000 saved assignments."}}
	}
	seen := map[int64]bool{}
	for _, x := range c.Assignments {
		if x.ID <= 0 || x.Revision <= 0 || seen[x.ID] {
			return nil, ErrConflict
		}
		seen[x.ID] = true
	}
	r, e := s.repository.SyncRates(ctx, campaign, flight, a.ID, c)
	return r, notFound(e)
}
func parseFlightDate(v string) (time.Time, error) {
	if len(v) >= 10 {
		v = v[:10]
	}
	t, e := time.Parse("2006-01-02", v)
	if e == nil && t.Year() < 1 {
		return time.Time{}, ErrInvalidFilter
	}
	return t, e
}

// FlightPeriods reproduces FlightDate::calculatePeriods(end,start,billingType).
// UTC civil dates avoid DST errors. Exact rationals avoid money/period floats.
func FlightPeriods(start, end string, billing int) (string, error) {
	s, e := parseFlightDate(start)
	if e != nil {
		return "", e
	}
	t, e := parseFlightDate(end)
	if e != nil || t.Before(s) {
		return "", ErrInvalidFilter
	}
	days := t.Unix()/86400 - s.Unix()/86400
	if billing != 2 {
		return new(big.Rat).SetFrac64(days+1, 28).FloatString(4), nil
	}
	months := (t.Year()-s.Year())*12 + int(t.Month()-s.Month())
	if t.Day() < s.Day() {
		months--
	}
	m := int64(months % 12)
	fifths := days*5 - m*152
	halves := m * 2
	if fifths > 100 {
		halves += (fifths*2 + 76) / 152
	} else if fifths >= 50 {
		halves++
	}
	return new(big.Rat).SetFrac64(halves, 2).FloatString(4), nil
}

func (s *FlightService) Conflict(ctx context.Context, a models.StaffProfile, campaign, flight int64, c models.FlightConflictChange) (models.FlightRecord, error) {
	if !canBrowse(a) {
		return models.FlightRecord{}, ErrForbidden
	}
	if campaign <= 0 || flight <= 0 || c.BoardID <= 0 || c.CampaignID <= 0 || c.CampaignID == campaign || c.Revision < 0 {
		return models.FlightRecord{}, ErrInvalidFilter
	}
	v, e := s.repository.Conflict(ctx, campaign, flight, a.ID, c)
	return v, notFound(e)
}

func flightDecimalFits(kind, key, v string) bool {
	precision, scale := 12, 5
	if kind == "variant" {
		precision, scale = 7, 2
	}
	if kind == "assignment" {
		switch key {
		case "periodCost":
			precision, scale = 12, 5
		case "productionCost", "installCost":
			precision, scale = 7, 2
		case "clientSpots", "vendorSpots":
			precision, scale = 8, 4
		default:
			precision, scale = 8, 2
		}
	}
	parts := strings.Split(v, ".")
	integer := strings.TrimLeft(parts[0], "0")
	return len(integer) <= precision-scale && (len(parts) < 2 || len(parts[1]) <= scale)
}

func (s *FlightService) History(ctx context.Context, a models.StaffProfile, campaign int64, page int) (models.FlightHistory, error) {
	if !canBrowse(a) {
		return models.FlightHistory{}, ErrForbidden
	}
	if campaign <= 0 {
		return models.FlightHistory{}, ErrNotFound
	}
	if page < 1 || page > 1000000 {
		return models.FlightHistory{}, ErrInvalidFilter
	}
	d, e := s.repository.History(ctx, campaign, page)
	return d, notFound(e)
}
