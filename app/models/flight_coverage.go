package models

type FlightRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
}
type FlightCoverageRow struct {
	UnitID                                           int64
	VendorID                                         int64
	MarketID                                         int64
	Vendor, Market, Number, Name, Start, End, Source string
}
type FlightCoverageSource struct {
	Campaign Campaign
	Flights  []FlightRange
	Rows     []FlightCoverageRow
}
type FlightCoverageGroup struct {
	Key         string        `json:"key"`
	Type        string        `json:"type"`
	Label       string        `json:"label"`
	Sublabel    string        `json:"sublabel"`
	VendorID    int64         `json:"vendor_id"`
	UnitID      int64         `json:"unit_id"`
	CoveredDays int64         `json:"covered_days"`
	TotalDays   int64         `json:"total_days"`
	Percent     int64         `json:"percent"`
	UnitCount   int           `json:"unit_count"`
	Intervals   []FlightRange `json:"intervals"`
}
type FlightCoverage struct {
	Campaign      Campaign              `json:"campaign"`
	Targets       []FlightRange         `json:"targets"`
	Gaps          []FlightRange         `json:"gaps"`
	Overall       FlightCoverageGroup   `json:"overall"`
	Vendors       []FlightCoverageGroup `json:"vendors"`
	Markets       []FlightCoverageGroup `json:"markets"`
	VendorMarkets []FlightCoverageGroup `json:"vendor_markets"`
	Units         []FlightCoverageGroup `json:"units"`
	SourceRows    int                   `json:"source_rows"`
}
