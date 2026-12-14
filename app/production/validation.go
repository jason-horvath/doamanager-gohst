package production

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/models"
	"math/big"
	"net/mail"
	"regexp"
	"strings"
	"time"
)

func Hash(v any) string {
	raw, _ := json.Marshal(v)
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&value) == nil {
		raw, _ = json.Marshal(value)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func Choice(options map[string][]models.ProductionChoice, kind string, id int64) bool {
	for _, o := range options[kind] {
		if o.ID == id && o.Active {
			return true
		}
	}
	return false
}
func Label(options map[string][]models.ProductionChoice, kind string, id int64) string {
	for _, o := range options[kind] {
		if o.ID == id {
			return o.Name
		}
	}
	if id == 0 {
		return "Pending"
	}
	return fmt.Sprintf("Unresolved #%d", id)
}

var productionDecimal = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,8})?$`)

func Positive(s string, integer bool) bool {
	if !productionDecimal.MatchString(s) {
		return false
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() <= 0 || r.Cmp(big.NewRat(1000000, 1)) > 0 {
		return false
	}
	return !integer || r.IsInt()
}
func Date(s string) bool { _, e := time.Parse("2006-01-02", s); return e == nil }
func Issues(l models.ProductionLine, o map[string][]models.ProductionChoice) []string {
	v := []string{}
	p := l.Plan
	add := func(ok bool, s string) {
		if !ok {
			v = append(v, s)
		}
	}
	add(!l.Deleted, "Placement is deleted")
	if l.OrderID > 0 {
		v = append(v, fmt.Sprintf("Already captured in production order #%d (%s)", l.OrderID, l.OrderState))
	}
	add(l.Found && l.BoardID > 0, "Inventory reference is unavailable")
	add(l.ContextValid, "Flight or creative reference is missing or deleted")
	add(l.SourceHash == l.PlanSourceHash || l.Revision == 0, "Placement changed after the production plan was saved")
	add(Choice(o, "printers", p.PrinterID), "Choose an active printer")
	add(Choice(o, "materials", p.MaterialID), "Choose an active print material")
	add(Choice(o, "shipping", p.ShippingID), "Choose an active shipping method")
	add(Positive(p.Quantity, true), "Enter a positive whole print quantity")
	add(Positive(p.Height, false) && Positive(p.Width, false), "Enter physical height and width in inches")
	add(Date(p.PostDate), "Set a valid posting date")
	for _, x := range []struct{ s, n string }{{p.Design, "design name"}, {p.ShipTo.Name, "ship-to name"}, {p.ShipTo.Address, "shipping address"}, {p.ShipTo.City, "shipping city"}, {p.ShipTo.State, "shipping state"}, {p.ShipTo.ZIP, "shipping ZIP"}} {
		add(strings.TrimSpace(x.s) != "", "Enter "+x.n)
	}
	if p.ShipTo.Email != "" {
		a, e := mail.ParseAddress(p.ShipTo.Email)
		add(e == nil && a.Address == p.ShipTo.Email, "Use one valid shipping email address")
	}
	return v
}
func ValidatePlan(p models.ProductionPlan) error {
	raw, _ := json.Marshal(p)
	if len(raw) > 12000 {
		return fmt.Errorf("The production plan exceeds the supported text size.")
	}
	for _, s := range []string{p.Quantity, p.Height, p.Width, p.PostDate, p.Design, p.ShipTo.Name, p.ShipTo.Address, p.ShipTo.City, p.ShipTo.State, p.ShipTo.ZIP, p.ShipTo.Email, p.ShipTo.Phone, p.Notes} {
		if len(s) > 2000 || strings.ContainsRune(s, 0) {
			return fmt.Errorf("Use text without null characters, up to 2,000 characters per field.")
		}
	}
	return nil
}
func ValidateReport(order models.ProductionOrder, r models.ProductionReport) error {
	if r.OrderID != order.ProviderID || r.OrderID == "" || r.ObservedAt.IsZero() || r.ObservedAt.After(time.Now().Add(5*time.Minute)) || r.ObservedAt.Before(order.CreatedAt.Add(-24*time.Hour)) || len(r.Lines) < 1 || len(r.Lines) > 5000 {
		return fmt.Errorf("Use the acknowledged order reference, a valid observation time and 1–5,000 status lines.")
	}
	keys := map[string]bool{}
	for _, l := range order.Snapshot.Lines {
		keys[l.Key] = true
	}
	seen := map[string]bool{}
	for _, l := range r.Lines {
		k := l.LineKey + "\x00" + l.VendorLine
		if !keys[l.LineKey] || strings.TrimSpace(l.VendorLine) == "" || seen[k] || strings.TrimSpace(l.Status) == "" {
			return fmt.Errorf("Every vendor subline needs an exact order line, a unique vendor line number and a status.")
		}
		seen[k] = true
		if l.Quantity != "" && !Positive(l.Quantity, true) && l.Quantity != "0" {
			return fmt.Errorf("Status quantities must be positive whole numbers.")
		}
		for _, d := range []string{l.AddressValidated, l.TargetShip, l.RequiredReceipt} {
			if d != "" && !Date(d) {
				_, iso := time.Parse(time.RFC3339Nano, d)
				_, legacy := time.Parse("2006-01-02 15:04:05", d)
				if len(d) > 100 || iso != nil && legacy != nil {
					return fmt.Errorf("Use valid calendar dates or ISO timestamps for status milestones.")
				}
			}
		}
		for _, s := range []string{l.VendorLine, l.Material, l.Status, l.Shipping, l.Tracking} {
			if len(s) > 500 || strings.ContainsAny(s, "\x00\r\n") {
				return fmt.Errorf("Status fields must be single lines up to 500 characters.")
			}
		}
	}
	return nil
}
