package confirmation

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var requestPattern = regexp.MustCompile(`^[A-Za-z0-9:_-]{12,100}$`)

func Text(s string, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= max && !strings.ContainsRune(s, 0)
}
func Normalize(c Command) (Command, error) {
	if !slices.Contains([]string{"request", "reset", "withdraw", "respond", "details", "address"}, c.Action) || !slices.Contains([]string{"hold", "reconfirm"}, c.Kind) || len(c.Proof) != 64 || !requestPattern.MatchString(c.RequestKey) {
		return c, Problem("Reload the current task before reviewing this action.")
	}
	c.Reason = strings.TrimSpace(c.Reason)
	c.Message = strings.TrimSpace(c.Message)
	c.Subject = strings.TrimSpace(c.Subject)
	if !Text(c.Subject, 250) || strings.ContainsAny(c.Subject, "\r\n") {
		return c, Problem("Keep the optional subject within 250 characters on one line.")
	}

	if !Text(c.Reason, 1000) || c.Reason == "" || !Text(c.Message, 10000) {
		return c, Problem("Provide a change reason (up to 1,000 characters) and keep the message within 10,000 characters.")
	}
	if c.Action != "address" && (len(c.Targets) == 0 || len(c.Targets) > 5000) {
		return c, Problem("Select between one and 5,000 rows from this vendor.")
	}
	seen := map[int64]bool{}
	c.Targets = append([]Target(nil), c.Targets...)
	for _, t := range c.Targets {
		if t.ID <= 0 || t.Revision < 0 || t.Generation < 0 || len(t.Proof) != 64 || seen[t.ID] {
			return c, Problem("Select each current row once and reload changed rows.")
		}
		seen[t.ID] = true
	}
	slices.SortFunc(c.Targets, func(a, b Target) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	c.Answers = append([]Answer(nil), c.Answers...)
	if c.Action == "respond" || c.Action == "details" {
		if !c.Certified || len(c.Answers) != len(c.Targets) {
			return c, Problem("Certify that you reviewed every selected answer and its specifications.")
		}
		answered := map[int64]bool{}
		for i := range c.Answers {
			a := &c.Answers[i]
			a.Reason = strings.TrimSpace(a.Reason)
			if !seen[a.TargetID] || answered[a.TargetID] || !slices.Contains([]string{"accepted", "declined", "backup"}, a.State) || !Text(a.Reason, 5000) {
				return c, Problem("Choose one valid answer for every selected row.")
			}
			answered[a.TargetID] = true
			if c.Kind == "reconfirm" && a.State == "backup" {
				return c, Problem("Availability reconfirmation accepts available or unavailable answers.")
			}
			if a.State == "declined" && a.Reason == "" {
				return c, Problem("Explain why a hold or availability was declined.")
			}
			if a.State == "backup" && !Date(a.BackupUntil) {
				return c, Problem("Provide the primary hold expiration date for every backup.")
			}
			if a.State != "backup" {
				a.BackupUntil = ""
			}
			if a.ShipToID < 0 || a.SpecDocumentID < 0 || a.SpecFileID < 0 {
				return c, Problem("Choose valid positive shipping/document references.")
			}
			for _, v := range []int64{a.PixelWidth, a.PixelHeight, a.BleedWidth, a.BleedHeight} {
				if v < 0 || v > 2147483647 {
					return c, Problem("Use valid nonnegative whole-number specification and address values.")
				}
			}
		}
	}
	if c.Action == "request" || c.Action == "reset" {
		due, ok := LocalTime(c.ResponseDue)
		if !ok {
			return c, Problem("Set a valid response deadline in Eastern time.")
		}
		c.ResponseDue = due.Format("2006-01-02 15:04:05")
		if c.Kind == "hold" {
			if !Date(c.HoldUntil) || c.HoldUntil < due.Format("2006-01-02") {
				return c, Problem("Hold-until must be a real date on or after the response deadline.")
			}
		}
		if len(c.Contacts) == 0 || len(c.Contacts) > 200 {
			return c, Problem("Choose active availability contacts for this vendor.")
		}
		contacts := map[int64]bool{}
		for _, id := range c.Contacts {
			if id <= 0 || contacts[id] {
				return c, Problem("Choose each recipient once.")
			}
			contacts[id] = true
		}
		c.Contacts = append([]int64(nil), c.Contacts...)
		slices.Sort(c.Contacts)
	}
	if (c.Action == "reset" || c.Action == "withdraw") && !c.Acknowledged {
		return c, Problem("Acknowledge that only these selected responses will be reopened or withdrawn, previous answers remain in history, and this does not release a vendor contract.")
	}
	if c.Action == "address" {
		if c.Address == nil {
			return c, Problem("Complete the shipping address.")
		}
		copy := *c.Address
		c.Address = &copy
		v := c.Address
		for _, p := range []*string{&v.Name, &v.Address, &v.City, &v.State, &v.ZIP} {
			*p = strings.TrimSpace(*p)
			if *p == "" || !Text(*p, 250) {
				return c, Problem("Complete every shipping address field within 250 characters.")
			}
		}
	}
	return c, nil
}
func Date(s string) bool { d, e := time.Parse("2006-01-02", s); return e == nil && d.Year() > 0 }
func LocalTime(s string) (time.Time, bool) {
	loc, _ := time.LoadLocation("America/New_York")
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if d, e := time.ParseInLocation(layout, s, loc); e == nil && d.Year() > 0 && d.Format(layout) == s {
			return d, true
		}
	}
	return time.Time{}, false
}
func ValidateAnswer(q Question, a Answer, hasAddress, hasSpec bool) error {
	if a.State == "declined" || q.Kind == "reconfirm" {
		return nil
	}
	if q.Digital {
		if a.PixelWidth < 1 || a.PixelHeight < 1 {
			return Problem(fmt.Sprintf("%s: positive creative pixel width and height are required.", q.Number))
		}
	} else {
		if !hasAddress {
			return Problem(fmt.Sprintf("%s: select a current shipping location owned by this vendor.", q.Number))
		}
		if (a.BleedWidth <= 0 || a.BleedHeight <= 0) && !hasSpec {
			return Problem(fmt.Sprintf("%s: provide positive bleed width and height in inches or a retained custom specification document.", q.Number))
		}
	}
	return nil
}
