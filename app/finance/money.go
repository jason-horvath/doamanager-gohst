package finance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var decimal = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?(?:[eE]([+-]?[0-9]{1,2}))?$`)

func Number(v string) (*big.Rat, bool) {
	if len(v) > 48 || !decimal.MatchString(v) {
		return nil, false
	}
	m := decimal.FindStringSubmatch(v)
	if m[1] != "" {
		e, _ := strconv.Atoi(m[1])
		if e > 18 || e < -18 {
			return nil, false
		}
	}
	n, ok := new(big.Rat).SetString(v)
	if !ok || new(big.Rat).Abs(n).Cmp(big.NewRat(1000000000000000, 1)) >= 0 {
		return nil, false
	}
	return n, true
}
func Exact(n *big.Rat) string {
	d := new(big.Int).Set(n.Denom())
	scale := 0
	for _, factor := range []int64{2, 5} {
		power := 0
		f := big.NewInt(factor)
		for new(big.Int).Mod(d, f).Sign() == 0 {
			d.Quo(d, f)
			power++
		}
		if power > scale {
			scale = power
		}
	}
	if scale < 2 {
		scale = 2
	}
	return n.FloatString(scale)
}
func Amount(v any) *string {
	s := Text(v)
	if n, ok := Number(s); ok {
		out := Exact(n)
		return &out
	}
	return nil
}
func Text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	}
	return ""
}
func Day(v string) string {
	if len(v) < 10 || strings.HasPrefix(v, "0000-") {
		return ""
	}
	v = v[:10]
	if _, e := time.Parse("2006-01-02", v); e != nil {
		return ""
	}
	return v
}
func Add(a string, b *string) string {
	n, _ := Number(a)
	if n == nil {
		n = new(big.Rat)
	}
	if b != nil {
		if v, ok := Number(*b); ok {
			n.Add(n, v)
		}
	}
	return Exact(n)
}
func Difference(a, b *string) *string {
	if a == nil || b == nil {
		return nil
	}
	x, ok := Number(*a)
	y, yes := Number(*b)
	if !ok || !yes {
		return nil
	}
	s := Exact(new(big.Rat).Sub(x, y))
	return &s
}
func Hash(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func Safe(v string, limit int) string {
	v = strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, v)
	r := []rune(v)
	if len(r) > limit {
		r = r[:limit]
	}
	return string(r)
}
func Key(namespace, kind, id string) string { return Hash([]string{namespace, kind, id}) }
