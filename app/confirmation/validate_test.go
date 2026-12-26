package confirmation

import (
	"errors"
	"strings"
	"testing"
)

func TestConfirmationRules(t *testing.T) {
	base := Command{Action: "reset", Kind: "hold", Proof: strings.Repeat("a", 64), RequestKey: "confirmation-rules-test", Reason: "Vendor needs another response round", Targets: []Target{{ID: 1, Proof: strings.Repeat("b", 64)}}, Contacts: []int64{10}, ResponseDue: "2030-02-28T12:00", HoldUntil: "2030-03-01", Acknowledged: true}
	if _, e := Normalize(base); e != nil {
		t.Fatal(e)
	}
	for _, change := range []func(*Command){func(c *Command) { c.Acknowledged = false }, func(c *Command) { c.Reason = "" }, func(c *Command) { c.HoldUntil = "2030-02-30" }, func(c *Command) { c.ResponseDue = "2030-03-10T02:30" }, func(c *Command) { c.Contacts = []int64{10, 10} }, func(c *Command) { c.Targets = append(c.Targets, c.Targets[0]) }, func(c *Command) { c.ResponseDue = "2030-02-30T10:00" }} {
		c := base
		change(&c)
		_, e := Normalize(c)
		var invalid *Invalid
		if !errors.As(e, &invalid) {
			t.Fatal("unsafe action accepted", c, e)
		}
	}
	q := Question{Number: "Static", Kind: "hold"}
	a := Answer{State: "accepted", ShipToID: 10}
	if ValidateAnswer(q, a, true, false) == nil {
		t.Fatal("static hold without dimensions or spec")
	}
	if e := ValidateAnswer(q, a, true, true); e != nil {
		t.Fatal(e)
	}
	a.BleedWidth = 120
	a.BleedHeight = 240
	if e := ValidateAnswer(q, a, true, false); e != nil {
		t.Fatal(e)
	}
	if ValidateAnswer(q, a, false, true) == nil {
		t.Fatal("foreign destination")
	}
	q.Digital = true
	a.PixelWidth = 1920
	a.PixelHeight = 0
	if ValidateAnswer(q, a, false, false) == nil {
		t.Fatal("missing digital dimension")
	}
	a.PixelHeight = 1080
	if e := ValidateAnswer(q, a, false, false); e != nil {
		t.Fatal(e)
	}
	a.State = "declined"
	if e := ValidateAnswer(q, a, false, false); e != nil {
		t.Fatal("declines do not require specs", e)
	}
}

func TestConfirmationSubject(t *testing.T) {
	c := Command{Action: "request", Kind: "hold", Proof: strings.Repeat("a", 64), RequestKey: "subject-rules-test", Reason: "Prepare custom subject", Targets: []Target{{ID: 1, Proof: strings.Repeat("b", 64)}}, Contacts: []int64{10}, ResponseDue: "2030-02-28T12:00", HoldUntil: "2030-03-01", Subject: "Please review this updated hold"}
	if n, e := Normalize(c); e != nil || NoticeSubject(n.Kind, n.Subject) != c.Subject {
		t.Fatal("custom subject", e)
	}
	c.Subject = "Header\r\nBcc: extra@example.invalid"
	if _, e := Normalize(c); e == nil {
		t.Fatal("subject header injection")
	}
}
