package purchases

import (
	"gohst/app/media"
	"gohst/app/models"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"
)

const PolicyVersion = 1
const MaxRows = 10000

type Query struct {
	Scope             string
	AgencyParentID    int64
	ClientParentID    int64
	RelationshipState string
	BoardID           int64
	RunID             int64
	Party             string
	State             string
	From              string
	To                string
	Search            string
	Sort              string
	Page              int
	Fingerprint       string
}
type Counts struct {
	LastAgencyStart *string `json:"last_agency_start"`
	LastClientStart *string `json:"last_client_start"`
	Agency          *int64  `json:"agency"`
	Client          *int64  `json:"client"`
	Campaigns       *int64  `json:"campaigns"`
	Entries         *int64  `json:"entries"`
}
type RateStats struct {
	Positive int     `json:"positive"`
	Zero     int     `json:"zero"`
	Negative int     `json:"negative"`
	Unknown  int     `json:"unknown"`
	Min      *string `json:"min"`
	Median   *string `json:"median"`
	Max      *string `json:"max"`
}

var recordedDecimal = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

func Rates(values []*string) RateStats {
	out := RateStats{}
	v := []*big.Rat{}
	scale := 4
	for _, value := range values {
		if value == nil || len(*value) > 32 || !recordedDecimal.MatchString(*value) || !media.ValidMoney(*value) {
			out.Unknown++
			continue
		}
		r := media.Zero(*value)
		switch r.Sign() {
		case -1:
			out.Negative++
		case 0:
			out.Zero++
		case 1:
			out.Positive++
			if index := strings.IndexByte(*value, '.'); index >= 0 && len(*value)-index-1 > scale {
				scale = len(*value) - index - 1
			}
			v = append(v, r)
		}
	}
	if len(v) == 0 {
		return out
	}
	sort.Slice(v, func(i, j int) bool { return v[i].Cmp(v[j]) < 0 })
	// Decimal inputs and a possible division by two always terminate. Keep at
	// least four places for comparison, retaining finer source/median precision.
	format := func(r *big.Rat) *string {
		s := r.FloatString(scale + 1)
		for places := scale + 1; places > 4 && strings.HasSuffix(s, "0"); places-- {
			s = strings.TrimSuffix(s, "0")
		}
		return &s
	}
	out.Min = format(v[0])
	out.Max = format(v[len(v)-1])
	middle := new(big.Rat).Set(v[len(v)/2])
	if len(v)%2 == 0 {
		middle.Add(middle, v[len(v)/2-1])
		middle.Quo(middle, big.NewRat(2, 1))
	}
	out.Median = format(middle)
	return out
}

type Entry struct {
	UpdatedAt        *time.Time `json:"updated_at"`
	UpdatedBy        string     `json:"updated_by"`
	ID               int64      `json:"id"`
	CampaignID       int64      `json:"campaign_id"`
	Campaign         string     `json:"campaign"`
	Agency           string     `json:"agency"`
	Client           string     `json:"client"`
	ExactAgencyMatch bool       `json:"exact_agency_match"`
	ExactClientMatch bool       `json:"exact_client_match"`
	AgencyMatch      bool       `json:"agency_match"`
	ClientMatch      bool       `json:"client_match"`
	Start            *string    `json:"start"`
	End              *string    `json:"end"`
	Stage            string     `json:"stage"`
	Status           int        `json:"status"`
	Deleted          bool       `json:"deleted"`
	CampaignDeleted  bool       `json:"campaign_deleted"`
	Qualified        bool       `json:"qualified"`
	Native           bool       `json:"native"`
	Revision         int64      `json:"revision"`
	Spots            *int       `json:"spots"`
	ClientRate       *string    `json:"client_rate"`
	VendorRate       *string    `json:"vendor_rate"`
	Production       *string    `json:"production"`
	Installation     *string    `json:"installation"`
	Assignments      *int64     `json:"assignments"`
}
type Year struct {
	Year      string    `json:"year"`
	Campaigns int       `json:"campaigns"`
	Entries   int       `json:"entries"`
	Client    RateStats `json:"client"`
	Vendor    RateStats `json:"vendor"`
}
type CurrentQuote struct {
	Status string `json:"status"`
	Rate   string `json:"rate"`
	Origin string `json:"origin"`
	ID     int64  `json:"id"`
}
type Report struct {
	Scope            string             `json:"scope"`
	Family           *Family            `json:"family,omitempty"`
	FamilyCounts     *Counts            `json:"family_counts,omitempty"`
	NeedsChoice      bool               `json:"needs_choice"`
	Campaign         models.Campaign    `json:"campaign"`
	Board            models.MediaBoard  `json:"board"`
	RunID            int64              `json:"run_id"`
	SourceID         int64              `json:"source_id"`
	ObservedAt       time.Time          `json:"observed_at"`
	Fingerprint      string             `json:"fingerprint"`
	AgencyID         int64              `json:"agency_id"`
	ClientID         int64              `json:"client_id"`
	Agency           string             `json:"agency"`
	Client           string             `json:"client"`
	Counts           Counts             `json:"counts"`
	Frozen           *Counts            `json:"frozen,omitempty"`
	Policy           int                `json:"policy"`
	FrozenPolicy     int                `json:"frozen_policy"`
	ScopeEntries     int                `json:"scope_entries"`
	QualifiedEntries int                `json:"qualified_entries"`
	ContextEntries   int                `json:"context_entries"`
	UnknownDates     int                `json:"unknown_dates"`
	ClientRates      RateStats          `json:"client_rates"`
	VendorRates      RateStats          `json:"vendor_rates"`
	Years            []Year             `json:"years"`
	Quote            *CurrentQuote      `json:"quote,omitempty"`
	FrozenQuote      *models.MediaQuote `json:"frozen_quote,omitempty"`
	VendorDifference *string            `json:"vendor_difference_percent"`
	Items            []Entry            `json:"items"`
	Total            int                `json:"total"`
	Page             int                `json:"page"`
	Warnings         []string           `json:"warnings"`
	FlightsImported  bool               `json:"flights_imported"`
}
type Subject struct {
	Board   models.MediaBoard `json:"board"`
	Entries int               `json:"entries"`
	Active  bool              `json:"active"`
	Counts  Counts            `json:"counts"`
}
type Workspace struct {
	Campaign models.Campaign `json:"campaign"`
	Subjects []Subject       `json:"subjects"`
	Total    int             `json:"total"`
	Page     int             `json:"page"`
	Search   string          `json:"search"`
	State    string          `json:"state"`
	BoardID  int64           `json:"board_id"`
}
