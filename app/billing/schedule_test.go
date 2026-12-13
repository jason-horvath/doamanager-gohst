package billing

import (
	"math/big"
	"testing"
)

func fixture(basis int) Input {
	return Input{CampaignID: 1, BillingType: basis, BillingTime: 1, Stage: 2, Flights: []Flight{{ID: 1, Start: "2027-01-01", End: "2027-02-04", Periods: "1.25", Billable: true}}, Lines: []Line{{Kind: "assignment", ID: 10, FlightID: 1, BoardID: 7, Selected: true, Rate: "100.01", Spots: "1.5", Install: "10.25", Production: "20.50", PeriodType: "2"}}}
}
func total(r Result) string {
	n := new(big.Int)
	for _, c := range r.Charges {
		if c.Known {
			n.Add(n, Cents(c.Amount))
		}
	}
	return Money(n)
}
func TestBillingBasesAndRounding(t *testing.T) {
	for _, v := range []struct {
		basis int
		want  string
		count int
	}{{1, "218.27", 2}, {2, "218.27", 2}, {4, "218.27", 1}, {5, "180.77", 1}} {
		r, e := Calculate(fixture(v.basis))
		if e != nil || total(r) != v.want || len(r.Charges) != v.count {
			t.Fatalf("basis %d: %s %#v %v", v.basis, total(r), r.Charges, e)
		}
	}
	if Money(Cents("-1.005")) != "-1.01" || Money(Cents("1.005")) != "1.01" {
		t.Fatal("signed half-away rounding")
	}
}
func TestMonthEndAndPerDiemIntersections(t *testing.T) {
	in := fixture(2)
	in.Flights[0] = Flight{ID: 1, Start: "2028-01-31", End: "2028-03-31", Periods: "3", Billable: true}
	r, e := Calculate(in)
	if e != nil {
		t.Fatal(e)
	}
	if r.Charges[1].Date != "2028-02-29" || r.Charges[2].Date != "2028-03-31" {
		t.Fatal("month anchor overflow", r.Charges)
	}
	in = fixture(3)
	in.Flights[0].Start = "2028-01-31"
	in.Flights[0].End = "2028-03-02"
	in.Flights[0].Periods = ""
	in.Lines[0].Rate = "28"
	in.Lines[0].Spots = "2"
	r, e = Calculate(in)
	if e != nil || len(r.Charges) != 3 || total(r) != "32.00" || r.Unallocated != "30.75" {
		t.Fatal("lost February or invented fee allocation", r, e)
	}
	if r.Charges[1].Days != "29" {
		t.Fatal("leap month")
	}
	in.BillingTime = 2
	r, _ = Calculate(in)
	if r.Charges[1].Date != "2028-02-29" {
		t.Fatal("end-of-month billing")
	}
}
func TestSourceCorrectionsUnknownAndDistinctCustomLines(t *testing.T) {
	in := fixture(1)
	in.Lines[0].MediaIDs = []int64{1, 2}
	r, _ := Calculate(in)
	if total(r) != "218.27" || len(r.Issues) != 1 {
		t.Fatal("duplicate join multiplied costs")
	}
	in.Lines[0].Spots = ""
	r, _ = Calculate(in)
	if len(r.Charges) != 1 || r.Charges[0].Known {
		t.Fatal("missing amount became zero")
	}
	in = fixture(1)
	in.Lines[0].Selected = false
	r, _ = Calculate(in)
	if len(r.Charges) != 0 || r.Excluded != 1 {
		t.Fatal("unselected placement billed")
	}
	in = fixture(1)
	in.Flights[0].Billable = false
	r, _ = Calculate(in)
	if len(r.Charges) != 0 {
		t.Fatal("nonbillable flight billed")
	}
	in = fixture(4)
	other := in.Lines[0]
	other.ID = 11
	other.Rate = "0"
	other.Spots = "1"
	other.Install = "3"
	other.Production = "0"
	in.Lines = append(in.Lines, other)
	r, _ = Calculate(in)
	if len(r.Charges) != 2 || total(r) != "221.27" {
		t.Fatal("whole-flight creative charges collapsed", r)
	}
	in = fixture(5)
	in.Stage = 1
	in.Lines = []Line{{Kind: "line", ID: 1, Start: "2027-01-01", End: "2027-01-31", Periods: "1.5", Rate: "10.01", Quantity: "50"}, {Kind: "line", ID: 2, Start: "2027-01-01", End: "2027-01-31", Periods: "1", Rate: "-5.50", Quantity: "10"}}
	r, _ = Calculate(in)
	if len(r.Charges) != 3 || r.Charges[0].RowKey == r.Charges[1].RowKey && r.Charges[0].ID != r.Charges[1].ID || total(r) != "9.52" {
		t.Fatal("custom rows or descriptive quantity changed pricing", r)
	}
}

func TestPerDiemRateBasesAndEligibility(t *testing.T) {
	for _, v := range []struct{ kind, rate, want string }{{"1", "7", "3.00"}, {"2", "28", "3.00"}, {"3", "1", "3.00"}, {"4", "9", "9.00"}} {
		in := fixture(3)
		in.Flights[0].Start = "2027-01-01"
		in.Flights[0].End = "2027-01-03"
		in.Flights[0].Periods = ""
		in.Lines[0].PeriodType = v.kind
		in.Lines[0].Rate = v.rate
		in.Lines[0].Install = "0"
		in.Lines[0].Production = "0"
		r, e := Calculate(in)
		if e != nil || total(r) != v.want {
			t.Fatal("per-diem basis", v, r, e)
		}
		in.JobStage = 3
		r, e = Calculate(in)
		if e != nil || len(r.Charges) != 0 {
			t.Fatal("closed job per-diem gate", r, e)
		}
		in.Stage = 5
		r, e = Calculate(in)
		if e != nil || total(r) != v.want {
			t.Fatal("hold per-diem gate", r, e)
		}
	}
}
func TestCustomLinesRetainInstallmentsForEveryCampaignBasis(t *testing.T) {
	for basis := 1; basis <= 5; basis++ {
		in := fixture(basis)
		in.Stage = 4
		in.Lines = []Line{{ID: 1, Kind: "line", Start: "2027-01-30", End: "2027-03-01", Periods: "1.5", Rate: "10", Quantity: "999"}}
		r, e := Calculate(in)
		if e != nil || total(r) != "15.00" || len(r.Charges) != 2 {
			t.Fatal("custom quantity/basis/stage", basis, r, e)
		}
		date := "2027-02-28"
		if basis != 2 {
			date = "2027-02-27"
		}
		if r.Charges[1].Date != date {
			t.Fatal("custom date", r)
		}
	}
}
