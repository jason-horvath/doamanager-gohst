package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/billing"
	"gohst/app/contracts"
	"gohst/app/models"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type BillingRepository interface {
	Input(context.Context, models.StaffProfile, int64, int64) (models.BillingInput, error)
}
type CampaignBillingService struct{ repo BillingRepository }

func NewCampaignBillingService(r BillingRepository) *CampaignBillingService {
	return &CampaignBillingService{r}
}

var billingRowPattern = regexp.MustCompile(`^(unit|line):[0-9]{1,19}$`)

func billingFilter(f models.BillingFilter) (models.BillingFilter, error) {
	if f.Page == 0 {
		f.Page = 1
	}
	if f.ColumnPage == 0 {
		f.ColumnPage = 1
	}
	if f.ChargePage == 0 {
		f.ChargePage = 1
	}
	if f.IssuePage == 0 {
		f.IssuePage = 1
	}
	if f.IssuePage < 1 || f.IssuePage > 100000 {
		return f, ErrInvalidFilter
	}
	if f.Page < 1 || f.Page > 100000 || f.ColumnPage < 1 || f.ColumnPage > 10000 || f.ChargePage < 1 || f.ChargePage > 100000 || f.FlightID < 0 || f.VendorID < 0 || f.MarketID < 0 || len(f.Query) > 180 || strings.ContainsRune(f.Query, 0) || f.RowKey != "" && !billingRowPattern.MatchString(f.RowKey) {
		return f, ErrInvalidFilter
	}
	for _, date := range []string{f.From, f.Until} {
		if date != "" {
			if _, e := time.Parse("2006-01-02", date); e != nil {
				return f, ErrInvalidFilter
			}
		}
	}
	if f.From != "" && f.Until != "" && f.From > f.Until {
		return f, ErrInvalidFilter
	}
	f.Query = strings.TrimSpace(f.Query)
	return f, nil
}
func (s *CampaignBillingService) calculate(ctx context.Context, a models.StaffProfile, campaign int64, f models.BillingFilter) (models.CampaignBilling, []billing.Charge, error) {
	d := models.CampaignBilling{CalculatedAt: time.Now().UTC(), Rows: []models.BillingRow{}, Dates: []models.BillingDate{}, Charges: []billing.Charge{}, Issues: []billing.Issue{}, Total: "0.00", VisibleTotal: "0.00", Unallocated: "0.00"}
	if !canBrowse(a) {
		return d, nil, ErrForbidden
	}
	if campaign <= 0 {
		return d, nil, ErrNotFound
	}
	var e error
	f, e = billingFilter(f)
	if e != nil {
		return d, nil, e
	}
	d.Filter = f
	in, e := s.repo.Input(ctx, a, campaign, f.FlightID)
	if e != nil {
		return d, nil, notFound(e)
	}
	d.Campaign = in.Campaign
	d.FlightImportedAt = in.FlightImportedAt
	d.ContractImportedAt = in.ContractImportedAt
	d.Ready = in.FlightImportedAt != nil && in.ContractImportedAt != nil
	d.FlightOptions = in.FlightOptions
	d.BillingTime = in.Source.BillingTime
	raw, e := json.Marshal(struct {
		Version string
		Input   billing.Input
	}{billing.Version, in.Source})
	if e != nil {
		return d, nil, e
	}
	hash := sha256.Sum256(raw)
	d.Fingerprint = hex.EncodeToString(hash[:])
	if !d.Ready {
		return d, nil, nil
	}
	result, e := billing.Calculate(in.Source)
	if errors.Is(e, billing.ErrLimit) {
		return d, nil, &ValidationError{Fields: map[string]string{"_form": "This campaign exceeds the interactive schedule limit. Select one flight."}}
	}
	if e != nil {
		return d, nil, e
	}
	d.Basis = result.Basis
	d.Issues = result.Issues
	d.IssueTotal = len(result.Issues)
	d.Unallocated = result.Unallocated
	d.Excluded = result.Excluded
	vendorOptions, marketOptions := map[int64]string{}, map[int64]string{}
	for _, l := range in.Source.Lines {
		if l.VendorID > 0 {
			vendorOptions[l.VendorID] = l.Vendor
		}
		if l.MarketID > 0 {
			marketOptions[l.MarketID] = l.Market
		}
	}
	options := func(m map[int64]string) []models.FlightOption {
		out := []models.FlightOption{}
		for id, label := range m {
			if label == "" {
				label = "#" + strconv.FormatInt(id, 10)
			}
			out = append(out, models.FlightOption{Value: strconv.FormatInt(id, 10), Label: label})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Label == out[j].Label {
				return out[i].Value < out[j].Value
			}
			return out[i].Label < out[j].Label
		})
		return out
	}
	d.VendorOptions = options(vendorOptions)
	d.MarketOptions = options(marketOptions)
	type amount struct {
		sum            *big.Int
		unknown, count int
	}
	rows := map[string]*models.BillingRow{}
	cells := map[string]map[string]*amount{}
	dates := map[string]*amount{}
	total := new(big.Int)
	all := []billing.Charge{}
	for _, c := range result.Charges {
		if f.VendorID > 0 && c.VendorID != f.VendorID || f.MarketID > 0 && c.MarketID != f.MarketID || f.RowKey != "" && c.RowKey != f.RowKey || f.Query != "" && !strings.Contains(strings.ToLower(c.Unit+" "+c.Market+" "+c.Vendor+" "+c.Description+" "+c.RowKey), strings.ToLower(f.Query)) {
			continue
		}
		if c.Date != "" && (f.From != "" && c.Date < f.From || f.Until != "" && c.Date > f.Until) {
			continue
		}
		all = append(all, c)
		row := rows[c.RowKey]
		if row == nil {
			row = &models.BillingRow{Key: c.RowKey, Unit: c.Unit, Market: c.Market, Vendor: c.Vendor, BoardID: c.BoardID, Total: "0.00"}
			if row.Unit == "" {
				row.Unit = c.RowKey
			}
			if c.Kind == "line" {
				row.URL = fmt.Sprintf("/campaigns/%d/contracts/line/%d", campaign, c.ID)
			} else {
				row.URL = fmt.Sprintf("/inventory/%d", c.BoardID)
			}
			rows[c.RowKey] = row
			cells[c.RowKey] = map[string]*amount{}
		}
		date := c.Date
		if date == "" {
			date = "Undated"
		}
		cell := cells[c.RowKey][date]
		if cell == nil {
			cell = &amount{sum: new(big.Int)}
			cells[c.RowKey][date] = cell
		}
		dateAmount := dates[date]
		if dateAmount == nil {
			dateAmount = &amount{sum: new(big.Int)}
			dates[date] = dateAmount
		}
		cell.count++
		dateAmount.count++
		if !c.Known {
			cell.unknown++
			dateAmount.unknown++
			row.Unknown++
			d.Unknown++
			continue
		}
		n := billing.Cents(c.Amount)
		cell.sum.Add(cell.sum, n)
		dateAmount.sum.Add(dateAmount.sum, n)
		row.Total = billing.Money(new(big.Int).Add(billing.Cents(row.Total), n))
		total.Add(total, n)
	}
	d.Total = billing.Money(total)
	d.RowTotal = len(rows)
	d.DateTotal = len(dates)
	d.ChargeTotal = len(all)
	dateKeys := []string{}
	for date := range dates {
		dateKeys = append(dateKeys, date)
	}
	sort.Strings(dateKeys)
	from := (f.ColumnPage - 1) * 12
	to := from + 12
	if from > len(dateKeys) {
		from = len(dateKeys)
	}
	if to > len(dateKeys) {
		to = len(dateKeys)
	}
	visibleDates := dateKeys[from:to]
	max := new(big.Int)
	for _, date := range dateKeys {
		v := new(big.Int).Abs(new(big.Int).Set(dates[date].sum))
		if v.Cmp(max) > 0 {
			max = v
		}
	}
	for _, date := range visibleDates {
		v := dates[date]
		bar := 0
		if max.Sign() > 0 {
			n := new(big.Int).Mul(new(big.Int).Abs(new(big.Int).Set(v.sum)), big.NewInt(100))
			bar = int(n.Quo(n, max).Int64())
		}
		d.Dates = append(d.Dates, models.BillingDate{Date: date, Total: billing.Money(v.sum), Unknown: v.unknown, Count: v.count, Bar: bar})
	}
	keys := []string{}
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := rows[keys[i]], rows[keys[j]]
		if a.Unit == b.Unit {
			return a.Key < b.Key
		}
		return a.Unit < b.Unit
	})
	from = (f.Page - 1) * 25
	to = from + 25
	if from > len(keys) {
		from = len(keys)
	}
	if to > len(keys) {
		to = len(keys)
	}
	visible := new(big.Int)
	for _, key := range keys[from:to] {
		r := rows[key]
		for _, date := range visibleDates {
			a := cells[key][date]
			c := models.BillingCell{Date: date, Amount: "0.00"}
			if a != nil {
				c.Amount = billing.Money(a.sum)
				c.Unknown = a.unknown
				c.Count = a.count
				visible.Add(visible, a.sum)
			}
			r.Cells = append(r.Cells, c)
		}
		d.Rows = append(d.Rows, *r)
	}
	d.VisibleTotal = billing.Money(visible)
	from = (f.ChargePage - 1) * 50
	to = from + 50
	if from > len(all) {
		from = len(all)
	}
	if to > len(all) {
		to = len(all)
	}
	d.Charges = all[from:to]
	return d, all, nil
}
func (s *CampaignBillingService) Page(ctx context.Context, a models.StaffProfile, campaign int64, f models.BillingFilter) (models.CampaignBilling, error) {
	d, _, e := s.calculate(ctx, a, campaign, f)
	if e == nil {
		start := (d.Filter.IssuePage - 1) * 50
		if start > len(d.Issues) {
			start = len(d.Issues)
		}
		end := start + 50
		if end > len(d.Issues) {
			end = len(d.Issues)
		}
		d.Issues = d.Issues[start:end]
	}
	return d, e
}
func (s *CampaignBillingService) CSV(ctx context.Context, a models.StaffProfile, campaign int64, f models.BillingFilter, expected string) ([]byte, error) {
	d, all, e := s.calculate(ctx, a, campaign, f)
	if e != nil {
		return nil, e
	}
	if !d.Ready {
		return nil, ErrConflict
	}
	if expected != "" && expected != d.Fingerprint {
		return nil, ErrConflict
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	text := billingCSVText
	write := func(row []string) {
		if e == nil {
			e = w.Write(row)
		}
	}
	write([]string{"Billing date", "Period end", "Kind", "Source ID", "Flight ID", "Board ID", "Unit", "Market", "Vendor", "Description", "Saved rate", "Client spots", "Period fraction", "Daily rate (exact)", "Days", "Media", "Installation", "Production", "Scheduled amount", "Exact amount", "Known", "Input fingerprint"})
	for _, c := range all {
		write([]string{c.Date, c.End, c.Kind, strconv.FormatInt(c.ID, 10), strconv.FormatInt(c.FlightID, 10), strconv.FormatInt(c.BoardID, 10), text(c.Unit), text(c.Market), text(c.Vendor), text(c.Description), numericCSV(c.Rate), numericCSV(c.Spots), numericCSV(c.Periods), c.DailyRate, c.Days, c.Media, c.Installation, c.Production, c.Amount, c.Exact, strconv.FormatBool(c.Known), d.Fingerprint})
	}
	write([]string{"TOTAL", d.Total, "Unknown charge lines", strconv.Itoa(d.Unknown), "Unallocated per-diem one-off costs", d.Unallocated})
	write([]string{"Rounding", "Half away from zero to cents per charge; cells/totals sum those same cents."})
	for _, v := range d.Issues {
		write([]string{"REVIEW", v.Code, v.Kind, strconv.FormatInt(v.ID, 10), text(v.Message)})
	}
	w.Flush()
	if e != nil {
		return nil, e
	}
	return b.Bytes(), w.Error()
}

func numericCSV(v string) string {
	if _, e := contracts.Decimal(v); e == nil {
		return v
	}
	return billingCSVText(v)
}
func billingCSVText(v string) string {
	trimmed := strings.TrimLeft(v, " \t\r\n")
	if strings.HasPrefix(trimmed, "=") || strings.HasPrefix(trimmed, "+") || strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "@") || strings.HasPrefix(v, "\t") || strings.HasPrefix(v, "\r") || strings.HasPrefix(v, "\n") {
		return "'" + v
	}
	return v
}
