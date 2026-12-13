package media

import (
	"fmt"
	"gohst/app/contracts"
	"gohst/app/models"
	"math/big"
	"strconv"
	"strings"
)

var MoneyFields = []string{"vendorQuote", "clientRate", "agencyCommission", "agencyPay", "install", "production", "clientInstallCost", "clientProductionCost"}

func Number(v string) (*big.Rat, error) { return contracts.Decimal(strings.TrimSpace(v)) }
func Zero(v string) *big.Rat {
	n, e := Number(v)
	if e != nil {
		return new(big.Rat)
	}
	return n
}
func Money(n *big.Rat) string { return n.FloatString(2) }
func ValidMoney(v string) bool {
	n, e := Number(v)
	return e == nil && len(v) <= 32 && new(big.Rat).Abs(n).Cmp(big.NewRat(100000000000000, 1)) < 0
}

func ValidateFields(fields map[string]string) map[string]string {
	problems := map[string]string{}
	for k, v := range fields {
		if k == "spots" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 0 || n > 1000000 {
				problems[k] = "Enter a whole number from 0 to 1,000,000. Zero is saved as one spot."
			}
			continue
		}
		allowed := false
		for _, field := range MoneyFields {
			if field == k {
				allowed = true
			}
		}
		if !allowed {
			problems[k] = "This field cannot be edited here."
			continue
		}
		if !ValidMoney(v) {
			problems[k] = "Enter a signed decimal amount without currency symbols."
			continue
		}
		if n, _ := Number(v); n != nil && n.Cmp(Zero(n.FloatString(2))) != 0 {
			problems[k] = "Use no more than two decimal places for stored media amounts."
		}
		if k == "agencyCommission" && (Zero(v).Sign() < 0 || Zero(v).Cmp(big.NewRat(100, 1)) > 0) {
			problems[k] = "Commission must be between 0 and 100%."
		}
	}
	return problems
}
func Copy(e models.MediaEntry) models.MediaEntry {
	e.Values = clone(e.Values)
	e.Warnings = append([]string{}, e.Warnings...)
	return e
}
func clone(v map[string]string) map[string]string {
	out := map[string]string{}
	for k, s := range v {
		out[k] = s
	}
	return out
}
func known(values ...string) bool {
	for _, v := range values {
		if _, e := Number(v); e != nil {
			return false
		}
	}
	return true
}
func Recalculate(e *models.MediaEntry) error {
	if !known(e.Value("clientRate"), e.Value("vendorQuote")) {
		return fmt.Errorf("enter recorded client and vendor media rates before recalculating profit")
	}
	commission, err := Number(e.Value("agencyCommission"))
	if err == nil && commission.Sign() > 0 {
		pay := new(big.Rat).Mul(Zero(e.Value("clientRate")), commission)
		pay.Quo(pay, big.NewRat(100, 1))
		e.Values["agencyPay"] = Money(pay)
	}
	if !known(e.Value("agencyPay")) {
		return fmt.Errorf("enter an agency payment or a positive commission; a missing payment cannot be treated as zero")
	}
	e.Values["doaProfit"] = Money(new(big.Rat).Sub(new(big.Rat).Sub(Zero(e.Value("clientRate")), Zero(e.Value("vendorQuote"))), Zero(e.Value("agencyPay"))))
	Describe(e)
	return nil
}
func Describe(e *models.MediaEntry) {
	e.StoredProfit = e.Value("doaProfit")
	e.CalculatedProfit = ""
	e.AncillaryProfit = ""
	e.LowMargin = false
	if known(e.Value("clientRate"), e.Value("vendorQuote"), e.Value("agencyPay")) {
		e.CalculatedProfit = Money(new(big.Rat).Sub(new(big.Rat).Sub(Zero(e.Value("clientRate")), Zero(e.Value("vendorQuote"))), Zero(e.Value("agencyPay"))))
	}
	if known(e.Value("clientProductionCost"), e.Value("clientInstallCost"), e.Value("production"), e.Value("install")) {
		e.AncillaryProfit = Money(new(big.Rat).Sub(new(big.Rat).Add(Zero(e.Value("clientProductionCost")), Zero(e.Value("clientInstallCost"))), new(big.Rat).Add(Zero(e.Value("production")), Zero(e.Value("install")))))
	}
	if known(e.Value("clientRate"), e.Value("vendorQuote")) {
		e.LowMargin = Zero(e.Value("clientRate")).Cmp(new(big.Rat).Quo(Zero(e.Value("vendorQuote")), big.NewRat(4, 5))) < 0
	}
}

