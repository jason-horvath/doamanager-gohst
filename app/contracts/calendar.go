package contracts

import (
	"time"
	_ "time/tzdata"
)

var businessLocation = func() *time.Location {
	location, e := time.LoadLocation("America/New_York")
	if e != nil {
		panic(e)
	}
	return location
}()

// BusinessDate follows the PHP application's New York calendar; evidence
// timestamps remain UTC instants and are labelled separately in the UI.
func BusinessDate(t time.Time) string { return t.In(businessLocation).Format("2006-01-02") }
