package purchases

import "testing"

func TestExactRateStatistics(t *testing.T) {
	ptr := func(v string) *string { return &v }
	out := Rates([]*string{nil, ptr(""), ptr("0"), ptr("-0.01"), ptr("999.9999"), ptr("1000.0001"), ptr("3e9"), ptr("NaN")})
	if out.Positive != 2 || out.Zero != 1 || out.Negative != 1 || out.Unknown != 4 || *out.Min != "999.9999" || *out.Max != "1000.0001" || *out.Median != "1000.0000" {
		t.Fatalf("Exact median/classification: %+v", out)
	}
	out = Rates([]*string{ptr("3"), ptr("1.0001"), ptr("2.0001")})
	if *out.Median != "2.0001" {
		t.Fatal(*out.Median)
	}
	out = Rates([]*string{nil, ptr("0"), ptr("-1")})
	if out.Min != nil || out.Median != nil || out.Max != nil {
		t.Fatal("Nonpositive values were invented into benchmarks")
	}
}

func TestSubcentMedianIsNotRoundedToZero(t *testing.T) {
	a, b := "0.0000001", "0.0000002"
	out := Rates([]*string{&a, &b})
	if *out.Median != "0.00000015" || *out.Min != "0.0000001" || *out.Max != "0.0000002" {
		t.Fatal("Historical tiny rates lost precision", *out.Min, *out.Median, *out.Max)
	}
}