func Manual(e models.MediaEntry, fields map[string]string) (models.MediaEntry, error) {
	if problems := ValidateFields(fields); len(problems) > 0 {
		return e, fmt.Errorf("invalid media pricing fields")
	}
	e = Copy(e)
	for k, v := range fields {
		if k == "spots" {
			n, _ := strconv.Atoi(v)
			v = strconv.Itoa(max(1, n))
		}
		e.Values[k] = strings.TrimSpace(v)
	}
	if err := Recalculate(&e); err != nil {
		return e, err
	}
	return e, nil
}

// JS Math.round ties toward +infinity. Preserve the source's whole-dollar then
// $25/$500 bucket rule with rational arithmetic and stable signed rounding.
func RoundInteger(n *big.Rat) *big.Int {
	v := new(big.Rat).Add(n, big.NewRat(1, 2))
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(v.Num(), v.Denom(), r)
	if v.Sign() < 0 && r.Sign() != 0 {
		q.Sub(q, big.NewInt(1))
	}
	return q
}
func Ceiling(n *big.Rat) *big.Int {
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(n.Num(), n.Denom(), r)
	if n.Sign() > 0 && r.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}
func bucket(n *big.Rat, size int64) *big.Rat {
	whole := new(big.Rat).SetInt(RoundInteger(n))
	whole.Quo(whole, big.NewRat(size, 1))
	return new(big.Rat).Mul(new(big.Rat).SetInt(Ceiling(whole)), big.NewRat(size, 1))
}
func markup(base, margin string) (*big.Rat, error) {
	p, e := Number(margin)
	if e != nil || p.Sign() < 0 || p.Cmp(big.NewRat(100, 1)) >= 0 {
		return nil, fmt.Errorf("margin must be at least zero and less than 100")
	}
	b, e := Number(base)
	if e != nil {
		return nil, fmt.Errorf("source cost is missing or invalid")
	}
	if p.Sign() == 0 {
		return b, nil
	}
	denominator := new(big.Rat).Sub(big.NewRat(1, 1), new(big.Rat).Quo(p, big.NewRat(100, 1)))
	return bucket(new(big.Rat).Quo(b, denominator), 25), nil
}
func Price(e models.MediaEntry, p models.MediaPricing, s models.MediaSettings) (models.MediaEntry, error) {
	e = Copy(e)
	for _, spec := range []struct{ margin, base, target string }{{p.MediaMargin, "vendorQuote", "clientRate"}, {p.ProductionMargin, "production", "clientProductionCost"}, {p.InstallMargin, "install", "clientInstallCost"}} {
		if spec.margin == "" {
			continue
		}
		cost := e.Value(spec.base)
		if cost == "" {
			return e, fmt.Errorf("the vendor cost is missing; enter it before applying a margin")
		}
		n, err := markup(cost, spec.margin)
		if err != nil {
			return e, err
		}
		if spec.target == "clientRate" {
			if p.Rule == "discount-agency" {
				margin := Zero(spec.margin)
				n = new(big.Rat).SetInt(RoundInteger(new(big.Rat).Quo(Zero(cost), new(big.Rat).Sub(big.NewRat(1, 1), new(big.Rat).Quo(margin, big.NewRat(100, 1))))))
			}
			for _, bundle := range []struct {
				include       bool
				amount, label string
			}{
				{p.IncludeInstall, e.Value("install"), "vendor installation cost"},
				{p.IncludeProduction, e.Value("production"), "vendor production cost"},
				{p.IncludePhoto, s.PhotoFee, "campaign photo fee"},
			} {
				if !bundle.include {
					continue
				}
				amount, err := Number(bundle.amount)
				if err != nil {
					return e, fmt.Errorf("the %s is missing or invalid; enter it before bundling", bundle.label)
				}
				n.Add(n, amount)
			}
			if p.Rule == "discount-agency" && n.Sign() > 0 {
				discount := Zero(s.MinimumDiscount)
				if discount.Sign() <= 0 || discount.Cmp(big.NewRat(100, 1)) >= 0 {
					return e, fmt.Errorf("this agency has no usable minimum discount")
				}
				fraction := new(big.Rat).Sub(big.NewRat(1, 1), new(big.Rat).Quo(discount, big.NewRat(100, 1)))
				n.Mul(bucket(new(big.Rat).Quo(n, fraction), 500), fraction)
			}
		}
		e.Values[spec.target] = contracts.Exact(n)
	}
	if p.Commission != "" && (!p.CommissionOnlyZero || Zero(e.Value("agencyCommission")).Sign() == 0) {
		e.Values["agencyCommission"] = p.Commission
		if Zero(p.Commission).Sign() == 0 {
			e.Values["agencyPay"] = "0"
		}
	}
	if err := Recalculate(&e); err != nil {
		return e, err
	}
	return e, nil
}
