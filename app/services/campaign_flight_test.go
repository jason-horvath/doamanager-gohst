package services

import (
	"encoding/json"
	"os"
	"testing"
)

func TestFlightPeriodsAgainstOriginalPHP(t *testing.T) {
	raw, e := os.ReadFile("testdata/flight_periods_php.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []struct {
		Start, End, Expected string
		Billing              int
	}
	if e = json.Unmarshal(raw, &cases); e != nil {
		t.Fatal(e)
	}
	if len(cases) != 1812 {
		t.Fatal("missing characterization cases")
	}
	for _, c := range cases {
		actual, e := FlightPeriods(c.Start, c.End, c.Billing)
		if e != nil || actual != c.Expected {
			t.Fatalf("%s..%s billing %d: got %s, want %s (%v)", c.Start, c.End, c.Billing, actual, c.Expected, e)
		}
	}
}
func TestFlightValidationProtectsIdentityAndSourceFacts(t *testing.T) {
	for _, fields := range []map[string]string{{"documentId": "5"}, {"billboardId": "7"}, {"periodCost": "1e3"}, {"periodCost": "-2"}, {"allDays": "yes"}, {"startTime1": "24"}, {"startDate": "2024-02-30"}, {"startDate": "0000-01-01"}} {
		if ValidateFlightFields("assignment", fields) == nil {
			t.Fatalf("accepted protected or invalid input: %v", fields)
		}
	}
	if ValidateFlightFields("assignment", map[string]string{"periodCost": "0.00001", "vendorSpots": "0.1250", "allDays": "0"}) != nil {
		t.Fatal("rejected exact decimals")
	}
}
