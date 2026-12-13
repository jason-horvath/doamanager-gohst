package contracts

import (
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

var decimalPattern = regexp.MustCompile(`^-?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func Decimal(s string) (*big.Rat, error) {
	if len(s) > 64 || !decimalPattern.MatchString(s) {
		return nil, errors.New("missing or invalid decimal")
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		exponent, e := strconv.Atoi(s[i+1:])
		if e != nil || exponent < -32 || exponent > 32 {
			return nil, errors.New("decimal exponent exceeds limit")
		}
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok || (n.Num().BitLen() > 256 || n.Denom().BitLen() > 256) {
		return nil, errors.New("decimal outside supported range")
	}
	return n, nil
}

// Exact emits a terminating decimal without rounding. Financial inputs here are
// decimals and only add/multiply, so a nonterminating result is an error.
func Exact(n *big.Rat) string {
	for digits := 0; digits <= 96; digits++ {
		s := n.FloatString(digits)
		r, _ := new(big.Rat).SetString(s)
		if r.Cmp(n) == 0 {
			return s
		}
	}
	return n.RatString()
}
func Sum(values ...string) (string, error) {
	n := new(big.Rat)
	for _, s := range values {
		v, e := Decimal(s)
		if e != nil {
			return "", e
		}
		n.Add(n, v)
	}
	return Exact(n), nil
}
func Cost(rate, periods, spots, installation, production string, billing int) (string, error) {
	vals := []string{rate, periods, spots, installation, production}
	v := make([]*big.Rat, 5)
	for i, s := range vals {
		var e error
		v[i], e = Decimal(s)
		if e != nil {
			return "", e
		}
	}
	if billing == 3 {
		return "", errors.New("legacy per-diem vendor amount requires an explicit reviewed amount")
	}
	if billing != 1 && billing != 2 && billing != 4 && billing != 5 {
		return "", errors.New("unsupported billing basis")
	}
	if billing != 5 {
		v[0].Mul(v[0], v[1])
	}
	v[0].Mul(v[0], v[2])
	v[0].Add(v[0], v[3])
	v[0].Add(v[0], v[4])
	return Exact(v[0]), nil
}
func DisplayMoney(s string) string {
	n, e := Decimal(s)
	if e != nil {
		return s
	}
	return n.FloatString(2)
}
