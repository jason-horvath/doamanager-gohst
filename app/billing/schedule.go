package billing

import (
	"errors"
	"fmt"
	"gohst/app/contracts"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
)

const Version = "billing-dates-v1"

var ErrLimit = errors.New("billing schedule exceeds interactive bounds")

type Flight struct {
	ID       int64  `json:"id"`
	Revision int64  `json:"revision"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Periods  string `json:"periods"`
	Billable bool   `json:"billable"`
}
type Line struct {
	VendorRate       string  `json:"vendor_rate"`
	VendorSpots      string  `json:"vendor_spots"`
	VendorInstall    string  `json:"vendor_install"`
	VendorProduction string  `json:"vendor_production"`
	Digital          string  `json:"digital"`
	Kind             string  `json:"kind"`
	ID               int64   `json:"id"`
	Revision         int64   `json:"revision"`
	FlightID         int64   `json:"flight_id"`
	BoardID          int64   `json:"board_id"`
	VendorID         int64   `json:"vendor_id"`
	MarketID         int64   `json:"market_id"`
	Unit             string  `json:"unit"`
	Market           string  `json:"market"`
	Vendor           string  `json:"vendor"`
	Description      string  `json:"description"`
	Rate             string  `json:"rate"`
	Spots            string  `json:"spots"`
	Install          string  `json:"install"`
	Production       string  `json:"production"`
	PeriodType       string  `json:"period_type"`
	Quantity         string  `json:"quantity"`
	Start            string  `json:"start"`
	End              string  `json:"end"`
	Periods          string  `json:"periods"`
	Selected         bool    `json:"selected"`
	MediaIDs         []int64 `json:"media_ids"`
}
type Input struct {
	CampaignID  int64    `json:"campaign_id"`
	BillingType int      `json:"billing_type"`
	BillingTime int      `json:"billing_time"`
	Stage       int      `json:"stage"`
	JobStage    int      `json:"job_stage"`
	Snapshots   []int64  `json:"snapshots"`
	Flights     []Flight `json:"flights"`
	Lines       []Line   `json:"lines"`
	Deleted     int64    `json:"deleted"`
}
type Issue struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Kind     string `json:"kind"`
	ID       int64  `json:"id"`
	FlightID int64  `json:"flight_id"`
	Error    bool   `json:"error"`
}
type Charge struct {
	Key          string `json:"key"`
	RowKey       string `json:"row_key"`
	Kind         string `json:"kind"`
	Date         string `json:"date"`
	End          string `json:"end"`
	Unit         string `json:"unit"`
	Market       string `json:"market"`
	Vendor       string `json:"vendor"`
	Description  string `json:"description"`
	ID           int64  `json:"id"`
	FlightID     int64  `json:"flight_id"`
	BoardID      int64  `json:"board_id"`
	VendorID     int64  `json:"vendor_id"`
	MarketID     int64  `json:"market_id"`
	Rate         string `json:"rate"`
	Spots        string `json:"spots"`
	Periods      string `json:"periods"`
	DailyRate    string `json:"daily_rate"`
	Days         string `json:"days"`
	Media        string `json:"media"`
	Installation string `json:"installation"`
	Production   string `json:"production"`
	Amount       string `json:"amount"`
	Exact        string `json:"exact"`
	Known        bool   `json:"known"`
}
type Result struct {
	Charges     []Charge `json:"charges"`
	Issues      []Issue  `json:"issues"`
	Unallocated string   `json:"unallocated"`
	Excluded    int      `json:"excluded"`
	Basis       string   `json:"basis"`
}

func number(s string, optional bool) (*big.Rat, error) {
	s = strings.TrimSpace(s)
	if s == "" && optional {
		s = "0"
	}
	return contracts.Decimal(s)
}
func day(s string) (time.Time, error) {
	if len(s) >= 10 {
		s = s[:10]
	}
	t, e := time.Parse("2006-01-02", s)
	if e == nil && (t.Year() < 1900 || t.Year() > 2200) {
		return t, errors.New("date outside supported range")
	}
	return t, e
}
func anchoredMonth(t time.Time, n int) time.Time {
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	d := t.Day()
	if d > last {
		d = last
	}
	return first.AddDate(0, 0, d-1)
}
func less(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func greater(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
func Cents(s string) *big.Int {
	v, e := contracts.Decimal(s)
	if e != nil {
		return new(big.Int)
	}
	rounded := v.FloatString(2)
	n, _ := new(big.Int).SetString(strings.ReplaceAll(rounded, ".", ""), 10)
	return n
}
func Money(n *big.Int) string {
	negative := n.Sign() < 0
	a := new(big.Int).Abs(new(big.Int).Set(n))
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(a, big.NewInt(100), r)
	s := fmt.Sprintf("%s.%02d", q.String(), r.Int64())
	if negative {
		s = "-" + s
	}
	return s
}
func Calculate(in Input) (Result, error) {
	out := Result{Charges: []Charge{}, Issues: []Issue{}, Unallocated: "0.00", Basis: map[int]string{1: "Four-week installments", 2: "Calendar-month installments", 3: "Custom per diem", 4: "Whole flight at start", 5: "One period at start"}[in.BillingType]}
	issue := func(l Line, code, message string, fatal bool) {
		out.Issues = append(out.Issues, Issue{Code: code, Message: message, Kind: l.Kind, ID: l.ID, FlightID: l.FlightID, Error: fatal})
	}
	flights := map[int64]Flight{}
	for _, f := range in.Flights {
		flights[f.ID] = f
	}
	unallocated := new(big.Rat)
	seenWhole := map[string]bool{}
	for _, l := range in.Lines {
		f, exists := flights[l.FlightID]
		custom := l.Kind == "line"
		if custom {
			f = Flight{Start: l.Start, End: l.End, Periods: l.Periods, Billable: true}
		} else {
			if in.Stage != 2 && in.Stage != 5 {
				out.Excluded++
				continue
			}
			if in.BillingType == 3 && in.Stage == 2 && in.JobStage == 3 {
				out.Excluded++
				continue
			}
			if !exists || !f.Billable || !l.Selected {
				out.Excluded++
				continue
			}
			if len(l.MediaIDs) > 1 {
				issue(l, "duplicate-selection", "Duplicate selected media links are treated as one placement eligibility gate; they do not multiply fees.", false)
			}
		}
		rowKey := "unit:" + strconv.FormatInt(l.BoardID, 10)
		if custom {
			rowKey = "line:" + strconv.FormatInt(l.ID, 10)
		}
		base := Charge{RowKey: rowKey, Kind: l.Kind, ID: l.ID, FlightID: l.FlightID, BoardID: l.BoardID, VendorID: l.VendorID, MarketID: l.MarketID, Unit: l.Unit, Market: l.Market, Vendor: l.Vendor, Description: l.Description, Rate: l.Rate, Spots: l.Spots, Media: "", Installation: "", Production: ""}
		start, se := day(f.Start)
		end, ee := day(f.End)
		if se != nil || ee != nil || end.Before(start) || end.Sub(start).Hours() > 24*366*100 {
			issue(l, "invalid-dates", "The saved start/end dates need review; this line has no invented billing date.", true)
			base.Key = fmt.Sprintf("%s:%d:undated", l.Kind, l.ID)
			out.Charges = append(out.Charges, base)
			continue
		}
		if in.BillingType < 1 || in.BillingType > 5 {
			issue(l, "unknown-basis", "The campaign billing basis is unsupported or unknown.", true)
			base.Date = start.Format("2006-01-02")
			out.Charges = append(out.Charges, base)
			continue
		}
		rate, re := number(l.Rate, false)
		spots, spe := number(l.Spots, false)
		install, ie := number(l.Install, true)
		production, pe := number(l.Production, true)
		if custom {
			spots = big.NewRat(1, 1)
			spe = nil
			install = new(big.Rat)
			production = new(big.Rat)
			ie = nil
			pe = nil
			base.Spots = "1"
		}
		periods, pre := number(f.Periods, false)
		if in.BillingType == 3 && !custom && spe != nil {
			spots = new(big.Rat)
			spe = nil
		}
		needsPeriods := custom || in.BillingType == 1 || in.BillingType == 2 || in.BillingType == 4
		if re != nil || spe != nil || ie != nil || pe != nil || needsPeriods && (pre != nil || periods != nil && periods.Sign() <= 0) {
			issue(l, "invalid-price", "A rate, spot factor, period count or one-off cost is missing/invalid. Review the source fields.", true)
			base.Date = start.Format("2006-01-02")
			base.End = end.Format("2006-01-02")
			out.Charges = append(out.Charges, base)
			continue
		}
		appendCharge := func(c Charge, media, ins, prod *big.Rat) {
			c.Known = true
			c.Media = media.FloatString(2)
			c.Installation = ins.FloatString(2)
			c.Production = prod.FloatString(2)
			total := new(big.Rat).Add(media, ins)
			total.Add(total, prod)
			c.Exact = contracts.Exact(total)
			c.Amount = total.FloatString(2)
			c.Key = fmt.Sprintf("%s:%d:%s", l.Kind, l.ID, c.Date)
			out.Charges = append(out.Charges, c)
		}
		if in.BillingType == 3 && !custom {
			divisor := new(big.Rat)
			switch l.PeriodType {
			case "1":
				divisor.SetInt64(7)
			case "2":
				divisor.SetInt64(28)
			case "3":
				divisor.SetInt64(1)
			case "4":
				divisor.SetInt64(int64(end.Sub(start).Hours()/24) + 1)
			default:
				issue(l, "period-type", "Choose a known weekly/four-week/daily/one-time price basis.", true)
				base.Date = start.Format("2006-01-02")
				out.Charges = append(out.Charges, base)
				continue
			}
			if install.Sign() != 0 || production.Sign() != 0 {
				unallocated.Add(unallocated, install)
				unallocated.Add(unallocated, production)
				issue(l, "per-diem-extras", "The original per-diem schedule omits installation/production from its amount. These saved costs remain separately unallocated.", false)
			}
			if spots.Cmp(big.NewRat(1, 1)) != 0 {
				issue(l, "per-diem-spots", "The original per-diem amount uses the saved period cost without multiplying client spots. This calculation retains that rule.", false)
			}
			if start.Day() > 28 {
				issue(l, "per-diem-month-end", "Every intersecting calendar month is included, including February for flights starting on the 29th, 30th or 31st.", false)
			}
			daily := new(big.Rat).Quo(rate, divisor)
			for month := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC); !month.After(end); month = month.AddDate(0, 1, 0) {
				from := greater(start, month)
				until := less(end, month.AddDate(0, 1, -1))
				days := int64(until.Sub(from).Hours()/24) + 1
				date := month
				if in.BillingTime != 1 {
					date = month.AddDate(0, 1, -1)
				}
				c := base
				c.Date = date.Format("2006-01-02")
				c.End = until.Format("2006-01-02")
				c.Days = strconv.FormatInt(days, 10)
				c.DailyRate = contracts.Exact(daily)
				c.Periods = "calendar intersection"
				appendCharge(c, new(big.Rat).Mul(daily, big.NewRat(days, 1)), new(big.Rat), new(big.Rat))
				if len(out.Charges) > 100000 {
					return out, ErrLimit
				}
			}
			continue
		}
		count := 1
		if custom || in.BillingType == 1 || in.BillingType == 2 {
			q, r := new(big.Int), new(big.Int)
			q.QuoRem(periods.Num(), periods.Denom(), r)
			if r.Sign() != 0 {
				q.Add(q, big.NewInt(1))
			}
			if !q.IsInt64() || q.Int64() > 2400 {
				return out, ErrLimit
			}
			count = int(q.Int64())
		}
		if !custom && (in.BillingType == 4 || in.BillingType == 5) {
			group := fmt.Sprintf("%d:%d", l.FlightID, l.BoardID)
			if seenWhole[group] {
				issue(l, "whole-flight-group", "Each saved assignment remains a separate charge; the source grouped different creative rates into an arbitrary row.", false)
			}
			seenWhole[group] = true
		}
		for i := 0; i < count; i++ {
			date := start.AddDate(0, 0, 28*i)
			next := date.AddDate(0, 0, 28)
			if in.BillingType == 2 {
				date = anchoredMonth(start, i)
				next = anchoredMonth(start, i+1)
				if date.Day() != start.Day() {
					issue(l, "month-end-anchor", "The billing day is clamped to this month's final day, retaining the original start-day anchor for later months.", false)
				}
			}
			fraction := big.NewRat(1, 1)
			if custom || in.BillingType == 1 || in.BillingType == 2 {
				remaining := new(big.Rat).Sub(periods, big.NewRat(int64(i), 1))
				if remaining.Cmp(fraction) < 0 {
					fraction = remaining
				}
			} else if in.BillingType == 4 {
				fraction = new(big.Rat).Set(periods)
			}
			c := base
			c.Date = date.Format("2006-01-02")
			c.End = less(end, next.AddDate(0, 0, -1)).Format("2006-01-02")
			if in.BillingType == 4 || in.BillingType == 5 {
				c.End = end.Format("2006-01-02")
			}
			c.Periods = contracts.Exact(fraction)
			media := new(big.Rat).Mul(rate, fraction)
			media.Mul(media, spots)
			ins, prod := new(big.Rat), new(big.Rat)
			if i == 0 {
				ins.Set(install)
				prod.Set(production)
			}
			appendCharge(c, media, ins, prod)
			if len(out.Charges) > 100000 {
				return out, ErrLimit
			}
		}
	}
	out.Unallocated = unallocated.FloatString(2)
	sort.SliceStable(out.Charges, func(i, j int) bool {
		a, b := out.Charges[i], out.Charges[j]
		if a.Date == b.Date {
			return a.Key < b.Key
		}
		return a.Date < b.Date
	})
	return out, nil
}
